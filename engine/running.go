package engine

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRunningTaken = "running.taken"
	OpRunningSet   = "running.set"
)

type RunningChange struct {
	Key     string
	Machine string `json:",omitempty"`
	From    string `json:",omitempty"`
	To      string `json:",omitempty"`
}

func (c RunningChange) String() string {
	said := func(value string) string { return cmp.Or(value, "not set") }
	text := c.Key
	if c.Machine != "" {
		text += " on " + c.Machine
	}
	return text + " from " + said(c.From) + " to " + said(c.To)
}

type runningEvent struct {
	Changes []RunningChange `json:",omitempty"`
	Reason  string          `json:",omitempty"`
}

type RunningValue struct {
	Key     string
	Machine string `json:",omitempty"`
	Value   string
	Switched
}

type runningPlace struct{ key, machine string }

type Running struct {
	Taken  bool
	values map[runningPlace]RunningValue
}

func (r Running) With(changes []RunningChange, by string, at time.Time, reason string) Running {
	r.values = maps.Clone(r.values)
	if r.values == nil {
		r.values = map[runningPlace]RunningValue{}
	}
	for _, c := range changes {
		place := runningPlace{c.Key, c.Machine}
		if c.To == "" {
			delete(r.values, place)
			continue
		}
		r.values[place] = RunningValue{c.Key, c.Machine, c.To, Switched{by, at, reason}}
	}
	return r
}

func (r Running) Own(key, machine string) (RunningValue, bool) {
	v, ok := r.values[runningPlace{key, machine}]
	return v, ok
}

func (r Running) Of(key, machine string) (RunningValue, bool) {
	if v, ok := r.Own(key, machine); ok {
		return v, true
	}
	return r.Own(key, "")
}

func (r Running) All() []RunningValue {
	return slices.SortedFunc(maps.Values(r.values), func(a, b RunningValue) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Key, b.Key))
	})
}

func (r Running) Machines() (names []string) {
	for _, v := range r.All() {
		if v.Machine != "" && !slices.Contains(names, v.Machine) {
			names = append(names, v.Machine)
		}
	}
	return names
}

func RemoteOn(name string) string    { return "remotes." + name + ".on" }
func RemoteLimit(name string) string { return "remotes." + name + ".limit" }

func (r Running) remote(name string, def Remote) Remote {
	on, _ := r.Of(RemoteOn(name), "")
	limit, _ := r.Of(RemoteLimit(name), "")
	def.Off = on.Value == "false"
	def.Most, _ = strconv.Atoi(limit.Value)
	return def
}

func (b *Book) TakeRunning(changes []RunningChange, reason string, by Actor) error {
	return b.recordAll(by, "", func() ([]entry, error) {
		if b.f.applied.Running.Taken {
			return nil, nil
		}
		return []entry{{op: OpRunningTaken, payload: runningEvent{changes, reason}}}, nil
	})
}

func (b *Book) SetRunning(changes []RunningChange, reason string, judge func(Running) error, by Actor) error {
	return b.record(by, RightAnswer, func() (entry, error) {
		now := b.f.applied.Running
		if !now.Taken {
			return entry{}, refuse("the values of the files are not taken over yet, so no setting is changed")
		}
		if strings.TrimSpace(reason) == "" {
			return entry{}, refuse("a change of a running setting needs a reason")
		}
		full := slices.Clone(changes)
		for i, c := range full {
			was, set := now.Own(c.Key, c.Machine)
			where := c.Key
			if c.Machine != "" {
				where += " on " + c.Machine
			}
			switch {
			case slices.ContainsFunc(full[:i], func(o RunningChange) bool { return o.Key == c.Key && o.Machine == c.Machine }):
				return entry{}, refuse("%s is named twice", where)
			case c.To == "" && !set:
				return entry{}, refuse("%s is not set, so there is nothing to take back", where)
			case set && was.Value == c.To:
				return entry{}, refuse("%s is %s already", where, c.To)
			}
			full[i].From = was.Value
		}
		if err := judge(now.With(full, by.Name, b.now(), reason)); err != nil {
			return entry{}, err
		}
		return entry{op: OpRunningSet, payload: runningEvent{full, reason}}, nil
	})
}

func (f *folder) running(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	return with(e, func(v runningEvent) {
		f.applied.Running = f.applied.Running.With(v.Changes, e.Actor, at, v.Reason)
		f.applied.Running.Taken = true
	})
}
