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

const (
	itemsKey   = "machine.items"
	dynamicKey = "machine.dynamic"
	limitKey   = "parallel.limit"
	loadKeys   = "machine.load."
	pressKeys  = "machine.pressure."
	anyRemote  = "NAME"
)

type kind struct {
	says  string
	plain func(value string) (string, bool)
}

var (
	count = kind{"a whole number of at least 1", func(value string) (string, bool) {
		n, err := strconv.Atoi(value)
		return strconv.Itoa(n), err == nil && n >= 1
	}}
	percentage = kind{"a percentage from 0 to 100", func(value string) (string, bool) {
		n, err := strconv.ParseFloat(value, 64)
		return strconv.FormatFloat(n, 'f', -1, 64), err == nil && n >= 0 && n <= 100
	}}
	length = kind{"a length of time above 0, such as 30s or 5m", func(value string) (string, bool) {
		var d engine.Duration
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
	either = kind{"true or false", func(value string) (string, bool) { return value, value == "true" || value == "false" }}
)

type runningKey struct {
	name string
	kind kind
}

var runningKeys = []runningKey{
	{itemsKey, count},
	{dynamicKey, either},
	{loadKeys + "cpu", percentage},
	{loadKeys + "memory", percentage},
	{loadKeys + "pressure.cpu", percentage},
	{loadKeys + "pressure.memory", percentage},
	{loadKeys + "pressure.io", percentage},
	{loadKeys + "down", length},
	{loadKeys + "up", length},
	{pressKeys + "cpu", percentage},
	{pressKeys + "memory", percentage},
	{pressKeys + "io", percentage},
	{limitKey, count},
	{engine.RemoteOn(anyRemote), either},
	{engine.RemoteLimit(anyRemote), count},
}

var assumed = map[string]string{loadKeys + "cpu": "85", loadKeys + "memory": "10", loadKeys + "down": "1m", loadKeys + "up": "3m"}

func (k runningKey) ofMachine() bool { return strings.HasPrefix(k.name, "machine.") }

func (k runningKey) of(remotes []string) (names []string) {
	if !strings.Contains(k.name, anyRemote) {
		return []string{k.name}
	}
	for _, name := range remotes {
		names = append(names, strings.Replace(k.name, anyRemote, name, 1))
	}
	return names
}

func keyNamed(name string, remotes []string) (runningKey, error) {
	var known []string
	for _, k := range runningKeys {
		if slices.Contains(k.of(remotes), name) {
			return k, nil
		}
		known = append(known, k.name)
		before, after, _ := strings.Cut(k.name, anyRemote)
		if rest, ok := strings.CutPrefix(name, before); ok && before != k.name && strings.HasSuffix(rest, after) {
			return k, engine.Refusal(fmt.Sprintf("%q is not an applied remote", strings.TrimSuffix(rest, after)))
		}
	}
	return runningKey{}, engine.Refusal(fmt.Sprintf("%q is no running setting: they are %s", name, strings.Join(known, ", ")))
}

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
	for _, file := range []string{configFile, machinesFile, remotesFile} {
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
	add := func(file, name string, k runningKey, key, machine string, value any) {
		if value == nil {
			return
		}
		text := fmt.Sprint(value)
		if plain, ok := k.kind.plain(text); ok {
			text = plain
		} else if text == "0" && k.kind.says == count.says {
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
	for _, k := range runningKeys {
		switch k.name {
		case dynamicKey:
			tables(machinesFile, "machines", func(name string, of any) {
				add(machinesFile, "machines."+name+".dynamic", k, k.name, name, pick(of, "dynamic"))
			})
		case engine.RemoteOn(anyRemote):
			tables(remotesFile, "remotes", func(name string, of any) {
				add(remotesFile, engine.RemoteOn(name), k, engine.RemoteOn(name), "", pick(of, "on"))
			})
		case engine.RemoteLimit(anyRemote):
			tables(configFile, "remotes", func(name string, of any) {
				add(configFile, "remotes."+name+".most", k, engine.RemoteLimit(name), "", pick(of, "most"))
			})
			tables(remotesFile, "remotes", func(name string, of any) {
				add(remotesFile, engine.RemoteLimit(name), k, engine.RemoteLimit(name), "", pick(of, "limit"))
			})
		default:
			add(configFile, k.name, k, k.name, "", pick(files[configFile], strings.Split(k.name, ".")...))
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

func (f *Factory) inForce(all []inFile) engine.Running {
	r := f.folded
	if f.Book != nil {
		f.Book.View(func(applied engine.Applied, _ engine.State) { r = applied.Running })
	}
	if !r.Taken {
		return runningOf(all)
	}
	return r
}

func judges(r engine.Running, machine string) bool {
	return slices.ContainsFunc(runningKeys, func(k runningKey) bool {
		_, set := r.Of(k.name, machine)
		return set && (strings.HasPrefix(k.name, loadKeys) || strings.HasPrefix(k.name, pressKeys))
	})
}

func usually(r engine.Running, key, machine string) string {
	limit, _ := r.Of(limitKey, "")
	switch {
	case key == itemsKey:
		return cmp.Or(limit.Value, "1")
	case key == dynamicKey || strings.HasPrefix(key, "remotes.") && strings.HasSuffix(key, ".on"):
		return "true"
	case limit.Value != "" && !judges(r, machine):
		return assumed[key]
	}
	return ""
}

func (c Config) with(r engine.Running, machine string) (Config, error) {
	some := false
	value := func(key string) string {
		v, set := r.Of(key, machine)
		if !set {
			v.Value = usually(r, key, machine)
		}
		some = some || v.Value != ""
		return v.Value
	}
	percent := func(key string) float64 { n, _ := strconv.ParseFloat(value(key), 64); return n }
	long := func(key string) (d engine.Duration) { d.UnmarshalText([]byte(value(key))); return d }
	pressure := func(keys string) Pressure {
		return Pressure{CPU: percent(keys + "cpu"), Memory: percent(keys + "memory"), IO: percent(keys + "io")}
	}
	c.Machine.Items, _ = strconv.Atoi(value(itemsKey))
	whole := engine.Parallel{}
	if c.Parallel != nil {
		whole = *c.Parallel
	}
	c.Parallel = nil
	if whole.Limit, _ = strconv.Atoi(value(limitKey)); whole.Limit != 0 {
		if fault := assume(&whole); fault != "" {
			return c, engine.Refusal(fault)
		}
		c.Parallel = &whole
		c.Machine.Items = min(c.Machine.Items, whole.Limit)
	}
	c.Machine.Load, c.Machine.Pressure, some = nil, pressure(pressKeys), false
	l := Limits{CPU: percent(loadKeys + "cpu"), Memory: percent(loadKeys + "memory"), Pressure: pressure(loadKeys + "pressure."),
		Down: long(loadKeys + "down"), Up: long(loadKeys + "up"), Assumed: !judges(r, machine)}
	if some {
		if c.Machine.Pressure != (Pressure{}) {
			return c, engine.Refusal("machine.load and machine.pressure do not go together: write the limits as machine.load.pressure")
		}
		if fault := l.fault(); fault != "" {
			return c, engine.Refusal("machine.load: " + fault)
		}
		c.Machine.Load = &l
	}
	if c.Machine.steady = value(dynamicKey) == "false"; c.Machine.steady {
		c.Machine.Load, c.Machine.Pressure = nil, Pressure{}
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
	f.Book.View(func(applied engine.Applied, _ engine.State) { may = applied.May(by, engine.RightAnswer) })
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
		if machine, err = f.machineNamed(c, f.inForce(c.written), machine); err != nil {
			return err
		}
	}
	remotes := slices.Sorted(maps.Keys(c.Remotes))
	changes = slices.Clone(changes)
	for i, change := range changes {
		k, err := keyNamed(change.Key, remotes)
		if err != nil {
			return err
		}
		if machine != "" && !k.ofMachine() {
			return engine.Refusal(change.Key + " is a setting of the factory, and no machine has one of its own")
		}
		changes[i].Machine = machine
		if change.To == "" {
			continue
		}
		plain, ok := k.kind.plain(change.To)
		if !ok {
			return engine.Refusal(fmt.Sprintf("%s cannot be %q: it is %s", change.Key, change.To, k.kind.says))
		}
		changes[i].To = plain
	}
	return f.Book.SetRunning(changes, veil(reason), func(r engine.Running) error {
		if _, err := c.with(r, ""); err != nil {
			return err
		}
		for _, name := range r.Machines() {
			if _, err := c.with(r, name); err != nil {
				return engine.Refusal(fmt.Sprintf("on %s: %v", name, err))
			}
		}
		return nil
	}, by)
}

type Setting struct {
	Key     string
	Machine string     `json:",omitempty"`
	Value   string     `json:",omitempty"`
	Usual   bool       `json:",omitempty"`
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

func (f *Factory) Settings(ctx context.Context, machine string) (all []Setting, err error) {
	c, err := f.files(ctx)
	if err != nil {
		return nil, err
	}
	r := f.inForce(c.written)
	if machine != "" {
		if machine, err = f.machineNamed(c, r, machine); err != nil {
			return nil, err
		}
	}
	for _, k := range runningKeys {
		for _, key := range k.of(slices.Sorted(maps.Keys(c.Remotes))) {
			if v, set := r.Of(key, machine); set {
				all = append(all, settingOf(v))
			} else {
				all = append(all, Setting{Key: key, Value: usually(r, key, machine), Usual: true})
			}
			if machine != "" {
				continue
			}
			for _, name := range r.Machines() {
				if v, set := r.Own(key, name); set {
					all = append(all, settingOf(v))
				}
			}
		}
	}
	return all, nil
}

func unusual(r engine.Running, remotes []string) (all []Setting) {
	for _, v := range r.All() {
		without := usually(r, v.Key, v.Machine)
		if of, set := r.Own(v.Key, ""); set && v.Machine != "" {
			without = of.Value
		}
		if _, err := keyNamed(v.Key, remotes); err == nil && v.Value != without {
			all = append(all, settingOf(v))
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
