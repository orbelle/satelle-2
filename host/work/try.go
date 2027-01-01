package work

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) NewTrial(ctx context.Context, file, name string, by factory.Caller) (string, []string, error) {
	story, err := f.ReadStory(ctx, file)
	if err != nil {
		return "", nil, err
	}
	commit, err := f.CommitNamed(ctx, name)
	if err != nil {
		return "", nil, err
	}
	if err := f.HoldCommit(ctx, commit); err != nil {
		return "", nil, err
	}
	if err := f.mayLeave(ctx, commit); err != nil {
		return "", nil, err
	}
	set, notes, err := f.Load(ctx, commit)
	var agents map[string]factory.Agent
	if err == nil {
		agents, err = f.AgentsAt(ctx, commit)
	}
	if err == nil {
		err = factory.Levels(agents)
	}
	if err == nil {
		err = f.signsInAsApplied(ctx, agents)
	}
	if err != nil {
		return "", notes, fmt.Errorf("commit %.12s cannot be tried: %w", commit, err)
	}
	if err := f.KeepCommit(ctx, commit); err != nil {
		return "", notes, err
	}
	id, err := f.NewID("sto")
	if err != nil {
		return "", notes, err
	}
	if by.IsScript() {
		return id, notes, f.toScript(ctx, by, "trial", f.Book.TryFor(by.Item, id, story, set, by.Actor))
	}
	return id, notes, f.Book.Try(id, story, set, by.Actor)
}

func (f *Factory) LetTrialIn(ctx context.Context, by factory.Caller, id, to, reason string) error {
	return f.toScript(ctx, by, "move", f.Book.Admit(by.Item, id, to, factory.Veil(reason), by.Actor))
}

func (f *Factory) toScript(ctx context.Context, by factory.Caller, act string, err error) error {
	var refused engine.Refusal
	if !errors.As(err, &refused) {
		return err
	}
	return f.Refused(ctx, by, act, err)
}

func (f *Factory) MayTouch(by factory.Caller, id string) error {
	if !by.IsScript() || by.Proven && by.Item == id {
		return nil
	}
	if it, err := f.Item(id); err != nil || it.Trial == nil || it.Trial.Step == "" {
		return nil
	}
	return engine.Refusal(fmt.Sprintf("%s is a trial that a script raised, and no script of another item changes it", id))
}

func (f *Factory) Named(ctx context.Context, name string) string {
	return f.Tree().Commit(ctx, name)
}

func (f *Factory) CommitNamed(ctx context.Context, name string) (string, error) {
	if commit := f.Named(ctx, name); commit != "" {
		return commit, nil
	}
	if !factory.FullID.MatchString(name) {
		return "", fmt.Errorf("the factory repository has no commit %s: give the whole ID of one that its git remote has", name)
	}
	return name, nil
}

func (f *Factory) signsInAsApplied(ctx context.Context, agents map[string]factory.Agent) error {
	source, err := f.Source()
	if err != nil {
		return err
	}
	applied, err := f.AgentsAt(ctx, source)
	if err != nil {
		return err
	}
	var known []string
	for _, a := range applied {
		known = append(known, a.SignIn...)
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		for _, variable := range agents[name].SignIn {
			if !slices.Contains(known, variable) {
				return fmt.Errorf("%s: agents.%s.sign_in names %s, which no applied agent signs in with", factory.AgentsFile, name, variable)
			}
		}
	}
	return nil
}

func (f *Factory) sourceOf(item string) (string, error) {
	if commit := f.TrialOf(item); commit != "" {
		return commit, nil
	}
	return f.Source()
}

func (f *Factory) trials() map[string]string {
	found := map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Live {
			if it := state.Items[id]; it.Trial != nil {
				found[id] = it.Trial.Commit
			}
		}
	})
	return found
}

func CommitOf(commit string) string { return fmt.Sprintf("commit %.12s of the factory", commit) }

func (f *Factory) NeedOf(ctx context.Context, item, agent string) string {
	commit := f.TrialOf(item)
	if commit == "" {
		return factory.AgentOf(agent)
	}
	applied, tried, err := f.bothAgents(ctx, commit)
	if err == nil && reflect.DeepEqual(applied[agent], tried[agent]) {
		return factory.AgentOf(agent)
	}
	return AgentAtCommit(agent, commit)
}

func (f *Factory) bothAgents(ctx context.Context, commit string) (applied, tried map[string]factory.Agent, err error) {
	source, err := f.Source()
	if err != nil {
		return nil, nil, err
	}
	if applied, err = f.AgentsAt(ctx, source); err != nil {
		return nil, nil, err
	}
	tried, err = f.AgentsAt(ctx, commit)
	return applied, tried, err
}

func AgentAtCommit(name, commit string) string {
	return factory.AgentOf(name) + " of " + CommitOf(commit)
}

func (f *Factory) LearnTrials(ctx context.Context, c factory.Config, applied map[string]factory.Agent, look func(need string, good, bad time.Duration, do func() error)) {
	for _, commit := range slices.Compact(slices.Sorted(maps.Values(f.trials()))) {
		look(CommitOf(commit), factory.Again, factory.Again, func() error { return f.HoldCommit(ctx, commit) })
		if f.Tree().Commit(ctx, commit) == "" {
			continue
		}
		tried, err := f.AgentsHere(ctx, commit)
		if err != nil {
			f.Say(fmt.Sprintf("the agents of %s cannot be read: %v", CommitOf(commit), err))
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(tried)) {
			if reflect.DeepEqual(applied[name], tried[name]) {
				continue
			}
			look(AgentAtCommit(name, commit), factory.AgentGood, factory.AgentBad, func() error {
				ctx, cancel := context.WithTimeout(ctx, factory.Trying)
				defer cancel()
				r := f.Tries(ctx, tried[name], f.Root, c)
				if r.Limit != nil {
					return nil
				}
				return factory.Fault(r)
			})
		}
	}
}

func (f *Factory) shareTrials(ctx context.Context, tell func(string)) {
	for id, commit := range f.trials() {
		key := CommitOf(commit) + " for " + id
		if _, done := f.Pushed.Load(key); done {
			continue
		}
		if until, ok := f.Paused.Load(key); ok && time.Now().Before(until.(time.Time)) {
			continue
		}
		err := f.HoldCommit(ctx, commit)
		var remote string
		if err == nil {
			remote, err = f.Remote(ctx)
		}
		if err == nil {
			pushing, cancel := context.WithTimeout(ctx, factory.Bringing)
			_, err = f.Tree().Git(pushing, "push", "--quiet", remote, commit+":"+factory.Shared(id, commit))
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			f.Paused.Store(key, time.Now().Add(factory.Pause))
			tell(fmt.Sprintf("%s, which %s is a trial of, is not shared with the git remote: %v", CommitOf(commit), id, err))
			continue
		}
		f.Pushed.Store(key, commit)
	}
}

func (f *Factory) SweepTrials(ctx context.Context) error {
	for _, it := range f.endedTrials.next(f) {
		if it.Trial != nil {
			f.overTrials = append(f.overTrials, factory.Shared(it.ID, it.Trial.Commit))
			f.Pushed.Delete(CommitOf(it.Trial.Commit) + " for " + it.ID)
		}
	}
	if len(f.overTrials) == 0 {
		return nil
	}
	remote, err := f.Remote(ctx)
	if err != nil {
		return nil
	}
	err = f.Tree().DropShared(ctx, remote, func(ref string) bool { return slices.Contains(f.overTrials, ref) })
	if err == nil {
		f.overTrials = nil
	}
	return err
}

func (f *Factory) Unshared(item string) string {
	commit := f.TrialOf(item)
	if commit == "" {
		return ""
	}
	if _, done := f.Pushed.Load(CommitOf(commit) + " for " + item); !done {
		return CommitOf(commit) + " is not at the git remote yet"
	}
	return ""
}
