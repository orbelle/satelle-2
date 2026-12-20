package kernel

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

const TaskKind = "task"

type Schedule struct {
	Workflow string `toml:"workflow"`
	Every    string `toml:"every"`
	Offset   string `toml:"offset" json:",omitempty"`
	Member   string `toml:"member" json:",omitempty"`
	Moved    bool   `toml:"moved" json:",omitempty"`
}

var taskName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (s Schedule) Period() (every, offset time.Duration, err error) {
	if every, err = ParseWindow(s.Every); err != nil {
		return 0, 0, err
	}
	if every <= 0 {
		return 0, 0, errors.New("every is missing")
	}
	if offset, err = ParseWindow(s.Offset); err != nil {
		return 0, 0, err
	}
	if offset >= every {
		return 0, 0, fmt.Errorf("offset %s is not shorter than every %s", s.Offset, s.Every)
	}
	return every, offset, nil
}

func (s Schedule) Latest(now time.Time) (time.Time, error) {
	every, offset, err := s.Period()
	if err != nil {
		return time.Time{}, err
	}
	since := now.UTC().Sub(time.Unix(0, 0).UTC().Add(offset))
	periods := since / every
	if since < 0 && since%every != 0 {
		periods--
	}
	return time.Unix(0, 0).UTC().Add(offset + periods*every), nil
}

func (s Schedule) Next(now time.Time) (time.Time, error) {
	latest, err := s.Latest(now)
	if err != nil {
		return time.Time{}, err
	}
	every, _, _ := s.Period()
	return latest.Add(every), nil
}

func (p Process) ScheduleMember(s Schedule) (string, bool) {
	if s.Member != "" {
		_, ok := p.Members[s.Member]
		return s.Member, ok
	}
	if len(p.Members) != 1 {
		return "", false
	}
	for name := range p.Members {
		return name, true
	}
	return "", false
}

func (p Process) DiagnoseSchedules() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Schedules) {
		s, loc := p.Schedules[name], "schedules."+name
		if !taskName.MatchString(name) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("task name %q is not a name", name), "its runs cannot be named",
				"name the task with letters, digits, dot, underscore or hyphen"))
		}
		flow, ok := p.Workflows[s.Workflow]
		switch {
		case s.Workflow == "":
			out = append(out, diagnostic(repoFile, loc+".workflow", "the schedule names no workflow", "the task has nothing to run",
				"name a declared workflow of kind task"))
		case !ok:
			out = append(out, diagnostic(repoFile, loc+".workflow", fmt.Sprintf("undeclared workflow %q", s.Workflow), "the task has nothing to run",
				"declare the workflow under .satelle/workflows/ or name a declared one"))
		case flow.Kind != TaskKind && !s.Moved:
			out = append(out, diagnostic(repoFile, loc+".workflow", fmt.Sprintf("workflow %q carries kind %q, not %s", s.Workflow, flow.Kind, TaskKind),
				"a scheduled run is an item of kind task", "set kind = \"task\" on the workflow, or schedule a workflow of kind task"))
		}
		if _, _, err := s.Period(); err != nil {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("unreadable schedule: %v", err), "the task never falls due",
				"set every to a positive count and a unit d, h or m (for example every = \"1d\"), and offset shorter than every"))
		}
		if _, ok := p.ScheduleMember(s); !ok {
			msg := fmt.Sprintf("undeclared member %q", s.Member)
			if s.Member == "" {
				msg = "the schedule names no member and the factory declares more than one"
			}
			out = append(out, diagnostic(repoFile, loc+".member", msg, "the task's runs have no repository", "name a declared member"))
		}
	}
	return out
}
