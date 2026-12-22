package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	worker  = "serve"
	every   = 500 * time.Millisecond
	tidied  = 10 * time.Second
	unheld  = 500 * time.Millisecond
	between = 10 * time.Millisecond
)

func (f *Factory) lock() (*os.File, error) {
	file, err := os.OpenFile(f.runtime("serve.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(unheld); syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(between) {
		if time.Now().After(end) {
			file.Close()
			return nil, errors.New("serve already runs for this factory")
		}
	}
	return file, nil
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

func (f *Factory) Serve(ctx context.Context, version string, tell func(string)) error {
	tell = once(tell)
	held, err := f.lock()
	if err != nil {
		return err
	}
	defer held.Close()
	program, err := os.Executable()
	if err != nil {
		return err
	}
	s, err := f.shift(ctx, program, version, tell)
	if err != nil {
		return err
	}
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
	tidying, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { f.deliver(tidying, tell) })
	beside.Go(func() {
		for {
			f.tidy(tidying, tell)
			select {
			case <-tidying.Done():
				return
			case <-time.After(tidied):
			}
		}
	})
	err = s.run(ctx)
	done()
	beside.Wait()
	if errors.As(err, new(Replaced)) {
		if ctx.Err() == nil {
			return err
		}
		err = nil
	}
	f.leave(tell)
	return err
}

func (f *Factory) shift(ctx context.Context, program, version string, tell func(string)) (*shift, error) {
	c, err := f.watched(program, version)
	if err != nil {
		return nil, err
	}
	commands := f.runner(f.command)
	return &shift{f: f, tell: tell, change: c, loop: engine.Loop{Book: f.Book, By: satelle, Worker: worker, Revisions: f, Every: every,
		NewID:  func() (string, error) { return f.NewID("tsk") },
		May:    func() bool { _, may := f.role.may(); return may },
		Ends:   c.ends.Load,
		Take:   func(a engine.Action) bool { return f.room(ctx, a) == "" },
		Tell:   tell,
		Author: func(a engine.Action) (engine.Author, error) { return f.author(ctx, a) },
		Runners: map[engine.Kind]engine.Runner{engine.KindCommand: commands, engine.KindAsk: commands, engine.KindCheck: commands,
			engine.KindAgent: f.runner(f.perform), engine.KindCold: f.runner(f.cold)}}}, nil
}

func (f *Factory) lapse() error {
	for id := range f.held() {
		var refused engine.Refusal
		if err := f.Book.Lapse(id, worker, "serve was stopped before it was finished", satelle); err != nil && !errors.As(err, &refused) {
			return err
		}
	}
	return nil
}

func (f *Factory) held() map[string][]engine.Attempt {
	held := map[string][]engine.Attempt{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for id, it := range state.Items {
			for _, open := range it.Open {
				if open.Worker == worker {
					held[id] = append(held[id], open)
				}
			}
		}
	})
	return held
}

func (f *Factory) room(ctx context.Context, a engine.Action) string {
	c, err := f.Config(ctx)
	if err != nil {
		return err.Error()
	}
	held := f.held()
	if a.Agent != "" {
		source, _ := f.source()
		agents, err := f.agentsAt(ctx, source)
		if err != nil {
			return err.Error()
		}
		sessions := 0
		for _, open := range held {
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
	busy := map[string]bool{}
	for id := range held {
		busy[id] = true
	}
	f.mu.Lock()
	for id := range f.live {
		busy[id] = true
	}
	f.mu.Unlock()
	if busy[a.Item] {
		return ""
	}
	if len(busy) >= c.Machine.Items {
		return fmt.Sprintf("this machine works on %d of %d items", len(busy), c.Machine.Items)
	}
	if p, err := f.place(ctx, a.Item); err == nil {
		if err := p.holds(ctx, a.Revision.ID); err != nil {
			return err.Error()
		}
	}
	return c.Machine.Pressure.over()
}
