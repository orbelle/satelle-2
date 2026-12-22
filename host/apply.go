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
	if source, _ := f.source(); source == commit {
		a.Already = true
		return a, nil
	}
	if _, err := f.tree().git(ctx, "update-ref", "refs/satelle/applied/"+commit, commit); err != nil {
		return a, err
	}
	_, err = f.Book.Apply(set, by)
	return a, err
}

func (f *Factory) load(ctx context.Context, commit string) (*engine.Set, []string, error) {
	dir, err := f.substrate(ctx, commit)
	if err != nil {
		return nil, nil, err
	}
	if _, err := f.configAt(ctx, commit); err != nil {
		return nil, nil, err
	}
	agents, err := f.agentsAt(ctx, commit)
	if err != nil {
		return nil, nil, err
	}
	set, err := engine.Load(filepath.Join(dir, "workflows"))
	if err != nil {
		return nil, nil, errors.New(strings.ReplaceAll(err.Error(), dir, folder))
	}
	set.Source = commit
	notes, err := engine.Check(set)
	if err != nil {
		return nil, notes, err
	}
	return set, notes, missing(set, dir, agents)
}

func missing(set *engine.Set, dir string, agents map[string]Agent) error {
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
	for _, flow := range slices.Sorted(maps.Keys(set.Workflows)) {
		steps := set.Workflows[flow].Steps
		for _, name := range slices.Sorted(maps.Keys(steps)) {
			s := steps[name]
			at := fmt.Sprintf("workflow %s, step %s", flow, name)
			scripts(at, append(slices.Clone(s.Commands), s.Command)...)
			skill(at, s.Skill)
			agent(at, s.Agent)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
		g := set.Gates[name]
		at := "gate " + name
		scripts(at, g.Command, g.Ask, g.Answer)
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
