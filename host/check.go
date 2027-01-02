package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
)

const (
	repositoryGood = time.Minute
	askLife        = time.Hour
	checkFile      = "check.json"
	AsksFolder     = "asks"
)

func scriptOf(name string) string { return factory.OfScripts + name }

func (f *Factory) asksHere(now time.Time) (asks []factory.Ask) {
	files, _ := filepath.Glob(f.Runtime(AsksFolder, "*.json"))
	for _, file := range files {
		var one factory.Ask
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if json.Unmarshal(data, &one) != nil || now.Sub(one.At) >= askLife {
			os.Remove(file)
			continue
		}
		asks = append(asks, one)
	}
	return asks
}

func (f *Factory) takeAsks(now time.Time) {
	mine, me, open := f.asksHere(now), f.Role.This(), map[string]bool{}
	of := func(asks []factory.Ask) {
		for _, one := range asks {
			if one.Host == me {
				open[one.ID] = true
			}
		}
	}
	of(mine)
	for _, h := range f.Role.Known() {
		if !h.This && !h.Gone {
			o, _ := factory.Offered(h)
			of(o.Asks)
		}
	}
	news := f.Able.Hears(open, now)
	f.Able.Mu.Lock()
	changed := !slices.Equal(f.Able.Asks, mine)
	f.Able.Asks = mine
	f.Able.Mu.Unlock()
	if news || changed {
		f.Share.Hurry.Store(true)
	}
}

func (f *Factory) CheckScript(ctx context.Context, c factory.Config) error {
	return f.ScriptPasses(ctx, c, c.Machine.Check, f.Environ(c), nil)
}

type learning struct {
	config factory.Config
	agents map[string]factory.Agent
	known  map[string]bool
	all    sync.WaitGroup
}

func (f *Factory) Learn(ctx context.Context) error {
	f.takeAsks(time.Now())
	l, err := f.looks(ctx)
	if l == nil || err != nil {
		return err
	}
	l.all.Wait()
	f.Able.Sees(l.known)
	return errors.Join(f.NoteLacks(), f.NoteWords(), f.NoteCheck())
}

func (f *Factory) looks(ctx context.Context) (*learning, error) {
	f.Able.Turn.Lock()
	defer f.Able.Turn.Unlock()
	source, err := f.Source()
	if err != nil {
		return nil, err
	}
	if f.LacksAt(ctx, source) != nil {
		return nil, nil
	}
	unread := f.Unreadable(ctx, source)
	f.Able.Mu.Lock()
	f.Able.Unread = unread
	f.Able.Mu.Unlock()
	c, err := f.ConfigAt(ctx, source)
	if err != nil {
		return nil, err
	}
	own, err := f.Itself(ctx, source)
	if err != nil {
		return nil, err
	}
	others := slices.DeleteFunc(slices.Collect(maps.Keys(c.Repositories)), func(name string) bool { return slices.Contains(own, name) })
	f.Able.Mu.Lock()
	f.Able.Others = others
	f.Able.Mu.Unlock()
	all, err := f.AgentsAt(ctx, source)
	if err != nil {
		return nil, err
	}
	agents, err := f.AgentsHere(ctx, source)
	if err != nil {
		return nil, err
	}
	tools, err := f.ToolsAt(ctx, source)
	if err != nil {
		return nil, err
	}
	self, many := f.Self(), f.Role.Many()
	if err := f.Settle(c); err != nil {
		return nil, err
	}
	number, _ := f.Allows(c)
	f.Able.May(number)
	f.Able.Lists(source, many, all, tools)
	l, began := &learning{config: c, agents: agents, known: map[string]bool{}}, time.Now()
	idle := f.Able.Rests(self.TakesNone())
	var later []func()
	look := func(need string, good, bad time.Duration, do func() error) {
		l.known[need] = true
		if idle || ctx.Err() != nil {
			return
		}
		later = append(later, func() {
			f.Able.Learn(need, good, bad, func() error {
				err := do()
				if ctx.Err() != nil {
					return factory.ErrCut
				}
				return err
			})
		})
	}
	f.lookAtParts(ctx, l, tools, look)
	parts := slices.Sorted(maps.Keys(l.known))
	if factory.KeepsApart != nil {
		look(factory.SetApart, factory.AccessGood, factory.Again, factory.KeepsApart)
	}
	var inForce *engine.Set
	f.Book.View(func(applied engine.Applied, _ engine.State) { inForce = applied.Sets[applied.Current] })
	if limit := f.MemoryToHold(c, inForce); limit != 0 {
		look(factory.HoldsRun, factory.AccessGood, factory.SecretBad, func() error { return f.HoldsMemory(ctx, c, limit) })
	}
	f.lookAtTools(ctx, tools, factory.Tool.Scoped, look)
	f.LookAtWords(ctx, c, look)
	if self.TakesAny() {
		f.lookAtSecrets(ctx, c, many, look)
	}
	if many && !self.TakesNone() {
		f.LearnTrials(ctx, c, agents, look)
	}
	f.Able.KeepOnly(l.known, parts, began)
	for _, do := range later {
		l.all.Go(do)
	}
	return l, nil
}

func (f *Factory) lookAtTools(ctx context.Context, tools map[string]factory.Tool, which func(factory.Tool) bool, look factory.Learner) {
	began := time.Now()
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if t := tools[name]; which(t) {
			look(factory.ToolOf(name, t.Version), factory.AccessGood, factory.Again, func() error {
				err := f.LacksTool(ctx, name, t)
				if err != nil && t.Gone(name, err.Error()) {
					f.Able.LosesProgram(name, t, began)
				}
				return err
			})
		}
	}
}

func (f *Factory) lookAtParts(ctx context.Context, l *learning, tools map[string]factory.Tool, look factory.Learner) {
	c := l.config
	f.lookAtTools(ctx, tools, factory.Tool.Everywhere, look)
	factory.ConcealKeys(l.agents)
	for _, name := range slices.Sorted(maps.Keys(l.agents)) {
		since := f.Able.AsksSince(factory.AgentOf(name))
		look(factory.AgentOf(name), factory.AgentGood, factory.AgentBad, func() error { return f.Answers(ctx, name, l.agents[name], c, l.agents, since) })
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r, begun := c.Repositories[name], f.Begun.Repositories[name]
		look(factory.RepositoryOf(name), repositoryGood, factory.Again, func() error {
			err := r.There(ctx)
			if err != nil && begun != "" {
				return errors.New(begun)
			}
			return err
		})
		look(factory.RemoteOf(name), factory.AccessGood, factory.Pause, func() error {
			remote, err := r.Remote(ctx)
			switch {
			case err != nil && begun != "":
				return errors.New(begun)
			case err != nil && !f.Role.Started:
				return factory.NoRemote(err.Error())
			case err != nil:
				return err
			}
			return r.Lets(ctx, remote)
		})
	}
	if c.Machine.Check != "" {
		look(scriptOf(c.Machine.Check), factory.AccessGood, factory.SecretBad, func() error { return f.CheckScript(ctx, c) })
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		n := c.Checks[name]
		look(n.Need(name), factory.AccessGood, factory.SecretBad, func() error {
			said, err := f.ScriptSays(ctx, c, n.Script, f.Environ(c), nil)
			if err != nil {
				return err
			}
			return factory.SaysWell(said)
		})
	}
}

func (f *Factory) lookAtSecrets(ctx context.Context, c factory.Config, many bool, look factory.Learner) {
	names := slices.Sorted(maps.Keys(c.Secrets))
	if !many {
		unread := f.Able.UnreadSecrets()
		names = slices.DeleteFunc(names, func(name string) bool {
			return (c.Pool == nil || c.Pool.Secret != name) && !slices.Contains(unread, name) && len(f.Able.OfTools([]string{factory.SecretOf(name)})) == 0
		})
	}
	for _, name := range names {
		look(factory.SecretOf(name), factory.SecretGood, factory.SecretBad, func() error {
			_, err := f.ReadWithTools(ctx, c, name)
			return err
		})
	}
}

func (f *Factory) NoteCheck() error {
	f.Able.Noting.Lock()
	defer f.Able.Noting.Unlock()
	c := f.CheckNow()
	same := *c
	same.At, same.Parts = time.Time{}, slices.Clone(c.Parts)
	for i := range same.Parts {
		same.Parts[i].At = time.Time{}
	}
	said, err := json.Marshal(same)
	if err != nil || string(said) == f.Able.Said {
		return err
	}
	text, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := factory.ReplaceFile(f.Runtime(checkFile), string(text)); err != nil {
		return err
	}
	if len(c.Answered) != 0 {
		f.Share.Hurry.Store(true)
	}
	f.Able.Said = string(said)
	return nil
}

func (f *Factory) keptCheck() *cloud.Check {
	var c cloud.Check
	data, err := os.ReadFile(f.Runtime(checkFile))
	if err != nil || json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

func (f *Factory) checkOf(id int64) (c *cloud.Check, cannot string) {
	j, err := f.Membership()
	if err != nil {
		return nil, err.Error()
	}
	if j == nil {
		return f.keptCheck(), ""
	}
	i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.ID == id })
	switch {
	case i < 0:
		return nil, "it is no machine of this factory any more"
	case j.Hosts[i].This:
		return f.keptCheck(), ""
	case j.Hosts[i].Gone || !j.Hosts[i].Serves:
		return nil, "its serve does not run"
	case j.Hosts[i].Cannot() != "":
		return nil, j.Hosts[i].Cannot()
	case j.Hosts[i].Check() == nil:
		return nil, share.NoCheck
	}
	return j.Hosts[i].Check(), ""
}

func (f *Factory) CheckMachine(ctx context.Context, name string) (called string, c cloud.Check, err error) {
	h, called, err := f.HostNamed(ctx, name)
	if err != nil {
		return "", c, err
	}
	if !f.Serving() {
		return called, c, engine.Refusal("no serve runs here, and it is the serve that checks: run satelle serve")
	}
	if _, cannot := f.checkOf(h.ID); cannot != "" {
		return called, c, engine.Refusal(fmt.Sprintf("%s is not checked: %s", called, cannot))
	}
	one := factory.Ask{ID: factory.NewUUID(), Host: h.ID, At: time.Now()}
	text, err := json.Marshal(one)
	if err != nil {
		return called, c, err
	}
	file := f.Runtime(AsksFolder, one.ID+".json")
	if err := errors.Join(os.MkdirAll(f.Runtime(AsksFolder), 0o700), factory.ReplaceFile(file, string(text))); err != nil {
		return called, c, err
	}
	defer os.Remove(file)
	for ctx.Err() == nil {
		now, cannot := f.checkOf(h.ID)
		switch {
		case !f.Serving():
			return called, c, errors.New("the serve here ended before the check of " + called)
		case cannot != "":
			return called, c, fmt.Errorf("the check of %s has no result: %s", called, cannot)
		case now != nil && (now.State == cloud.CheckPassed || now.State == cloud.CheckFailed) && slices.Contains(now.Answered, one.ID):
			return called, *now, nil
		case f.keptCheck() == nil && time.Since(one.At) >= factory.Silence:
			return called, c, errors.New("the serve here does not know the machine check: run satelle update, or start serve again")
		case time.Since(one.At) >= askLife:
			return called, c, fmt.Errorf("%s did not answer in %s", called, engine.Duration(askLife))
		}
		factory.Wait(ctx, factory.Every/2)
	}
	return called, c, ctx.Err()
}
