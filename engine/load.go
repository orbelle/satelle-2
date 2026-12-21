package engine

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type file struct {
	Name      string
	Start     string
	Stuck     string
	Steps     map[string]stepFile
	Route     []routeFile
	Gates     map[string]Gate
	Queues    map[string]Queue
	Workflows *Rules
	Depends   *Depends
	Groups    []Group
}

type stepFile struct {
	Step
	Gates []any
}

type routeFile struct {
	Route
	Gates []any
}

func Load(dir string) (*Set, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s holds no TOML files", dir)
	}
	set := &Set{Workflows: map[string]Workflow{}, Gates: map[string]Gate{}, Queues: map[string]Queue{}}
	from := map[string]string{}
	for _, name := range names {
		if err := set.add(name, from); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(name), err)
		}
	}
	return set, nil
}

func (s *Set) add(name string, from map[string]string) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	var f file
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&f); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			var keys []string
			for _, e := range strict.Errors {
				line, _ := e.Position()
				keys = append(keys, fmt.Sprintf("%s on line %d", strings.Join(e.Key(), "."), line))
			}
			return fmt.Errorf("unknown key %s", strings.Join(keys, ", "))
		}
		return err
	}
	once := func(what string) error {
		if first, ok := from[what]; ok {
			return fmt.Errorf("%s is already written in %s", what, first)
		}
		from[what] = filepath.Base(name)
		return nil
	}
	if f.Name != "" {
		if err := once("workflow " + f.Name); err != nil {
			return err
		}
		if s.Workflows[f.Name], err = f.workflow(); err != nil {
			return err
		}
	} else if f.Start != "" || f.Stuck != "" || len(f.Steps) != 0 || len(f.Route) != 0 {
		return errors.New("it describes a workflow and gives it no name")
	}
	for _, k := range slices.Sorted(maps.Keys(f.Gates)) {
		if err := once("gate " + k); err != nil {
			return err
		}
		s.Gates[k] = f.Gates[k]
	}
	for _, k := range slices.Sorted(maps.Keys(f.Queues)) {
		if err := once("queue " + k); err != nil {
			return err
		}
		s.Queues[k] = f.Queues[k]
	}
	if f.Workflows != nil {
		if err := once("table workflows"); err != nil {
			return err
		}
		s.Rules = *f.Workflows
	}
	if f.Depends != nil {
		if err := once("table depends"); err != nil {
			return err
		}
		s.Depends = *f.Depends
	}
	s.Groups = append(s.Groups, f.Groups...)
	return nil
}

func (f file) workflow() (Workflow, error) {
	w := Workflow{Name: f.Name, Start: f.Start, Stuck: f.Stuck, Steps: map[string]Step{}}
	var err error
	for name, s := range f.Steps {
		if s.Step.Gates, err = groups(s.Gates); err != nil {
			return w, fmt.Errorf("step %s: %w", name, err)
		}
		w.Steps[name] = s.Step
	}
	for i, r := range f.Route {
		if r.Route.Gates, err = groups(r.Gates); err != nil {
			return w, fmt.Errorf("route %d: %w", i+1, err)
		}
		w.Routes = append(w.Routes, r.Route)
	}
	return w, nil
}

func groups(list []any) ([][]string, error) {
	var out [][]string
	for _, entry := range list {
		inner, ok := entry.([]any)
		if !ok {
			inner = []any{entry}
		}
		var group []string
		for _, e := range inner {
			name, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("gates holds %v, which is neither a name nor a list of names", e)
			}
			group = append(group, name)
		}
		if len(group) != 0 {
			out = append(out, group)
		}
	}
	return out, nil
}
