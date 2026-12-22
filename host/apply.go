package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

type Applying struct {
	Commit  string
	Already bool
	Notes   []string
}

func (f *Factory) Apply(ctx context.Context, by engine.Actor) (Applying, error) {
	commit := f.tree().commit(ctx, "HEAD")
	if commit == "" {
		return Applying{}, errors.New("the factory repository has no commit to apply")
	}
	a := Applying{Commit: commit}
	set, notes, err := f.load(ctx, commit)
	a.Notes = notes
	if err != nil {
		return a, err
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) { a.Already = applied.Current == set.Version() })
	if a.Already {
		return a, nil
	}
	if err := f.stranded(ctx, commit); err != nil {
		return a, err
	}
	if err := f.keep(ctx, commit); err != nil {
		return a, err
	}
	_, err = f.Book.Apply(set, by)
	return a, err
}

func (f *Factory) stranded(ctx context.Context, commit string) error {
	c, err := f.configAt(ctx, commit)
	if err != nil {
		return err
	}
	agents, err := f.agentsAt(ctx, commit)
	if err != nil {
		return err
	}
	uses := map[string][]string{}
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for _, id := range state.Order {
			it := state.Items[id]
			set := applied.Sets[it.Version]
			if it.Ended || set.Workflows[it.Workflow].Steps[it.Step].Park {
				continue
			}
			if uses[id] = nil; it.Trial == nil {
				uses[id] = agentsOf(set, it.Workflow, map[string]bool{})
			}
		}
	})
	var faults []string
	for _, id := range slices.Sorted(maps.Keys(uses)) {
		for _, name := range uses[id] {
			if _, ok := agents[name]; !ok {
				faults = append(faults, fmt.Sprintf("%s has not ended and still uses agent %s, which %s no longer holds", id, name, agentsFile))
			}
		}
		name, err := f.target(id)
		if _, ok := c.Repositories[name]; err == nil && name != "" && !ok {
			faults = append(faults, fmt.Sprintf("%s has not ended and still uses repository %s, which %s no longer holds", id, name, configFile))
		}
	}
	if len(faults) != 0 {
		return errors.New(strings.Join(faults, "\n"))
	}
	return nil
}

func agentsOf(set *engine.Set, workflow string, seen map[string]bool) []string {
	if seen[workflow] {
		return nil
	}
	seen[workflow] = true
	flow := set.Workflows[workflow]
	var names []string
	judged := func(gates [][]string) {
		for _, gate := range slices.Concat(gates...) {
			names = append(names, set.Gates[gate].Agents...)
		}
	}
	for _, s := range flow.Steps {
		names = append(names, s.Agent)
		judged(append(slices.Clone(s.Gates), s.Needs))
		if s.Queue != "" {
			names = append(names, agentsOf(set, set.Queues[s.Queue].Workflow, seen)...)
		}
	}
	for _, r := range flow.Routes {
		judged(r.Gates)
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(name string) bool { return name == "" })
}

func (f *Factory) load(ctx context.Context, commit string) (*engine.Set, []string, error) {
	dir, err := f.substrate(ctx, commit)
	if err != nil {
		return nil, nil, err
	}
	set, notes, err := loadIn(dir)
	if set != nil {
		set.Source = commit
		set.Commit = f.about(ctx, commit)
	}
	return set, notes, err
}

func (f *Factory) about(ctx context.Context, commit string) (c engine.Commit) {
	said, _ := f.tree().line(ctx, "show", "--no-patch", "--no-show-signature", "--format=%cI%n%s", commit)
	date, title, _ := strings.Cut(said, "\n")
	c.Title = short(title)
	c.Date, _ = time.Parse(time.RFC3339, date)
	return c
}

func Check(root string) ([]string, error) {
	_, notes, err := loadIn(filepath.Join(root, folder))
	return notes, err
}

func loadIn(dir string) (*engine.Set, []string, error) {
	c, err := configIn(dir)
	if err != nil {
		return nil, nil, err
	}
	agents, err := agentsIn(dir)
	if err != nil {
		return nil, nil, err
	}
	set, err := engine.Load(filepath.Join(dir, "workflows"))
	if errors.As(err, new(engine.UnknownKey)) {
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, errors.New(strings.ReplaceAll(err.Error(), dir, folder))
	}
	set.People = c.People
	set.Trial = c.Trial
	set.Repositories = slices.Sorted(maps.Keys(c.Repositories))
	notes, err := engine.Check(set)
	if err != nil {
		return nil, notes, err
	}
	return set, append(notes, unfilled(set, c)...), missing(set, dir, c, agents)
}

func unfilled(set *engine.Set, c Config) []string {
	var notes []string
	held := map[string]bool{"": true, engine.Orchestrator: true}
	for name, roles := range c.People {
		held[name] = true
		for _, role := range roles {
			held[role] = true
		}
	}
	usable := map[string]bool{}
	for _, r := range c.Repositories {
		for _, name := range r.Secrets {
			usable[name] = true
		}
	}
	person := func(at string, names ...string) {
		if len(names) != 0 && !slices.ContainsFunc(names, func(name string) bool { return held[name] }) {
			notes = append(notes, fmt.Sprintf("%s is for %s, and people in %s names nobody who is that", at, strings.Join(names, " or "), configFile))
		}
	}
	secret := func(at string, list []string) {
		for _, name := range list {
			if !usable[name] {
				notes = append(notes, fmt.Sprintf("%s uses secret %s, and no repository in %s may use it", at, name, configFile))
			}
		}
	}
	for _, flow := range slices.Sorted(maps.Keys(set.Workflows)) {
		w := set.Workflows[flow]
		in := set.From["workflow "+flow] + ": workflow " + flow
		for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
			at := in + ", step " + name
			person(at, w.Steps[name].Person)
			secret(at, w.Steps[name].Secrets)
		}
		for i, r := range w.Routes {
			person(fmt.Sprintf("%s, route %d", in, i+1), r.By...)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
		at := set.From["gate "+name] + ": gate " + name
		person(at, set.Gates[name].Person)
		secret(at, set.Gates[name].Secrets)
	}
	for _, name := range slices.Sorted(maps.Keys(set.Queues)) {
		person(set.From["queue "+name]+": queue "+name, set.Queues[name].By...)
	}
	return notes
}

func missing(set *engine.Set, dir string, c Config, agents map[string]Agent) error {
	var faults []string
	scripts := func(at string, list ...string) {
		for _, name := range list {
			if name == "" {
				continue
			}
			info, err := os.Stat(scriptIn(dir, name))
			switch {
			case !filepath.IsLocal(name) || err != nil || info.IsDir():
				faults = append(faults, fmt.Sprintf("%s names script %q, and scripts/ does not hold it", at, name))
			case info.Mode()&0o111 == 0:
				faults = append(faults, fmt.Sprintf("%s names script %q, which is not executable", at, name))
			}
		}
	}
	skill := func(at, name string) {
		if name != "" && (!filepath.IsLocal(name) || !exists(skillIn(dir, name))) {
			faults = append(faults, fmt.Sprintf("%s names skill %q, and skills/ does not hold %s.md", at, name, name))
		}
	}
	agent := func(at string, list ...string) {
		for _, name := range list {
			if _, ok := agents[name]; name != "" && !ok {
				faults = append(faults, fmt.Sprintf("%s names agent %q, and %s does not hold it", at, name, agentsFile))
			}
		}
	}
	secret := func(at string, list ...string) {
		for _, name := range list {
			if _, ok := c.Secrets[name]; !ok {
				faults = append(faults, fmt.Sprintf("%s names secret %q, and %s does not hold it", at, name, configFile))
			}
		}
	}
	repository := func(at, name string) {
		if _, ok := c.Repositories[name]; name != "" && !ok {
			faults = append(faults, fmt.Sprintf("%s names repository %q, and %s does not hold it", at, name, configFile))
		}
	}
	if c.Trial != nil {
		secret(configFile+": trial", c.Trial.Secrets...)
	}
	for i, r := range set.Rules.Rule {
		repository(fmt.Sprintf("%s: workflows, rule %d", set.From["table workflows"], i+1), r.Repository)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Secrets)) {
		at := fmt.Sprintf("%s: secrets.%s", configFile, name)
		if c.Secrets[name].Command == "" {
			faults = append(faults, at+" has no command that reads it")
		}
		scripts(at, c.Secrets[name].Command)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		secret(fmt.Sprintf("%s: repositories.%s", configFile, name), c.Repositories[name].Secrets...)
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		for _, variable := range agents[name].SignIn {
			if _, ok := c.Secrets[variable]; ok {
				faults = append(faults, fmt.Sprintf("%s: agents.%s.sign_in names %s, which is a secret of %s, and no agent gets one", agentsFile, name, variable, configFile))
			}
		}
	}
	for _, flow := range slices.Sorted(maps.Keys(set.Workflows)) {
		for i, r := range set.Workflows[flow].Routes {
			repository(fmt.Sprintf("%s: workflow %s, route %d, when", set.From["workflow "+flow], flow, i+1), r.When.Repository)
		}
		steps := set.Workflows[flow].Steps
		for _, name := range slices.Sorted(maps.Keys(steps)) {
			s := steps[name]
			at := fmt.Sprintf("workflow %s, step %s", flow, name)
			scripts(at, append(slices.Clone(s.Commands), s.Command)...)
			secret(set.From["workflow "+flow]+": "+at, s.Secrets...)
			repository(set.From["workflow "+flow]+": "+at+", when", s.When.Repository)
			skill(at, s.Skill)
			agent(at, s.Agent)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
		g := set.Gates[name]
		at := "gate " + name
		scripts(at, g.Command, g.Ask, g.Answer)
		secret(set.From[at]+": "+at, g.Secrets...)
		repository(set.From[at]+": "+at+", when", g.When.Repository)
		skill(at, g.Review)
		agent(at, g.Agents...)
	}
	if len(faults) != 0 {
		return errors.New(strings.Join(faults, "\n"))
	}
	return nil
}

func scriptIn(dir, name string) string { return filepath.Join(dir, "scripts", name) }

func skillIn(dir, name string) string { return filepath.Join(dir, "skills", name+".md") }
