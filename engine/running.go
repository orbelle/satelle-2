package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRunningTaken = "running.taken"
	OpRunningSet   = "running.set"
	OpRunningSeen  = "running.seen"

	RunningMax   = "max_stories"
	RunningType  = "machine_type"
	RunningLimit = "parallel.limit"
	RunningTags  = "machine_tags"
	RunningHeavy = "heavy_gates"

	Balanced  = "balanced"
	Server    = "server"
	Dedicated = "dedicated"
	NowServer = Dedicated + " is now called " + Server

	MachinesFile = "machines.toml"
	FromARunning = "a running setting"
	FromAMachine = "the machine"
	Dynamic      = -1
)

var (
	goneToStories = fmt.Sprintf("%s says how many stories a machine takes, and %d leaves it to the load", RunningMax, Dynamic)
	goneToType    = RunningType + " says by which limits the load of a machine is judged"

	runningGone = map[string]string{
		"machine.items":                goneToStories,
		"machine.dynamic":              goneToStories,
		"machine.load.cpu":             goneToType,
		"machine.load.memory":          goneToType,
		"machine.load.pressure.cpu":    goneToType,
		"machine.load.pressure.memory": goneToType,
		"machine.load.pressure.io":     goneToType,
		"machine.load.down":            goneToType,
		"machine.load.up":              goneToType,
		"machine.pressure.cpu":         goneToType,
		"machine.pressure.memory":      goneToType,
		"machine.pressure.io":          goneToType,
	}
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
	RunningStories = RunningKind{"-1 or a whole number of at least 1", func(value string) (string, bool) {
		n, err := strconv.Atoi(value)
		return strconv.Itoa(n), err == nil && (n == Dynamic || n >= 1)
	}}
	RunningOfMachine = RunningKind{"-1, 0 for nothing new, or a whole number of at least 1", func(value string) (string, bool) {
		n, err := strconv.Atoi(value)
		return strconv.Itoa(n), err == nil && n >= Dynamic
	}}
	RunningTagged = RunningKind{"one or more tags with commas between them, each one word without white space or a comma", func(value string) (string, bool) {
		tags, ok := MachineTags(value)
		return strings.Join(tags, ","), ok
	}}
	RunningTypes = RunningKind{Server + " or " + Balanced, func(value string) (string, bool) {
		return value, value == Server || value == Balanced || value == Dedicated
	}}
)

type RunningKey struct {
	Name string
	Kind RunningKind
}

var RunningKeys = []RunningKey{
	{RunningMax, RunningStories},
	{RunningType, RunningTypes},
	{RunningHeavy, RunningCount},
	{RunningLimit, RunningCount},
	{RunningTags, RunningTagged},
}

func (k RunningKey) OfMachine() bool { return k.InMachinesFile() || k.Name == RunningTags }

func (k RunningKey) InMachinesFile() bool {
	return k.Name == RunningMax || k.Name == RunningType || k.Name == RunningHeavy
}

func MachineTags(text string) (tags []string, ok bool) {
	for tag := range strings.SplitSeq(text, ",") {
		if !isTag(tag) {
			return nil, false
		}
		tags = include(tags, tag)
	}
	return tags, true
}

func RunningNamed(name string) (RunningKey, error) {
	if instead := runningGone[name]; instead != "" {
		return RunningKey{}, refuse("%s is no running setting any more: %s", name, instead)
	}
	var known []string
	for _, k := range RunningKeys {
		if k.Name == name {
			return k, nil
		}
		known = append(known, k.Name)
	}
	return RunningKey{}, refuse("%q is no running setting: they are %s", name, strings.Join(known, ", "))
}

func PlainRunning(changes []RunningChange, machine string) ([]RunningChange, error) {
	changes = slices.Clone(changes)
	for i, change := range changes {
		k, err := RunningNamed(change.Key)
		if err != nil {
			return nil, err
		}
		if machine != "" && !k.OfMachine() {
			return nil, refuse("%s is a setting of the factory, and no machine has one of its own", change.Key)
		}
		if machine == "" && k.Name == RunningTags {
			return nil, refuse("%s is a setting of one machine: name it with --machine", change.Key)
		}
		changes[i].Machine = machine
		if change.To == "" {
			continue
		}
		kind := k.Kind
		if machine != "" && k.Name == RunningMax {
			kind = RunningOfMachine
		}
		plain, ok := kind.Plain(change.To)
		if !ok {
			return nil, refuse("%s cannot be %q: it is %s", change.Key, change.To, kind.Says)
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
	Ends    string          `json:",omitempty"`
}

type EndedSetting struct {
	Key     string
	Machine string `json:",omitempty"`
	Value   string
}

type EndedSettings struct {
	Event    uint64
	At       time.Time
	Commit   string
	Settings []EndedSetting
}

func (s State) Ended() []EndedSettings { return slices.Clone(s.unseen) }

func (s State) endedAt(event uint64) int {
	return slices.IndexFunc(s.unseen, func(e EndedSettings) bool { return e.Event == event })
}

type Switched struct {
	By     string
	At     time.Time
	Reason string `json:",omitempty"`
}

type RunningValue struct {
	Key     string
	Machine string `json:",omitempty"`
	Value   string
	Switched
}

func (v RunningValue) Read() string {
	if v.Key == RunningType && v.Value == Dedicated {
		return Server
	}
	return v.Value
}

type runningPlace struct{ key, machine string }

type Running struct {
	Taken   bool
	Written map[string]int
	Types   map[string]string
	Heavy   map[string]int
	values  map[runningPlace]RunningValue
}

func ReadRunning(text []byte) (r Running, err error) {
	if len(text) != 0 {
		err = whole.ReadText(text, &r, nil)
	}
	return r, err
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

func (r Running) TakesNothing(machine string) bool {
	v, _ := r.Own(RunningMax, machine)
	return v.Value == "0"
}

func (r Running) All() []RunningValue {
	return slices.SortedFunc(maps.Values(r.values), func(a, b RunningValue) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Key, b.Key))
	})
}

func (r Running) endedBy(was, now *Set) (changes []RunningChange) {
	for _, v := range r.All() {
		if was.inMachinesFile(v.Key, v.Machine) != now.inMachinesFile(v.Key, v.Machine) {
			changes = append(changes, RunningChange{Key: v.Key, Machine: v.Machine, From: v.Value})
		}
	}
	return changes
}

func (s *Set) inMachinesFile(key, machine string) string {
	numbers := s.MaxStories
	switch key {
	case RunningType:
		return s.MachineTypes[machine]
	case RunningHeavy:
		numbers = s.HeavyGates
	case RunningMax:
	default:
		return ""
	}
	if n, written := numbers[machine]; written {
		return strconv.Itoa(n)
	}
	return ""
}

func (r Running) Machines() (names []string) {
	for _, v := range r.All() {
		if v.Machine != "" && !slices.Contains(names, v.Machine) {
			names = append(names, v.Machine)
		}
	}
	return names
}

func MachineType(text string) (string, bool) {
	switch text {
	case "", "off", Balanced:
		return Balanced, true
	case Server, Dedicated:
		return Server, true
	}
	return "", false
}

func (r Running) typeInFile(machine string) (value string, written bool) {
	if value, written = r.Types[machine]; !written {
		value, written = r.Types[""]
	}
	if !written {
		return "", false
	}
	value, _ = MachineType(value)
	return value, true
}

func (r Running) Type(machine, said string) (value, from string) {
	if v, set := r.Of(RunningType, machine); set {
		return v.Read(), FromARunning
	}
	if value, written := r.typeInFile(machine); written {
		return value, MachinesFile
	}
	if value, known := MachineType(said); known && said != "" {
		return value, FromAMachine
	}
	return Balanced, ""
}

func (r Running) Tags(machine string, said []string) []string {
	if v, set := r.Own(RunningTags, machine); set {
		tags, _ := MachineTags(v.Value)
		return tags
	}
	return said
}

func (r Running) InFile(machine string) (number int, of string) {
	if n, own := r.Written[machine]; own {
		return n, machine
	}
	if n, all := r.Written[""]; all {
		return n, ""
	}
	return Dynamic, ""
}

func (r Running) heavyInFile(machine string) (number int, of string) {
	if n, own := r.Heavy[machine]; own {
		return n, machine
	}
	return r.Heavy[""], ""
}

func (r Running) HeavyGates(machine string) (most int, from, of string) {
	if v, set := r.Of(RunningHeavy, machine); set {
		most, _ = strconv.Atoi(v.Value)
		return most, FromARunning, v.Machine
	}
	if most, of = r.heavyInFile(machine); most != 0 {
		from = MachinesFile
	}
	return most, from, of
}

func (r Running) UsualStories(machine string, said int) (most int, from string) {
	file, of := r.InFile(machine)
	if _, written := r.Written[of]; written {
		return file, MachinesFile
	}
	if said == Dynamic || said >= 1 {
		return said, FromAMachine
	}
	return Dynamic, ""
}

func (r Running) Stories(machine string, said int) (most, upTo int) {
	v, set := r.Of(RunningMax, machine)
	if !set {
		most, _ = r.UsualStories(machine, said)
		return most, 0
	}
	file, _ := r.InFile(machine)
	switch n, _ := strconv.Atoi(v.Value); {
	case file != Dynamic && n > file:
		return file, 0
	case n == Dynamic && file != Dynamic:
		return Dynamic, file
	default:
		return n, 0
	}
}

func (r Running) Counts(v RunningValue, machine string) bool {
	most, _ := r.Stories(machine, 0)
	return v.Key != RunningMax || v.Value == strconv.Itoa(most)
}

func (r Running) WithStories() []string {
	names := slices.Collect(maps.Keys(r.Written))
	for _, v := range r.values {
		if v.Key == RunningMax {
			names = append(names, v.Machine)
		}
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(name string) bool { return name == "" })
}

func StoriesSaid(most, upTo int) string {
	switch {
	case most != Dynamic:
		return strconv.Itoa(most)
	case upTo != 0:
		return fmt.Sprintf("dynamic up to %d", upTo)
	}
	return "dynamic"
}

func (r Running) Usual(key, machine string) string {
	switch {
	case key == RunningMax:
		file, _ := r.InFile(machine)
		return strconv.Itoa(file)
	case key == RunningType:
		value, _ := r.typeInFile(machine)
		return value
	case key == RunningHeavy:
		if file, _ := r.heavyInFile(machine); file != 0 {
			return strconv.Itoa(file)
		}
	}
	return ""
}

func (r Running) Value(key, machine string) string {
	if v, set := r.Of(key, machine); set {
		return v.Read()
	}
	return r.Usual(key, machine)
}

func (r Running) Most(machine string, said int) int {
	most, upTo := r.Stories(machine, said)
	if upTo != 0 {
		most = upTo
	}
	limit, _ := strconv.Atoi(r.Value(RunningLimit, ""))
	switch {
	case most == Dynamic:
		return limit
	case limit != 0:
		return min(most, limit)
	}
	return most
}

func (a Applied) Runs() Running {
	r := a.Running
	set := a.set(a.Current)
	r.Written, r.Types, r.Heavy = set.MaxStories, set.MachineTypes, set.HeavyGates
	return r
}

func (a Applied) Within(changes []RunningChange) error {
	for _, c := range changes {
		file, _ := a.Runs().InFile(c.Machine)
		if n, _ := strconv.Atoi(c.To); c.Key == RunningMax && file != Dynamic && n > file {
			where := c.Key
			if c.Machine != "" {
				where += " on " + c.Machine
			}
			return refuse("%s cannot be %d: the most is %d, the number in %s", where, n, file, MachinesFile)
		}
	}
	return nil
}

func (b *Book) TakeRunning(changes []RunningChange, reason string, by Actor) error {
	return b.recordAll(by, "", func() ([]entry, error) {
		if b.f.applied.Running.Taken {
			return nil, nil
		}
		return []entry{{op: OpRunningTaken, payload: runningEvent{Changes: changes, Reason: reason}}}, nil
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
		return entry{op: OpRunningSet, payload: runningEvent{Changes: full, Reason: reason}}, nil
	}))
}

func (f *folder) running(e ledger.Event) error {
	if e.Operation == OpRunningSeen {
		return with(e, func(v pastRuling) {
			if i := f.state.endedAt(v.Event); i >= 0 {
				f.state.unseen = slices.Delete(slices.Clone(f.state.unseen), i, i+1)
			}
		})
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	return with(e, func(v runningEvent) {
		f.applied.Running = f.applied.Running.With(v.Changes, e.Actor, at, v.Reason)
		f.applied.Running.Taken = true
		if v.Ends == "" {
			return
		}
		ended := EndedSettings{Event: e.Sequence, At: at, Commit: v.Ends}
		for _, c := range v.Changes {
			ended.Settings = append(ended.Settings, EndedSetting{c.Key, c.Machine, c.From})
		}
		f.state.unseen = append(f.state.unseen, ended)
	})
}
