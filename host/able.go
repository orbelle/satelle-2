package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	looking    = 2 * time.Second
	agentGood  = 6 * time.Hour
	agentBad   = 15 * time.Minute
	secretGood = 10 * time.Minute
	secretBad  = time.Minute
	trying     = 2 * time.Minute
)

func agentOf(name string) string      { return "agent " + name }
func secretOf(name string) string     { return "secret " + name }
func repositoryOf(name string) string { return "repository " + name }
func remoteOf(name string) string     { return "a git remote of repository " + name }

type finding struct {
	until time.Time
	fault string
}

type able struct {
	mu     sync.Mutex
	found  map[string]finding
	items  int
	full   string
	unread string
}

func (a *able) offer(load *cloud.Load) offer {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := offer{Items: a.items, Full: a.full, Lacks: map[string]string{}, Load: load}
	if load != nil {
		o.Items = min(a.items, load.Number)
	}
	for _, need := range slices.Sorted(maps.Keys(a.found)) {
		if fault := a.found[need].fault; fault != "" {
			o.Lacks[need] = fault
		} else {
			o.Has = append(o.Has, need)
		}
	}
	return o
}

func (a *able) forget(need string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.found, need)
}

func (a *able) learn(need string, good, bad time.Duration, look func() error) {
	a.mu.Lock()
	was, ok := a.found[need]
	a.mu.Unlock()
	if ok && time.Now().Before(was.until) {
		return
	}
	now := finding{until: time.Now().Add(good)}
	if err := look(); err != nil {
		now = finding{time.Now().Add(bad), veil(err.Error())}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.found[need] = now
}

func (f *Factory) learn(ctx context.Context) error {
	if f.lacks(ctx) != nil {
		return nil
	}
	source, err := f.source()
	if err != nil {
		return err
	}
	unread := f.unreadable(ctx, source)
	f.able.mu.Lock()
	f.able.unread = unread
	f.able.mu.Unlock()
	c, err := f.configAt(ctx, source)
	if err != nil {
		return err
	}
	agents, err := f.agentsAt(ctx, source)
	if err != nil {
		return err
	}
	full := c.Machine.Pressure.over()
	known := map[string]bool{}
	look := func(need string, good, bad time.Duration, do func() error) {
		known[need] = true
		if ctx.Err() == nil {
			f.able.learn(need, good, bad, do)
		}
	}
	f.able.mu.Lock()
	f.able.items, f.able.full = c.Machine.Items, full
	f.able.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[name]
		look(repositoryOf(name), again, again, func() error { return r.there(ctx) })
		look(remoteOf(name), again, again, func() error {
			_, err := r.remote(ctx)
			return err
		})
	}
	for _, name := range slices.Sorted(maps.Keys(c.Secrets)) {
		look(secretOf(name), secretGood, secretBad, func() error {
			ctx, cancel := context.WithTimeout(ctx, trying)
			defer cancel()
			_, err := f.read(ctx, name, c.Secrets[name])
			return err
		})
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		look(agentOf(name), agentGood, agentBad, func() error {
			ctx, cancel := context.WithTimeout(ctx, trying)
			defer cancel()
			return f.answers(ctx, name, agents[name], c)
		})
	}
	f.learnTrials(ctx, c, look)
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	maps.DeleteFunc(f.able.found, func(need string, _ finding) bool { return !known[need] })
	return nil
}

func (r Repository) there(ctx context.Context) error {
	if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err != nil {
		return err
	}
	if r.tree().commit(ctx, "refs/heads/"+r.Branch) == "" {
		return fmt.Errorf("it has no branch %s", r.Branch)
	}
	return nil
}

func (f *Factory) tries(ctx context.Context, a Agent, dir string, c Config) engine.Report {
	s := session{id: newUUID(), dir: dir, config: c, prompt: question}
	defer os.RemoveAll(f.sessionDir(s.id))
	return f.ask(ctx, a, s, nil)
}

func fault(report engine.Report) error {
	why := strings.TrimSpace(string(report.Verdict) + ": " + report.Reason)
	switch {
	case report.Limit != nil:
		return engine.Waits(why)
	case report.Verdict != engine.Passed:
		return errors.New(why)
	}
	return nil
}

func (f *Factory) offer(ctx context.Context) json.RawMessage {
	o := f.able.offer(f.loaded())
	o.Runs = f.running()
	refused := f.refusals()
	if err := f.lacks(ctx); err != nil {
		if o = (offer{Cannot: err.Error(), Runs: o.Runs}); o.Runs != nil {
			o.Runs.Unread = ""
		}
	} else if o.Items == 0 && o.Load == nil && o.Runs == nil && len(refused) == 0 {
		return nil
	}
	o.Ends, o.Refused = f.ends.Load(), refused
	o.Waits = map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		f.waits.Range(func(id, why any) bool {
			if it := state.Items[id.(string)]; it != nil && !it.Ended {
				o.Waits[it.ID] = veil(why.(obstacle).why)
				if why.(obstacle).full {
					o.Places = append(o.Places, it.ID)
				}
			}
			return true
		})
	})
	text, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return text
}
