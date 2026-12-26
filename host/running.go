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

type inFile struct {
	file string
	name string
	engine.RunningChange
}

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

func writtenIn(dir string) (all []inFile, err error) {
	files := map[string]map[string]any{}
	for _, file := range []string{configFile, remotesFile} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if os.IsNotExist(err) {
			continue
		}
		var table map[string]any
		if err == nil {
			err = toml.Unmarshal(data, &table)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		files[file] = table
	}
	add := func(file, name string, k engine.RunningKey, key, machine string, value any) {
		if value == nil {
			return
		}
		text := fmt.Sprint(value)
		if plain, ok := k.Kind.Plain(text); ok {
			text = plain
		} else if text == "0" && k.Kind.Says == engine.RunningCount.Says {
			text = ""
		}
		all = append(all, inFile{file, name, engine.RunningChange{Key: key, Machine: machine, To: text}})
	}
	tables := func(file, table string, each func(name string, of any)) {
		of, _ := pick(files[file], table).(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(of)) {
			each(name, of[name])
		}
	}
	for _, k := range engine.RunningKeys {
		switch k.Name {
		case engine.RunningMax, engine.RunningType:
		case engine.RemoteOn(engine.AnyRemote):
			tables(remotesFile, "remotes", func(name string, of any) {
				add(remotesFile, engine.RemoteOn(name), k, engine.RemoteOn(name), "", pick(of, "on"))
			})
		case engine.RemoteLimit(engine.AnyRemote):
			tables(configFile, "remotes", func(name string, of any) {
				add(configFile, "remotes."+name+".most", k, engine.RemoteLimit(name), "", pick(of, "most"))
			})
		default:
			add(configFile, k.Name, k, k.Name, "", pick(files[configFile], strings.Split(k.Name, ".")...))
		}
	}
	return all, nil
}

func runningOf(all []inFile) (r engine.Running) {
	for _, w := range all {
		r = r.With([]engine.RunningChange{w.RunningChange}, "", time.Time{}, "written in "+w.file)
	}
	return r
}

func (c Config) fills(r engine.Running) engine.Running {
	r.Written, r.Types = c.stories, c.types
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

func (c Config) with(r engine.Running, machine, said string) (Config, error) {
	r = c.fills(r)
	most, _ := r.Stories(machine)
	c.Machine.Most, c.Machine.Dynamic = r.Most(machine), most == engine.Dynamic
	c.Machine.Type, _ = r.Type(machine, said)
	c.Machine.Limits = limitsOf(c.Machine.Type)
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
	var files []string
	for _, w := range c.written {
		if w.To == "" {
			continue
		}
		if changes = append(changes, w.RunningChange); !slices.Contains(files, w.file) {
			files = append(files, w.file)
		}
	}
	reason := "no file has such a value"
	if len(files) != 0 {
		reason = "taken over from " + strings.Join(files, ", ")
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
	if changes, err = engine.PlainRunning(changes, machine, slices.Sorted(maps.Keys(c.Remotes))); err != nil {
		return err
	}
	return f.Book.SetRunning(changes, veil(reason), func(r engine.Running) error {
		_, err := c.with(r, "", "")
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
}

func settingOf(v engine.RunningValue) Setting {
	s := Setting{Key: v.Key, Machine: v.Machine, Value: v.Value, By: v.By, Reason: v.Reason}
	if !v.At.IsZero() {
		s.At = &v.At
	}
	return s
}

func limitOf(name string, def engine.Remote, r engine.Running) Setting {
	key := engine.RemoteLimit(name)
	v, set := r.Of(key, "")
	switch {
	case def.Limited:
		s := Setting{Key: key, Value: strconv.Itoa(def.Most), From: remotesFile, Reason: "written in " + remotesFile}
		if set {
			s.Reason += ", and the running setting " + v.Value + " is above it"
		}
		return s
	case !set:
		return Setting{Key: key, Usual: true}
	}
	s := settingOf(v)
	if r.Taken {
		s.From = engine.FromARunning
	}
	return s
}

func storiesOf(r engine.Running, machine string) Setting {
	v, set := r.Of(engine.RunningMax, machine)
	file, of := r.InFile(machine)
	_, written := r.Written[of]
	switch {
	case set && r.Counts(v, machine):
		return settingOf(v)
	case !written:
		return Setting{Key: engine.RunningMax, Value: r.Usual(engine.RunningMax, machine), Usual: true}
	}
	s := Setting{Key: engine.RunningMax, Machine: cmp.Or(v.Machine, of), Value: strconv.Itoa(file), From: machinesFile, Reason: "written in " + machinesFile}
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
		s.Machine, s.From, s.Reason = machine, from, "said by the machine when it joined"
	default:
		s.Usual = true
	}
	return s
}

func (f *Factory) saidTypes() (said map[string]string, err error) {
	said = map[string]string{f.fullName(): f.begun.Type}
	j, err := f.joined()
	if err != nil || j == nil {
		return said, err
	}
	for _, h := range j.Hosts {
		if h.Machine != "" && !h.This {
			said[h.Machine] = h.Type()
		}
	}
	return said, nil
}

func ownTypes(r engine.Running, said map[string]string) (all []Setting) {
	names := slices.Concat(r.Machines(), slices.Collect(maps.Keys(r.Types)), slices.Collect(maps.Keys(said)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if s := typeOf(r, name, said[name]); name != "" && s.Machine == name {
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
	said, err := f.saidTypes()
	if err != nil {
		return nil, err
	}
	var remotes map[string]engine.Remote
	f.Book.View(func(applied engine.Applied, _ engine.State) { remotes = applied.Remotes() })
	names := slices.Sorted(maps.Keys(c.Remotes))
	for _, k := range engine.RunningKeys {
		for i, key := range k.Of(names) {
			if k.Name == engine.RemoteLimit(engine.AnyRemote) {
				all = append(all, limitOf(names[i], remotes[names[i]], r))
			} else if key == engine.RunningMax {
				all = append(all, storiesOf(r, machine))
			} else if key == engine.RunningType {
				all = append(all, typeOf(r, machine, said[machine]))
			} else if v, set := r.Of(key, machine); set {
				all = append(all, settingOf(v))
			} else {
				all = append(all, Setting{Key: key, Value: r.Usual(key, machine), Usual: true})
			}
			if machine != "" {
				continue
			}
			if key == engine.RunningMax {
				for _, name := range r.WithStories() {
					s := storiesOf(r, name)
					s.Machine = name
					all = append(all, s)
				}
			} else if key == engine.RunningType {
				all = append(all, ownTypes(r, said)...)
			}
		}
	}
	return all, nil
}

func unusual(r engine.Running, remotes map[string]engine.Remote) (all []Setting) {
	names := slices.Sorted(maps.Keys(remotes))
	limits := map[string]Setting{}
	for _, name := range names {
		limits[engine.RemoteLimit(name)] = limitOf(name, remotes[name], r)
	}
	for _, v := range r.All() {
		without := r.Usual(v.Key, v.Machine)
		if of, set := r.Own(v.Key, ""); set && v.Machine != "" {
			without = of.Value
		}
		if _, err := engine.RunningNamed(v.Key, names); err != nil || v.Value == without || !r.Counts(v, v.Machine) {
			continue
		}
		if s, limit := limits[v.Key]; !limit {
			all = append(all, settingOf(v))
		} else if s.From != remotesFile {
			all = append(all, s)
		}
	}
	return all
}

func noEffect(all []inFile) (notes []string) {
	for _, w := range all {
		notes = append(notes, fmt.Sprintf("%s: %s has no effect: take it out, and change %s with satelle setting", w.file, w.name, w.Key))
	}
	return notes
}
