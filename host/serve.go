package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	worker = "serve"
	every  = 500 * time.Millisecond
	tidied = 10 * time.Second
)

const (
	byService = "service"
	ByHand    = "hand"
	draining  = "the program has changed, and no new work is taken until the service has started again"
)

var errServing = errors.New("serve already runs for this factory")

func (f *Factory) lock() (*os.File, error) {
	file, err := os.OpenFile(f.runtime("serve.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, errServing
	}
	who := ByHand
	if f.lent {
		who = byService
	}
	if err := errors.Join(file.Truncate(0), f.holds(who)); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (f *Factory) holds(who string) error {
	file, err := os.OpenFile(f.runtime("serve.lock"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	_, err = file.WriteString(who + "\n")
	return errors.Join(err, file.Close())
}

func (f *Factory) holder() (who, drains string) {
	if !f.Serving() {
		return "", ""
	}
	data, _ := os.ReadFile(f.runtime("serve.lock"))
	who, drains, _ = strings.Cut(strings.TrimSpace(string(data)), "\n")
	return cmp.Or(who, ByHand), drains
}

func (f *Factory) Drain() {
	if !f.drains.Swap(true) {
		f.share.hurry.Store(true)
	}
}

func (f *Factory) Idle() bool {
	f.mu.Lock()
	busy := len(f.live) + len(f.checks)
	f.mu.Unlock()
	f.share.mu.Lock()
	busy += len(f.share.tasks)
	f.share.mu.Unlock()
	return busy == 0 && len(f.held()[f.me()]) == 0
}

func (f *Factory) Serving() bool {
	file, err := os.OpenFile(f.runtime("serve.lock"), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	return syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

func (f *Factory) NewID(prefix string) (string, error) {
	return ledger.NewID(prefix, func(id string) bool {
		_, err := f.item(id)
		return err == nil
	})
}

func once(tell func(string)) func(string) {
	var mu sync.Mutex
	said := map[string]bool{}
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		s = veil(s)
		if !said[s] {
			said[s] = true
			tell(s)
		}
	}
}

func (f *Factory) Serve(ctx context.Context, tell func(string)) error {
	tell = once(tell)
	held, err := f.lock()
	if err != nil {
		return err
	}
	defer held.Close()
	for _, file := range f.runningFiles() {
		if g := end(file); g != 0 {
			tell(fmt.Sprintf("process group %d may be left from an earlier serve, and it was not ended: when it began is not known", g))
		}
	}
	checkouts, _ := filepath.Glob(f.runtime("sessions", "*", "checkout"))
	for _, dir := range checkouts {
		os.RemoveAll(dir)
	}
	if j, _ := f.joined(); j != nil {
		f.role.set(true, j.others(), 0, time.Time{})
	}
	if j, _ := f.joined(); j != nil {
		f.role.know(j.Hosts)
	}
	commands := f.runner(f.command)
	f.runners = map[engine.Kind]engine.Runner{engine.KindCommand: commands, engine.KindAsk: commands, engine.KindCheck: commands,
		engine.KindAgent: f.runner(f.perform), engine.KindCold: f.runner(f.cold)}
	spreads := map[engine.Kind]engine.Runner{}
	for kind, local := range f.runners {
		spreads[kind] = spread{f, local}
	}
	loop := engine.Loop{Book: f.Book, By: satelle, Worker: worker, Revisions: f, Every: every,
		NewID: func() (string, error) { return f.NewID("tsk") },
		May:   func() bool { _, may := f.role.may(); return may },
		Take: func(a engine.Action) string {
			who, why := f.assign(ctx, a)
			f.waits.Store(a.Item, why)
			return who
		},
		Goes: f.goes,
		Tell: tell,
		Author: func(a engine.Action) (engine.Author, error) {
			who, err := f.author(ctx, a)
			var waits engine.Waits
			if errors.As(err, &waits) {
				f.waits.Store(a.Item, waits.Error())
			}
			return who, err
		}, Runners: spreads}
	tidying, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { f.deliver(tidying, tell) })
	often := func(every time.Duration, do func()) {
		beside.Go(func() {
			for tidying.Err() == nil {
				do()
				wait(tidying, every)
			}
		})
	}
	often(tidied, func() { f.tidy(tidying, tell) })
	often(looking, func() {
		if f.role.many() {
			if err := f.learn(tidying); err != nil && tidying.Err() == nil {
				tell("what this host can do is not known: " + err.Error())
			}
		}
	})
	often(every, func() {
		if _, may := f.role.may(); may && f.role.many() {
			f.exchange(tidying, tell)
		}
	})
	noted := false
	often(every, func() {
		if f.drains.Load() && !noted {
			noted = true
			if err := f.holds(draining); err != nil {
				tell("status cannot say that no new work is taken: " + err.Error())
			}
		}
	})
	err = (&shift{f: f, loop: loop, tell: tell}).run(ctx)
	f.share.stop()
	done()
	beside.Wait()
	f.leave(tell)
	return err
}

func (f *Factory) lapse() error {
	for _, who := range []string{worker, f.me()} {
		var held []string
		f.Book.View(func(_ engine.Applied, state engine.State) {
			for _, id := range state.Order {
				for _, open := range state.Items[id].Open {
					if open.Worker == who && !slices.Contains(held, id) {
						held = append(held, id)
					}
				}
			}
		})
		for _, id := range held {
			var refused engine.Refusal
			if err := f.Book.LapseBut(id, who, "serve was stopped before it was finished", satelle, f.goes); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) room(ctx context.Context, a engine.Action) string {
	held := f.held()[f.me()]
	busy := map[string][]engine.Action{}
	maps.Copy(busy, held)
	f.mu.Lock()
	for id := range f.live {
		busy[id] = held[id]
	}
	f.mu.Unlock()
	c, err := f.Config(ctx)
	if err != nil {
		return err.Error()
	}
	if why := f.crowded(ctx, a, busy, "this machine", c.Machine.Items); why != "" {
		return why
	}
	if _, ok := busy[a.Item]; ok {
		return ""
	}
	if p, err := f.place(ctx, a.Item); err == nil {
		if err := p.holds(ctx, a.Revision.ID); err != nil {
			return err.Error()
		}
	}
	return c.Machine.Pressure.over()
}

func (f *Factory) crowded(ctx context.Context, a engine.Action, busy map[string][]engine.Action, who string, items int) string {
	if a.Agent != "" {
		source, _ := f.source()
		agents, err := f.agentsAt(ctx, source)
		if err != nil {
			return err.Error()
		}
		sessions := 0
		for _, open := range busy {
			for _, o := range open {
				if o.Agent == a.Agent {
					sessions++
				}
			}
		}
		if most := agents[a.Agent].AtOnce; most != 0 && sessions >= most {
			return fmt.Sprintf("agent %s has %d of %d sessions open", a.Agent, sessions, most)
		}
	}
	if _, ok := busy[a.Item]; !ok && len(busy) >= items {
		return fmt.Sprintf("%s works on %d of %d items", who, len(busy), items)
	}
	return ""
}
