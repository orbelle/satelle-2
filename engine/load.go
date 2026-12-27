package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type file struct {
	Name    string
	Start   string
	Stuck   string
	Waits   string
	Urgent  bool
	Message string
	Look    *Look
	Steps   map[string]struct {
		Step
		Gates []any
	}
	Route []struct {
		Route
		Gates []any
	}
	Gates      map[string]Gate
	Principles map[string]Principle
	Queues     map[string]Queue
	Schedules  map[string]Schedule
	Workflows  *Rules
	Depends    *Depends
	Epics      *Epics
	CanRun     *CanRun `toml:"can_run"`
	Groups     []Group
	Waiting    *Waiting
	Requests   *Requests
	Criteria   *Criteria
	Inbox      *Inbox
}

type UnknownKey string

func (k UnknownKey) Error() string { return string(k) }

func Load(dir string) (*Set, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil || len(names) == 0 {
		return nil, fmt.Errorf("%s holds no TOML files", dir)
	}
	set := &Set{Workflows: map[string]Workflow{}, Gates: map[string]Gate{}, Queues: map[string]Queue{}, Principles: map[string]Principle{}, From: map[string]string{}}
	for _, name := range names {
		if err := set.add(name); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(name), err)
		}
	}
	return set, nil
}

func (s *Set) add(name string) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	var f file
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&f); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			line, _ := strict.Errors[0].Position()
			return UnknownKey(fmt.Sprintf("unknown key %s on line %d", strings.Join(strict.Errors[0].Key(), "."), line))
		}
		var wrong *toml.DecodeError
		if errors.As(err, &wrong) {
			line, _ := wrong.Position()
			return fmt.Errorf("line %d, %s: %w", line, strings.TrimSpace(strings.Split(string(data), "\n")[line-1]), err)
		}
		return err
	}
	var twice error
	once := func(what string) {
		if first, ok := s.From[what]; ok && twice == nil {
			twice = fmt.Errorf("%s is already written in %s", what, first)
		}
		s.From[what] = filepath.Base(name)
	}
	if f.Name != "" {
		once("workflow " + f.Name)
		if s.Workflows[f.Name], err = f.workflow(); err != nil {
			return err
		}
	} else if f.Start != "" || f.Stuck != "" || f.Waits != "" || f.Urgent || f.Message != "" || f.Look != nil || len(f.Steps) != 0 || len(f.Route) != 0 {
		return errors.New("it describes a workflow and gives it no name")
	}
	for k, g := range f.Gates {
		once("gate " + k)
		s.Gates[k] = g
	}
	for k, p := range f.Principles {
		once("principle " + k)
		s.Principles[k] = p
	}
	for k, q := range f.Queues {
		once("queue " + k)
		s.Queues[k] = q
	}
	for k, d := range f.Schedules {
		once("schedule " + k)
		if s.Schedules == nil {
			s.Schedules = map[string]Schedule{}
		}
		s.Schedules[k] = d
	}
	if f.Workflows != nil {
		once("table workflows")
		s.Rules = *f.Workflows
	}
	if f.Depends != nil {
		once("table depends")
		s.Depends = *f.Depends
	}
	if f.Epics != nil {
		once("table epics")
		s.Epics = f.Epics
	}
	if f.CanRun != nil {
		once("table can_run")
		s.CanRun = f.CanRun
	}
	if f.Waiting != nil {
		once("table waiting")
		s.Waiting = f.Waiting
	}
	if f.Requests != nil {
		once("table requests")
		s.Requests = f.Requests
	}
	if f.Criteria != nil {
		once("table criteria")
		s.Criteria = f.Criteria
	}
	if f.Inbox != nil {
		once("table inbox")
		s.Inbox = f.Inbox
	}
	s.Groups = append(s.Groups, f.Groups...)
	return twice
}

func (f file) workflow() (Workflow, error) {
	w := Workflow{Name: f.Name, Start: f.Start, Stuck: f.Stuck, Waits: f.Waits, Urgent: f.Urgent, Message: f.Message, Look: f.Look, Steps: map[string]Step{}}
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
