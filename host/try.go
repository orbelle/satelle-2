package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

var fullID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func (f *Factory) NewTrial(ctx context.Context, file, name string, by Caller) (string, []string, error) {
	story, err := f.readStory(ctx, file)
	if err != nil {
		return "", nil, err
	}
	commit, err := f.CommitNamed(ctx, name)
	if err != nil {
		return "", nil, err
	}
	if err := f.hold(ctx, commit); err != nil {
		return "", nil, err
	}
	if err := f.mayLeave(ctx, commit); err != nil {
		return "", nil, err
	}
	set, notes, err := f.load(ctx, commit)
	var agents map[string]Agent
	if err == nil {
		agents, err = f.agentsAt(ctx, commit)
	}
	if err == nil {
		err = levels(agents)
	}
	if err == nil {
		err = f.signsInAsApplied(ctx, agents)
	}
	if err != nil {
		return "", notes, fmt.Errorf("commit %.12s cannot be tried: %w", commit, err)
	}
	if err := f.keepCommit(ctx, commit); err != nil {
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

func (f *Factory) LetTrialIn(ctx context.Context, by Caller, id, to, reason string) error {
	return f.toScript(ctx, by, "move", f.Book.Admit(by.Item, id, to, veil(reason), by.Actor))
}

func (f *Factory) toScript(ctx context.Context, by Caller, act string, err error) error {
	var refused engine.Refusal
	if !errors.As(err, &refused) {
		return err
	}
	return f.Refused(ctx, by, act, err)
}

func (f *Factory) mayTry(item string) (may bool) {
	f.Book.View(func(applied engine.Applied, state engine.State) { may = engine.MayTry(applied, state, item) == nil })
	return may
}

func (f *Factory) MayTouch(by Caller, id string) error {
	if !by.IsScript() || by.Proven && by.Item == id {
		return nil
	}
	if it, err := f.item(id); err != nil || it.Trial == nil || it.Trial.Step == "" {
		return nil
	}
	return engine.Refusal(fmt.Sprintf("%s is a trial that a script raised, and no script of another item changes it", id))
}

func (f *Factory) Named(ctx context.Context, name string) string {
	return f.tree().commit(ctx, name)
}

func (f *Factory) CommitNamed(ctx context.Context, name string) (string, error) {
	if commit := f.Named(ctx, name); commit != "" {
		return commit, nil
	}
	if !fullID.MatchString(name) {
		return "", fmt.Errorf("the factory repository has no commit %s: give the whole ID of one that its git remote has", name)
	}
	return name, nil
}

func (f *Factory) keepCommit(ctx context.Context, commit string) error {
	_, err := f.tree().git(ctx, "update-ref", "refs/satelle/applied/"+commit, commit)
	return err
}

func (f *Factory) signsInAsApplied(ctx context.Context, agents map[string]Agent) error {
	source, err := f.source()
	if err != nil {
		return err
	}
	applied, err := f.agentsAt(ctx, source)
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
				return fmt.Errorf("%s: agents.%s.sign_in names %s, which no applied agent signs in with", agentsFile, name, variable)
			}
		}
	}
	return nil
}

func (f *Factory) trialOf(item string) string {
	born, _, _ := f.Book.Born(item)
	return born.Trial
}

func (f *Factory) sourceOf(item string) (string, error) {
	if commit := f.trialOf(item); commit != "" {
		return commit, nil
	}
	return f.source()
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

func commitOf(commit string) string { return fmt.Sprintf("commit %.12s of the factory", commit) }

func (f *Factory) needOf(ctx context.Context, item, agent string) string {
	commit := f.trialOf(item)
	if commit == "" {
		return agentOf(agent)
	}
	applied, tried, err := f.bothAgents(ctx, commit)
	if err == nil && reflect.DeepEqual(applied[agent], tried[agent]) {
		return agentOf(agent)
	}
	return agentAt(agent, commit)
}

func (f *Factory) bothAgents(ctx context.Context, commit string) (applied, tried map[string]Agent, err error) {
	source, err := f.source()
	if err != nil {
		return nil, nil, err
	}
	if applied, err = f.agentsAt(ctx, source); err != nil {
		return nil, nil, err
	}
	tried, err = f.agentsAt(ctx, commit)
	return applied, tried, err
}

func agentAt(name, commit string) string { return agentOf(name) + " of " + commitOf(commit) }

func (f *Factory) learnTrials(ctx context.Context, c Config, applied map[string]Agent, look func(need string, good, bad time.Duration, do func() error)) {
	for _, commit := range slices.Compact(slices.Sorted(maps.Values(f.trials()))) {
		look(commitOf(commit), again, again, func() error { return f.hold(ctx, commit) })
		if f.tree().commit(ctx, commit) == "" {
			continue
		}
		tried, err := f.agentsHere(ctx, commit)
		if err != nil {
			f.tell(fmt.Sprintf("the agents of %s cannot be read: %v", commitOf(commit), err))
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(tried)) {
			if reflect.DeepEqual(applied[name], tried[name]) {
				continue
			}
			look(agentAt(name, commit), agentGood, agentBad, func() error {
				ctx, cancel := context.WithTimeout(ctx, trying)
				defer cancel()
				r := f.tries(ctx, tried[name], f.Root, c)
				if r.Limit != nil {
					return nil
				}
				return fault(r)
			})
		}
	}
}

func (f *Factory) shareTrials(ctx context.Context, tell func(string)) {
	for id, commit := range f.trials() {
		key := commitOf(commit) + " for " + id
		if _, done := f.pushed.Load(key); done {
			continue
		}
		if until, ok := f.paused.Load(key); ok && time.Now().Before(until.(time.Time)) {
			continue
		}
		err := f.hold(ctx, commit)
		var remote string
		if err == nil {
			remote, err = f.remote(ctx)
		}
		if err == nil {
			pushing, cancel := context.WithTimeout(ctx, bringing)
			_, err = f.tree().git(pushing, "push", "--quiet", remote, commit+":"+shared(id, commit))
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			f.paused.Store(key, time.Now().Add(pause))
			tell(fmt.Sprintf("%s, which %s is a trial of, is not shared with the git remote: %v", commitOf(commit), id, err))
			continue
		}
		f.pushed.Store(key, commit)
	}
}

func (f *Factory) sweepTrials(ctx context.Context) error {
	for _, it := range f.endedTrials.next(f) {
		if it.Trial != nil {
			f.overTrials = append(f.overTrials, shared(it.ID, it.Trial.Commit))
			f.pushed.Delete(commitOf(it.Trial.Commit) + " for " + it.ID)
		}
	}
	if len(f.overTrials) == 0 {
		return nil
	}
	remote, err := f.remote(ctx)
	if err != nil {
		return nil
	}
	err = f.tree().dropShared(ctx, remote, func(ref string) bool { return slices.Contains(f.overTrials, ref) })
	if err == nil {
		f.overTrials = nil
	}
	return err
}

func (f *Factory) unshared(item string) string {
	commit := f.trialOf(item)
	if commit == "" {
		return ""
	}
	if _, done := f.pushed.Load(commitOf(commit) + " for " + item); !done {
		return commitOf(commit) + " is not at the git remote yet"
	}
	return ""
}
