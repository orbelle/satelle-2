package host

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func pick(from any, path ...string) any {
	for _, part := range path {
		table, _ := from.(map[string]any)
		from = nil
		for name, value := range table {
			if strings.EqualFold(name, part) {
				from = value
			}
		}
	}
	return from
}

func writtenIn(dir string) (all []engine.RunningChange, err error) {
	var table map[string]any
	data, err := os.ReadFile(filepath.Join(dir, configFile))
	if err == nil {
		err = toml.Unmarshal(data, &table)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configFile, err)
	}
	for _, k := range engine.RunningKeys {
		if k.OfMachine() {
			continue
		}
		value := pick(table, strings.Split(k.Name, ".")...)
		if value == nil {
			continue
		}
		text := fmt.Sprint(value)
		if plain, ok := k.Kind.Plain(text); ok {
			text = plain
		} else if text == "0" && k.Kind.Says == engine.RunningCount.Says {
			text = ""
		}
		all = append(all, engine.RunningChange{Key: k.Name, To: text})
	}
	return all, nil
}

func runningOf(all []engine.RunningChange) engine.Running {
	return engine.Running{}.With(all, "", time.Time{}, "written in "+configFile)
}

func (c Config) fills(r engine.Running) engine.Running {
	r.Written, r.Types, r.Heavy = c.stories, c.types, c.heavy
	return r
}

func (f *Factory) inForce(c Config) engine.Running {
	r := f.folded
	if f.Book != nil {
		f.Book.View(func(applied engine.Applied, _ engine.State) { r = applied.Running })
	}
	if !r.Taken {
		r = runningOf(c.written)
	}
	return c.fills(r)
}

type said struct {
	kind    string
	stories int
	tags    []string
}

func (f *Factory) saidBy(h cloud.Host) said {
	if h.This {
		return said{f.begun.Type, f.begun.MaxStories, f.begun.Tags}
	}
	return said{h.Type(), h.MaxStories(), h.Tags()}
}

func (f *Factory) tagsAt(who string) (tags []string) {
	h := cloud.Host{This: true}
	if id, away := f.away(who); away {
		hosts := f.role.known()
		i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == id })
		if i < 0 {
			return nil
		}
		h = hosts[i]
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) { tags = f.tagsOn(applied.Running, h) })
	return tags
}

func (f *Factory) saidOf(hosts []cloud.Host) map[string]said {
	all := map[string]said{f.fullName(): f.saidBy(cloud.Host{This: true})}
	for _, h := range hosts {
		if h.Machine != "" && !h.This {
			all[h.Machine] = f.saidBy(h)
		}
	}
	return all
}

func (c Config) with(r engine.Running, machine string, says said) (Config, error) {
	r = c.fills(r)
	places := r
	if r.TakesNothing(machine) {
		places = r.With([]engine.RunningChange{{Key: engine.RunningMax, Machine: machine}}, "", time.Time{}, "")
	}
	most, _ := places.Stories(machine, says.stories)
	c.Machine.Most, c.Machine.Dynamic = places.Most(machine, says.stories), most == engine.Dynamic
	c.Machine.Type, _ = r.Type(machine, says.kind)
	c.Machine.Limits = limitsOf(c.Machine.Type)
	c.Machine.Memory = cmp.Or(c.memory[machine], c.memory[""])
	paced, whole := c.Parallel != nil, engine.Parallel{}
	if paced {
		whole = *c.Parallel
	}
	c.Parallel = nil
	if whole.Limit, _ = strconv.Atoi(r.Value(engine.RunningLimit, machine)); whole.Limit != 0 || paced {
		if fault := assume(&whole); fault != "" {
			return c, engine.Refusal(fault)
		}
		c.Parallel = &whole
	}
	return c, nil
}

func (f *Factory) files(ctx context.Context) (Config, error) {
	source, err := f.source()
	if err != nil {
		return Config{}, err
	}
	return f.filesOf(ctx, source)
}

func (f *Factory) filesOf(ctx context.Context, source string) (Config, error) {
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return Config{}, err
	}
	return filesIn(dir)
}

func (f *Factory) takeSettings(ctx context.Context) error {
	taken := false
	f.Book.View(func(applied engine.Applied, _ engine.State) { taken = applied.Running.Taken })
	if taken || f.lacks(ctx) != nil {
		return nil
	}
	c, err := f.files(ctx)
	if err != nil {
		return err
	}
	var changes []engine.RunningChange
	for _, w := range c.written {
		if w.To != "" {
			changes = append(changes, w)
		}
	}
	reason := "no file has such a value"
	if len(changes) != 0 {
		reason = "taken over from " + configFile
	}
	return f.Book.TakeRunning(changes, reason, satelle)
}

func (f *Factory) machineNamed(c Config, r engine.Running, name string) (string, error) {
	full := map[string]string{hostname(): hostname()}
	j, err := f.joined()
	if err != nil {
		return "", err
	}
	if j != nil {
		clear(full)
		for id, short := range cloud.Shorts(j.Hosts) {
			i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.ID == id })
			if machine := j.Hosts[i].Machine; machine != "" {
				full[short] = machine
			}
		}
	}
	for machine, short := range c.Machines {
		full[short] = machine
	}
	known := slices.Concat(slices.Collect(maps.Values(full)), r.Machines())
	if slices.Contains(known, name) {
		return name, nil
	}
	if machine, ok := full[name]; ok {
		return machine, nil
	}
	slices.Sort(known)
	return "", engine.Refusal(fmt.Sprintf("%q is no machine of this factory: they are %s", name, strings.Join(slices.Compact(known), ", ")))
}

func (f *Factory) Set(ctx context.Context, changes []engine.RunningChange, machine, reason string, by engine.Actor) error {
	var may error
	f.Book.View(func(applied engine.Applied, _ engine.State) { may = applied.MaySet(by) })
	if may != nil {
		return may
	}
	if err := f.takeSettings(ctx); err != nil {
		return err
	}
	c, err := f.files(ctx)
	if err != nil {
		return err
	}
	if machine != "" {
		if machine, err = f.machineNamed(c, f.inForce(c), machine); err != nil {
			return err
		}
	}
	if changes, err = engine.PlainRunning(changes, machine); err != nil {
		return err
	}
	return f.Book.SetRunning(changes, veil(reason), func(r engine.Running) error {
		_, err := c.with(r, "", said{})
		return err
	}, by)
}

type Setting struct {
	Key     string
	Machine string     `json:",omitempty"`
	Value   string     `json:",omitempty"`
	Usual   bool       `json:",omitempty"`
	From    string     `json:",omitempty"`
	By      string     `json:",omitempty"`
	At      *time.Time `json:",omitempty"`
	Reason  string     `json:",omitempty"`
	Note    string     `json:",omitempty"`
}

func settingOf(v engine.RunningValue) Setting {
	s := Setting{Key: v.Key, Machine: v.Machine, Value: v.Read(), By: v.By, Reason: v.Reason}
	if v.Key == engine.RunningType && v.Value == engine.Dedicated {
		s.Note = engine.NowServer
	}
	if !v.At.IsZero() {
		s.At = &v.At
	}
	return s
}

const saidAtJoin = "said by the machine when it joined"

func storiesOf(r engine.Running, machine string, stories int) Setting {
	v, set := r.Of(engine.RunningMax, machine)
	if set && r.Counts(v, machine) {
		return settingOf(v)
	}
	most, from := r.UsualStories(machine, stories)
	s := Setting{Key: engine.RunningMax, Value: strconv.Itoa(most), From: from}
	switch from {
	case "":
		s.Usual = true
		return s
	case engine.FromAMachine:
		s.Machine, s.Reason = machine, saidAtJoin
		return s
	}
	_, of := r.InFile(machine)
	s.Machine, s.Reason = cmp.Or(v.Machine, of), "written in "+machinesFile
	if set {
		s.Reason += ", and the running setting " + v.Value + " is above it"
	}
	return s
}

func typeOf(r engine.Running, machine, said string) Setting {
	value, from := r.Type(machine, said)
	s := Setting{Key: engine.RunningType, Value: value}
	switch from {
	case engine.FromARunning:
		v, _ := r.Of(engine.RunningType, machine)
		return settingOf(v)
	case machinesFile:
		s.From, s.Reason = machinesFile, "written in "+machinesFile
		if _, own := r.Types[machine]; own {
			s.Machine = machine
		}
	case engine.FromAMachine:
		s.Machine, s.From, s.Reason = machine, from, saidAtJoin
	default:
		s.Usual = true
	}
	return s
}

func tagSetting(r engine.Running, machine string, said []string) Setting {
	if v, set := r.Own(engine.RunningTags, machine); set {
		return settingOf(v)
	}
	if len(said) == 0 {
		return Setting{Key: engine.RunningTags, Machine: machine, Usual: true}
	}
	return Setting{Key: engine.RunningTags, Machine: machine, Value: strings.Join(said, ","), From: engine.FromAMachine, Reason: saidAtJoin}
}

func ownTags(r engine.Running, says map[string]said) (all []Setting) {
	names := slices.Concat(r.Machines(), slices.Collect(maps.Keys(says)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if s := tagSetting(r, name, says[name].tags); s.Value != "" {
			all = append(all, s)
		}
	}
	return all
}

func ownStories(r engine.Running, says map[string]said) (all []Setting) {
	with := r.WithStories()
	names := slices.Concat(with, slices.Collect(maps.Keys(says)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if s := storiesOf(r, name, says[name].stories); slices.Contains(with, name) || name != "" && s.From == engine.FromAMachine {
			s.Machine = name
			all = append(all, s)
		}
	}
	return all
}

func heavySetting(r engine.Running, machine string) Setting {
	most, from, of := r.HeavyGates(machine)
	switch from {
	case engine.FromARunning:
		v, _ := r.Of(engine.RunningHeavy, machine)
		return settingOf(v)
	case machinesFile:
		return Setting{Key: engine.RunningHeavy, Machine: of, Value: strconv.Itoa(most), From: from, Reason: "written in " + from}
	}
	return Setting{Key: engine.RunningHeavy, Usual: true}
}

func ownHeavy(r engine.Running) (all []Setting) {
	names := slices.Concat(r.Machines(), slices.Collect(maps.Keys(r.Heavy)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if s := heavySetting(r, name); name != "" && s.Machine == name {
			all = append(all, s)
		}
	}
	return all
}

func ownTypes(r engine.Running, says map[string]said) (all []Setting) {
	names := slices.Concat(r.Machines(), slices.Collect(maps.Keys(r.Types)), slices.Collect(maps.Keys(says)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if s := typeOf(r, name, says[name].kind); name != "" && s.Machine == name {
			all = append(all, s)
		}
	}
	return all
}

func (f *Factory) Settings(ctx context.Context, machine string) (all []Setting, err error) {
	c, err := f.files(ctx)
	if err != nil {
		return nil, err
	}
	r := f.inForce(c)
	if machine != "" {
		if machine, err = f.machineNamed(c, r, machine); err != nil {
			return nil, err
		}
	}
	j, err := f.joined()
	if err != nil {
		return nil, err
	}
	var hosts []cloud.Host
	if j != nil {
		hosts = j.Hosts
	}
	says := f.saidOf(hosts)
	for _, k := range engine.RunningKeys {
		key := k.Name
		if key == engine.RunningTags {
			if machine != "" {
				all = append(all, tagSetting(r, machine, says[machine].tags))
			} else {
				all = append(all, ownTags(r, says)...)
			}
			continue
		}
		if key == engine.RunningMax {
			all = append(all, storiesOf(r, machine, says[machine].stories))
		} else if key == engine.RunningType {
			all = append(all, typeOf(r, machine, says[machine].kind))
		} else if key == engine.RunningHeavy {
			all = append(all, heavySetting(r, machine))
		} else if v, set := r.Of(key, machine); set {
			all = append(all, settingOf(v))
		} else {
			all = append(all, Setting{Key: key, Value: r.Usual(key, machine), Usual: true})
		}
		if machine != "" {
			continue
		}
		if key == engine.RunningMax {
			all = append(all, ownStories(r, says)...)
		} else if key == engine.RunningType {
			all = append(all, ownTypes(r, says)...)
		} else if key == engine.RunningHeavy {
			all = append(all, ownHeavy(r)...)
		}
	}
	return all, nil
}

func unusual(r engine.Running, says map[string]said) (all []Setting) {
	for _, v := range r.All() {
		without := r.Usual(v.Key, v.Machine)
		if v.Key == engine.RunningMax && v.Machine != "" {
			most, _ := r.UsualStories(v.Machine, says[v.Machine].stories)
			without = strconv.Itoa(most)
		}
		if of, set := r.Own(v.Key, ""); set && v.Machine != "" {
			without = of.Read()
		}
		s := settingOf(v)
		if _, err := engine.RunningNamed(v.Key); err == nil && (s.Value != without || s.Note != "") && r.Counts(v, v.Machine) {
			all = append(all, s)
		}
	}
	return all
}

func noEffect(all []engine.RunningChange) (notes []string) {
	for _, w := range all {
		notes = append(notes, fmt.Sprintf("%s: %s has no effect: take it out, and change %s with satelle setting", configFile, w.Key, w.Key))
	}
	return notes
}
