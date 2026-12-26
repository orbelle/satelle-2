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

	RunningItems    = "machine.items"
	RunningDynamic  = "machine.dynamic"
	RunningLimit    = "parallel.limit"
	RunningLoad     = "machine.load."
	RunningPressure = "machine.pressure."

	AnyRemote = "NAME"
)

type RunningKind struct {
	Says  string
	Plain func(value string) (string, bool)
}

var (
	RunningCount = RunningKind{"a whole number of at least 1", func(value string) (string, bool) {
		n, err := strconv.Atoi(value)
		return strconv.Itoa(n), err == nil && n >= 1
	}}
	RunningEither = RunningKind{"true or false", func(value string) (string, bool) { return value, value == "true" || value == "false" }}

	runningPercentage = RunningKind{"a percentage from 0 to 100", func(value string) (string, bool) {
		n, err := strconv.ParseFloat(value, 64)
		return strconv.FormatFloat(n, 'f', -1, 64), err == nil && n >= 0 && n <= 100
	}}
	runningLength = RunningKind{"a length of time above 0, such as 30s or 5m", func(value string) (string, bool) {
		var d Duration
		err := d.UnmarshalText([]byte(value))
		text := d.String()
		if strings.HasSuffix(text, "m0s") {
			text = strings.TrimSuffix(text, "0s")
		}
		if strings.HasSuffix(text, "h0m") {
			text = strings.TrimSuffix(text, "0m")
		}
		return text, err == nil && d > 0
	}}
)

type RunningKey struct {
	Name string
	Kind RunningKind
}

var RunningKeys = []RunningKey{
	{RunningItems, RunningCount},
	{RunningDynamic, RunningEither},
	{RunningLoad + "cpu", runningPercentage},
	{RunningLoad + "memory", runningPercentage},
	{RunningLoad + "pressure.cpu", runningPercentage},
	{RunningLoad + "pressure.memory", runningPercentage},
	{RunningLoad + "pressure.io", runningPercentage},
	{RunningLoad + "down", runningLength},
	{RunningLoad + "up", runningLength},
	{RunningPressure + "cpu", runningPercentage},
	{RunningPressure + "memory", runningPercentage},
	{RunningPressure + "io", runningPercentage},
	{RunningLimit, RunningCount},
	{RemoteOn(AnyRemote), RunningEither},
	{RemoteLimit(AnyRemote), RunningCount},
}

var runningAssumed = map[string]string{RunningLoad + "cpu": "85", RunningLoad + "memory": "10", RunningLoad + "down": "1m", RunningLoad + "up": "3m"}

func (k RunningKey) OfMachine() bool { return strings.HasPrefix(k.Name, "machine.") }

func (k RunningKey) Of(remotes []string) (names []string) {
	if !strings.Contains(k.Name, AnyRemote) {
		return []string{k.Name}
	}
	for _, name := range remotes {
		names = append(names, strings.Replace(k.Name, AnyRemote, name, 1))
	}
	return names
}

func RunningNamed(name string, remotes []string) (RunningKey, error) {
	var known []string
	for _, k := range RunningKeys {
		if slices.Contains(k.Of(remotes), name) {
			return k, nil
		}
		known = append(known, k.Name)
		before, after, _ := strings.Cut(k.Name, AnyRemote)
		if rest, ok := strings.CutPrefix(name, before); ok && before != k.Name && strings.HasSuffix(rest, after) {
			return k, refuse("%q is not an applied remote", strings.TrimSuffix(rest, after))
		}
	}
	return RunningKey{}, refuse("%q is no running setting: they are %s", name, strings.Join(known, ", "))
}

func PlainRunning(changes []RunningChange, machine string, remotes []string) ([]RunningChange, error) {
	changes = slices.Clone(changes)
	for i, change := range changes {
		k, err := RunningNamed(change.Key, remotes)
		if err != nil {
			return nil, err
		}
		if machine != "" && !k.OfMachine() {
			return nil, refuse("%s is a setting of the factory, and no machine has one of its own", change.Key)
		}
		changes[i].Machine = machine
		if change.To == "" {
			continue
		}
		plain, ok := k.Kind.Plain(change.To)
		if !ok {
			return nil, refuse("%s cannot be %q: it is %s", change.Key, change.To, k.Kind.Says)
		}
		changes[i].To = plain
	}
	return changes, nil
}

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
	Paced  bool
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

func (r Running) Judges(machine string) bool {
	return slices.ContainsFunc(RunningKeys, func(k RunningKey) bool {
		_, set := r.Of(k.Name, machine)
		return set && (strings.HasPrefix(k.Name, RunningLoad) || strings.HasPrefix(k.Name, RunningPressure))
	})
}

func (r Running) Usual(key, machine string) string {
	limit, _ := r.Of(RunningLimit, "")
	switch {
	case key == RunningItems:
		return cmp.Or(limit.Value, "1")
	case key == RunningDynamic || strings.HasPrefix(key, "remotes.") && strings.HasSuffix(key, ".on"):
		return "true"
	case (limit.Value != "" || r.Paced) && !r.Judges(machine):
		return runningAssumed[key]
	}
	return ""
}

func (r Running) Value(key, machine string) string {
	if v, set := r.Of(key, machine); set {
		return v.Value
	}
	return r.Usual(key, machine)
}

func (r Running) Most(machine string) int {
	most, _ := strconv.Atoi(r.Value(RunningItems, machine))
	if limit, _ := strconv.Atoi(r.Value(RunningLimit, "")); limit != 0 {
		return min(most, limit)
	}
	return most
}

func RemoteOn(name string) string    { return "remotes." + name + ".on" }
func RemoteLimit(name string) string { return "remotes." + name + ".limit" }

func (r Running) remote(name string, def Remote) Remote {
	on, _ := r.Of(RemoteOn(name), "")
	limit, set := r.Of(RemoteLimit(name), "")
	def.Off = on.Value == "false"
	if most, _ := strconv.Atoi(limit.Value); !def.Limited || set && most <= def.Most {
		def.Most, def.Limited = most, false
	}
	return def
}

func (a Applied) Within(changes []RunningChange) error {
	for name, r := range a.set(a.Current).Remotes {
		for _, c := range changes {
			if most, _ := strconv.Atoi(c.To); r.Limited && c.Key == RemoteLimit(name) && most > r.Most {
				return refuse("%s cannot be %d: the most is %d, the number in %s", c.Key, most, r.Most, RemotesFile)
			}
		}
	}
	return nil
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
	return b.judged(by, func() (string, error) { return b.f.applied.sets(by) }, one(func() (entry, error) {
		now := b.f.applied.Running
		if !now.Taken {
			return entry{}, refuse("the values of the files are not taken over yet, so no setting is changed")
		}
		if strings.TrimSpace(reason) == "" {
			return entry{}, refuse("a change of a running setting needs a reason")
		}
		if err := b.f.applied.Within(changes); err != nil {
			return entry{}, err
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
	}))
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
