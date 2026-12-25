package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	measuring  = 15 * time.Second
	longest    = 8
	remembered = time.Hour
	loadFile   = "load.json"

	cpuUse     = "cpu use"
	freeMemory = "free memory"
)

var procDir = "/proc"

type resource struct {
	name  string
	limit float64
}

func (p Pressure) limits() []resource {
	return []resource{{"cpu", p.CPU}, {"memory", p.Memory}, {"io", p.IO}}
}

func pressed(name string) (float64, error) {
	data, err := os.ReadFile(filepath.Join(procDir, "pressure", name))
	if err != nil {
		return 0, err
	}
	for _, field := range strings.Fields(string(data)) {
		if v, ok := strings.CutPrefix(field, "avg10="); ok {
			return strconv.ParseFloat(v, 64)
		}
	}
	return 0, fmt.Errorf("%s of this machine holds no avg10", name)
}

func (p Pressure) over() (why, by string) {
	for _, r := range p.limits() {
		if r.limit == 0 {
			continue
		}
		now, err := pressed(r.name)
		if err != nil {
			return fmt.Sprintf("the pressure of this machine cannot be read, and %s has a limit: %v", r.name, err), r.name
		}
		if now > r.limit {
			return fmt.Sprintf("this machine is under pressure: %s is at %.0f of the %.0f allowed", r.name, now, r.limit), r.name
		}
	}
	return "", ""
}

func (l Limits) all() map[string]float64 {
	all := map[string]float64{cpuUse: l.CPU, freeMemory: l.Memory}
	for _, r := range l.Pressure.limits() {
		all[pressureOf(r.name)] = r.limit
	}
	return all
}

func (l Limits) fault() string {
	some := false
	for name, limit := range l.all() {
		if !(limit >= 0 && limit <= 100) {
			return fmt.Sprintf("the limit of %s is %v, and it is a percentage", name, limit)
		}
		some = some || limit != 0
	}
	switch {
	case !some:
		return "it needs a limit: cpu, memory or pressure"
	case l.Down == 0 || l.Up == 0:
		return "it needs down and up, each above 0"
	}
	return ""
}

func (l Limits) past(m cloud.Measure) string {
	limit := l.all()[m.Name]
	switch {
	case limit == 0 || m.Fault != "" && l.Assumed:
		return ""
	case m.Fault != "":
		return fmt.Sprintf("%s has a limit and cannot be read (%s)", m.Name, m.Fault)
	case m.Name == freeMemory && m.Value < limit:
		return fmt.Sprintf("%s is %v%% and the least is %v%%", m.Name, m.Value, limit)
	case m.Name != freeMemory && m.Value > limit:
		return fmt.Sprintf("%s is %v%% and the most is %v%%", m.Name, m.Value, limit)
	}
	return ""
}

type governor struct {
	number  int
	wait    int
	rose    bool
	calm    time.Time
	past    map[string]time.Time
	by      string
	began   string
	counted bool
}

func (g *governor) change(by int) {
	g.number += by
	g.rose = by > 0
	g.calm = time.Time{}
	clear(g.past)
	g.began, g.counted = "", false
}

func (g *governor) next(now time.Time, limits *Limits, most int, measures []cloud.Measure) cloud.Load {
	l := cloud.Load{At: now, Measures: measures, Number: most, Most: most}
	if limits == nil {
		*g = governor{}
		l.Why = "machine.load is not set"
		return l
	}
	if g.number == 0 {
		*g = governor{number: most, wait: 1, past: map[string]time.Time{}}
	}
	if g.number > most {
		g.number, g.began, g.counted = most, "", false
	}
	worst, by, since := "", "", now
	for _, m := range measures {
		why := limits.past(m)
		if why == "" {
			delete(g.past, m.Name)
			continue
		}
		if _, ok := g.past[m.Name]; !ok {
			g.past[m.Name] = now
		}
		if worst == "" || g.past[m.Name].Before(since) {
			worst, by, since = why, m.Name, g.past[m.Name]
		}
	}
	if worst != "" {
		l.Why = g.pressed(worst, by, now.Sub(since), time.Duration(limits.Down))
	} else {
		l.Why = g.calmed(now, time.Duration(limits.Up), most)
	}
	if g.number == most {
		g.by = ""
	}
	if g.began != "" {
		l.Why += "; " + g.began
	}
	l.Number, l.By = g.number, g.by
	return l
}

func (g *governor) pressed(worst, by string, long, down time.Duration) string {
	g.calm = time.Time{}
	why := fmt.Sprintf("%s, for %s", worst, long.Round(time.Second))
	if long >= down {
		g.by = by
	}
	switch {
	case g.number == 1:
		return why + ", and one item can always run"
	case long < down:
		return fmt.Sprintf("%s of the %s before one item less is taken", why, down)
	}
	if g.rose {
		g.wait = min(2*g.wait, longest)
	}
	g.change(-1)
	return why + ", so one item less is taken"
}

func (g *governor) calmed(now time.Time, up time.Duration, most int) string {
	if g.calm.IsZero() {
		g.calm = now
	}
	long, wait := now.Sub(g.calm), up*time.Duration(g.wait)
	why := "all is within the limits"
	if long >= wait && g.rose {
		g.wait, g.rose = 1, false
	}
	switch {
	case g.number == most:
		return why
	case long < wait:
		return fmt.Sprintf("%s for %s of the %s before one item more is taken", why, long.Round(time.Second), wait)
	}
	g.change(1)
	return fmt.Sprintf("%s for %s, so one item more is taken", why, long.Round(time.Second))
}

type gauge struct {
	mu        sync.Mutex
	at        time.Time
	busy, all float64
	governor  governor
	last      *cloud.Load
	start     *beginning
}

type beginning struct {
	at   time.Time
	left cloud.Load
	mine bool
}

func measured(name string, value float64, err error) cloud.Measure {
	if err != nil {
		return cloud.Measure{Name: name, Fault: err.Error()}
	}
	return cloud.Measure{Name: name, Value: math.Round(value*10) / 10}
}

func pressureOf(name string) string { return name + " pressure" }

func (g *gauge) read() []cloud.Measure {
	use, err := g.use()
	free, unread := unused()
	found := []cloud.Measure{measured(cpuUse, use, err), measured(freeMemory, free, unread)}
	for _, r := range (Pressure{}).limits() {
		now, err := pressed(r.name)
		found = append(found, measured(pressureOf(r.name), now, err))
	}
	return found
}

func (g *gauge) use() (float64, error) {
	busy, all := g.busy, g.all
	var err error
	if g.busy, g.all, err = ticks(); err != nil {
		return 0, err
	}
	if all == 0 || g.all <= all {
		return 0, errors.New("it takes two readings")
	}
	return max(0, 100*(g.busy-busy)/(g.all-all)), nil
}

func ticks() (busy, all float64, err error) {
	const idle, iowait, steal = 3, 4, 7
	data, err := os.ReadFile(filepath.Join(procDir, "stat"))
	if err != nil {
		return 0, 0, err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < steal+2 || fields[0] != "cpu" {
		return 0, 0, errors.New("the times of the CPU of this machine cannot be understood")
	}
	for i, field := range fields[1 : steal+2] {
		n, err := strconv.ParseFloat(field, 64)
		if err != nil {
			return 0, 0, err
		}
		if all += n; i != idle && i != iowait {
			busy += n
		}
	}
	return busy, all, nil
}

func unused() (float64, error) {
	data, err := os.ReadFile(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return 0, err
	}
	found := map[string]float64{}
	for line := range strings.Lines(string(data)) {
		name, value, _ := strings.Cut(line, ":")
		if fields := strings.Fields(value); len(fields) != 0 {
			if n, err := strconv.ParseFloat(fields[0], 64); err == nil {
				found[name] = n
			}
		}
	}
	available, ok := found["MemAvailable"]
	if !ok || found["MemTotal"] == 0 {
		return 0, errors.New("the memory of this machine cannot be understood")
	}
	return 100 * available / found["MemTotal"], nil
}

func (f *Factory) recall(mine bool, now time.Time) {
	s := &beginning{at: now, mine: mine}
	if data, err := os.ReadFile(f.runtime(loadFile)); err != nil || json.Unmarshal(data, &s.left) != nil {
		s.left = cloud.Load{}
	}
	g := &f.gauge
	g.mu.Lock()
	defer g.mu.Unlock()
	g.at, g.busy, g.all, g.governor, g.last, g.start = time.Time{}, 0, 0, governor{}, nil, s
}

func (f *Factory) settle(c Config) error {
	g := &f.gauge
	g.mu.Lock()
	settled := g.start == nil
	g.mu.Unlock()
	if settled {
		return nil
	}
	had := len(f.has(c)[f.me()])
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.start
	if s == nil {
		return nil
	}
	g.start = nil
	if c.Machine.Load == nil {
		if !s.mine {
			os.Remove(f.runtime(loadFile))
		}
		return nil
	}
	most := c.Machine.Items
	now := resumed(s.left, s.at, had, most)
	g.governor = now
	return f.keepLoad(cloud.Load{At: s.at, Number: now.number, Most: most, Why: now.began, By: now.by})
}

func resumed(left cloud.Load, at time.Time, had, most int) governor {
	now := governor{wait: 1, past: map[string]time.Time{}}
	if left.Number > 0 && at.Sub(left.At) < remembered {
		now.number = min(left.Number, most)
		now.began = fmt.Sprintf("it began with the %s that it had when it stopped", several(now.number, "place"))
		if now.number < most {
			now.by = left.By
		}
		return now
	}
	now.count(had, most)
	now.counted = true
	return now
}

func (f *Factory) recount(ctx context.Context) error {
	c, err := f.Config(ctx)
	if err != nil {
		return nil
	}
	if err := f.settle(c); err != nil {
		return err
	}
	g := &f.gauge
	g.mu.Lock()
	counted := g.governor.counted
	g.mu.Unlock()
	if !counted {
		return nil
	}
	has := len(f.has(c)[f.me()])
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.governor.counted {
		return nil
	}
	g.governor.count(has, c.Machine.Items)
	g.governor.counted = false
	l := *g.last
	l.Number, l.Most, l.Why = g.governor.number, c.Machine.Items, g.governor.began
	return f.keepLoad(l)
}

func (g *governor) count(items, most int) {
	g.number = min(max(items, 1), most)
	g.began = "it began with one place, and had no item"
	if items > 0 {
		g.began = fmt.Sprintf("it began with the %s that it still had", several(items, "item"))
	}
}

func several(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func (f *Factory) keepLoad(l cloud.Load) error {
	f.gauge.last = &l
	text, err := json.Marshal(l)
	if err != nil {
		return err
	}
	part := f.runtime("load.part")
	if err := writeFile(part, string(text)); err != nil {
		return err
	}
	return os.Rename(part, f.runtime(loadFile))
}

func (f *Factory) measure(ctx context.Context, now time.Time) error {
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	if err := f.settle(c); err != nil {
		return err
	}
	if f.role.many() {
		f.able.may(c.Machine, f.self().TakesNone())
	}
	g := &f.gauge
	read := g.read
	if p := f.pool(); p != nil {
		shared := p.read(now)
		read = func() []cloud.Measure { return shared }
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.at.IsZero() && now.Sub(g.at) < measuring {
		return nil
	}
	first := g.at.IsZero()
	g.at = now
	measures := read()
	if first {
		return nil
	}
	l := g.governor.next(now, c.Machine.Load, c.Machine.Items, measures)
	if c.Machine.steady {
		l.Why = engine.RunningDynamic + " is false for this machine"
	}
	return f.keepLoad(l)
}

func (f *Factory) loaded() *cloud.Load {
	f.gauge.mu.Lock()
	last := f.gauge.last
	f.gauge.mu.Unlock()
	if last != nil || !f.Serving() {
		return last
	}
	var l cloud.Load
	data, err := os.ReadFile(f.runtime(loadFile))
	if err != nil || json.Unmarshal(data, &l) != nil {
		return nil
	}
	return &l
}

func (f *Factory) number(c Config) int {
	f.settle(c)
	if l := f.loaded(); c.Machine.Load != nil && l != nil {
		return min(l.Number, c.Machine.Items)
	}
	return c.Machine.Items
}
