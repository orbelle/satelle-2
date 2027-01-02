package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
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
	easing     = time.Minute
	loadFile   = "load.json"

	cpuUse     = "cpu use"
	freeMemory = "free memory"
)

var procDir = "/proc"

func limitsOf(machineType string) Limits {
	l := Limits{CPU: 85, Memory: 30, Pressure: Pressure{CPU: 30, Memory: 10, IO: 10}, Swap: 50, Disk: 80, Load: 2, Down: engine.Duration(time.Minute), Up: engine.Duration(time.Minute)}
	if machineType == engine.Server {
		l.CPU, l.Memory, l.Pressure.CPU, l.Pressure.Memory, l.Swap, l.Load = 0, 10, 60, 20, 80, 4
	}
	return l
}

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

func (l Limits) all() map[string]float64 {
	all := map[string]float64{cpuUse: l.CPU, freeMemory: l.Memory, cloud.MeasureSwap: l.Swap, cloud.MeasureDisk: l.Disk, cloud.MeasureLoad: l.Load}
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
	case limit == 0 || m.Fault != "":
		return ""
	case m.Name == freeMemory && m.Value < limit:
		return fmt.Sprintf("%s is %s and the least is %v%%", m.Called(), m.Amount(), limit)
	case m.Name == cloud.MeasureLoad && m.Value > limit:
		return fmt.Sprintf("%s is %s and the most is %v", m.Called(), m.Amount(), limit)
	case m.Name != freeMemory && m.Value > limit:
		return fmt.Sprintf("%s is %s and the most is %v%%", m.Called(), m.Amount(), limit)
	}
	return ""
}

func (l Limits) idle(measures []cloud.Measure) bool {
	all, some := l.all(), false
	for _, m := range measures {
		limit := all[m.Name]
		switch {
		case l.past(m) != "":
			return false
		case limit == 0 || m.Fault != "" || m.Name == freeMemory || restrains(m):
		case m.Value > limit/2:
			return false
		default:
			some = true
		}
	}
	return some
}

func isMemory(m cloud.Measure) bool {
	return m.Name == freeMemory || m.Name == pressureOf("memory")
}

func isRoom(m cloud.Measure) bool {
	return m.Name == cloud.MeasureSwap || m.Name == cloud.MeasureDisk
}

func restrains(m cloud.Measure) bool { return isRoom(m) || m.Name == cloud.MeasureLoad }

type bounds struct {
	most    int
	dynamic bool
	holds   int
	crowded bool
	shared  int
	idle    bool
	settled bool
	begun   int
	fewer   int
	short   *cloud.Shortage
	back    []cloud.Shortage
}

func (b bounds) within(number int) int {
	return min(number, b.highest(number), cmp.Or(b.fewer, number))
}

func (b bounds) highest(number int) int { return cmp.Or(b.most, number) }

func (b bounds) taken(holds, number int) bool {
	return (holds >= number || b.crowded) && (b.shared == 0 || number < b.shared)
}

type governor struct {
	number  int
	dynamic bool
	full    time.Time
	wait    int
	rose    bool
	calm    time.Time
	past    map[string]time.Time
	by      string
	began   string
	counted bool
	fewer   *cloud.Fewer
}

func (g *governor) heeding(b bounds, now time.Time) bounds {
	if less := g.fewer.At(now); less != nil && b.dynamic {
		b.fewer = less.Most
	}
	return b
}

func (g *governor) bounds(c Config, holds int, now time.Time) bounds {
	return g.heeding(bounds{most: c.Machine.Most, dynamic: c.Machine.Dynamic, holds: holds}, now)
}

func (g *governor) lowered(to int) {
	if g.fewer != nil {
		less := *g.fewer
		less.Was = max(less.Was, g.number)
		g.fewer = &less
	}
	g.number, g.began, g.counted = to, "", false
	g.calm, g.full = time.Time{}, time.Time{}
}

func (g *governor) change(by int) {
	g.number += by
	g.rose = by > 0
	g.calm, g.full = time.Time{}, time.Time{}
	clear(g.past)
	g.began, g.counted = "", false
}

func (g *governor) turn(b bounds, had int) {
	if g.past == nil {
		*g = governor{number: g.number, wait: 1, past: map[string]time.Time{}, fewer: g.fewer}
	}
	g.number = b.within(min(cmp.Or(g.number, had, max(1, b.holds)), b.holds+1))
	g.dynamic, g.calm, g.full = true, time.Time{}, time.Time{}
}

func (g *governor) next(now time.Time, limits Limits, b bounds, measures []cloud.Measure) cloud.Load {
	l := cloud.Load{At: now, Measures: measures, Number: b.most, Most: b.most, Dynamic: b.dynamic, Short: b.short, Held: b.back}
	g.fewer = g.fewer.At(now)
	b = g.heeding(b, now)
	if b.dynamic && !g.dynamic {
		g.turn(b, 0)
	}
	if g.dynamic = b.dynamic; g.number == 0 {
		*g = governor{number: b.most, wait: 1, past: map[string]time.Time{}, fewer: g.fewer}
	}
	if g.number > b.highest(g.number) {
		g.number, g.began, g.counted = b.most, "", false
	}
	if b.fewer != 0 && g.number > b.fewer {
		g.lowered(b.fewer)
	}
	worst, by, since := "", "", now
	for _, m := range measures {
		why := limits.past(m)
		if why == "" || isMemory(m) || isRoom(m) {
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
	switch {
	case worst != "":
		l.Why = g.pressed(worst, by, now.Sub(since), time.Duration(limits.Down))
	case b.short != nil:
		g.calm, g.full = time.Time{}, time.Time{}
		l.Why = b.short.String()
	case len(b.back) != 0:
		g.calm, g.full = time.Time{}, time.Time{}
		l.Why = l.HeldBy()
	default:
		l.Why = g.calmed(now, time.Duration(limits.Up), b)
	}
	if g.number == b.highest(g.number) {
		g.by = ""
	}
	if g.began != "" {
		l.Why += "; " + g.began
	}
	l.Number, l.Most, l.By = g.number, b.highest(g.number), g.by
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

func (g *governor) calmed(now time.Time, up time.Duration, b bounds) string {
	if g.calm.IsZero() {
		g.calm = now
	}
	long, wait := now.Sub(g.calm), up*time.Duration(g.wait)
	why := "all is within the limits"
	if long >= wait && g.rose {
		g.wait, g.rose = 1, false
	}
	switch {
	case b.fewer != 0 && g.number >= b.fewer:
		g.full = time.Time{}
		return why
	case g.number == b.most:
		return why
	case b.dynamic && !b.taken(b.holds, g.number):
		g.full = time.Time{}
		return why + ", and one item more is taken only while all places are taken"
	case b.dynamic && g.full.IsZero():
		g.full = now
	}
	if b.dynamic {
		long = min(long, now.Sub(g.full))
	}
	full := b.idle && b.taken(b.begun, g.number)
	switch {
	case full && !b.settled:
		return fmt.Sprintf("this machine is idle, and one item more is taken at the next measurement before which no item began for %s", measuring)
	case full:
		g.change(1)
		return "this machine is idle and all its places are taken, so one item more is taken"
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
	throttled map[string]map[string]float64
	quota     *cloud.Quota
	governor  governor
	strained  time.Time
	last      *cloud.Load
	bare      cloud.Load
	crests    crests
	start     *beginning
	held      map[occupied]bool
	before    map[occupied]bool
	short     *cloud.Shortage
	eased     time.Time
	back      []cloud.Shortage
	relaxed   time.Time
}

func (g *gauge) shortage(now time.Time, measures []cloud.Measure, limits ...Limits) *cloud.Shortage {
	for _, m := range measures {
		for _, l := range limits {
			why := l.past(m)
			if why == "" || !isMemory(m) {
				continue
			}
			if g.eased = (time.Time{}); g.short == nil {
				g.short = &cloud.Shortage{Measure: m.Name, Why: why, Since: now}
			}
			return g.short
		}
	}
	switch {
	case g.short == nil:
	case g.eased.IsZero():
		g.eased = now
	case now.Sub(g.eased) >= easing:
		g.short = nil
	}
	return g.short
}

func (g *gauge) keepsBack(now time.Time, measures []cloud.Measure, l Limits) []cloud.Shortage {
	was := g.back
	g.back = nil
	for _, m := range measures {
		why := l.past(m)
		if why == "" || !restrains(m) {
			continue
		}
		s := cloud.Shortage{Measure: m.Called(), Why: why, Since: now}
		if i := slices.IndexFunc(was, func(o cloud.Shortage) bool { return o.Measure == s.Measure }); i >= 0 {
			s.Since = was[i].Since
			if s.OfRoom() {
				s.Why = was[i].Why
			}
		}
		g.back = append(g.back, s)
	}
	left := cloud.Load{Held: was}.OutOfRoom()
	switch {
	case len(left) == 0 || len(cloud.Load{Held: g.back}.OutOfRoom()) != 0:
		g.relaxed = time.Time{}
		return g.back
	case g.relaxed.IsZero():
		g.relaxed = now
	}
	if now.Sub(g.relaxed) < easing {
		g.back = append(left, g.back...)
	}
	return g.back
}

func (g *gauge) strainedSince(began time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.at.Before(began) {
		began = g.at
	}
	return !g.strained.IsZero() && !g.strained.Before(began)
}

type occupied struct{ root, place string }

func (g *gauge) notes(held map[occupied]bool) { g.held, g.before = held, g.held }

func (g *gauge) settled(held map[occupied]bool) bool {
	for h := range held {
		if !g.before[h] {
			return false
		}
	}
	return g.before != nil
}

type beginning struct {
	at   time.Time
	left cloud.Load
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
	for _, look := range []func() (cloud.Measure, bool){swapped, memoryDisk, loadOfEach} {
		if m, has := look(); has {
			found = append(found, m)
		}
	}
	g.quota = g.throttling()
	return found
}

func controlGroups() (dirs []string) {
	data, _ := os.ReadFile(filepath.Join(procDir, "self", "cgroup"))
	for line := range strings.Lines(string(data)) {
		group, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		for group = path.Join("/", group); ; group = path.Dir(group) {
			if dirs = append(dirs, filepath.Join(cgroupDir, group)); group == "/" {
				break
			}
		}
	}
	return dirs
}

func numbersIn(file string) (map[string]float64, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	found := map[string]float64{}
	for line := range strings.Lines(string(data)) {
		if fields := strings.Fields(line); len(fields) > 1 {
			if n, err := strconv.ParseFloat(fields[1], 64); err == nil {
				found[strings.TrimSuffix(fields[0], ":")] = n
			}
		}
	}
	return found, nil
}

func (g *gauge) throttling() (least *cloud.Quota) {
	const throttled, periods = "nr_throttled", "nr_periods"
	before, fault := g.throttled, ""
	g.throttled = map[string]map[string]float64{}
	for _, dir := range controlGroups() {
		quota, err := quotaOf(dir)
		if err != nil {
			fault = err.Error()
			continue
		}
		now, _ := numbersIn(filepath.Join(dir, "cpu.stat"))
		count, counted := now[throttled]
		if counted {
			g.throttled[dir] = now
		} else if quota != 0 {
			fault = "how often its quota was used up cannot be read"
		}
		had, known := before[dir]
		more := count - had[throttled]
		if quota == 0 || !known || !counted || more <= 0 || least != nil && least.Processors <= quota {
			continue
		}
		least = &cloud.Quota{Processors: quota}
		if of := now[periods] - had[periods]; of >= more {
			share := max(0.1, math.Round(1000*more/of)/10)
			least.Share = &share
		}
	}
	if least == nil && fault != "" {
		return &cloud.Quota{Fault: fault}
	}
	return least
}

func limitIn(dir, name string) (fields []string, err error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if fields = strings.Fields(string(data)); err == nil && len(fields) == 0 {
		err = fmt.Errorf("%s of its control group is empty", name)
	}
	if err != nil || fields[0] == "max" {
		return nil, err
	}
	return fields, nil
}

func quotaOf(dir string) (float64, error) {
	fields, err := limitIn(dir, "cpu.max")
	if err != nil || fields == nil {
		return 0, err
	}
	var quota, period uint64
	if _, err := fmt.Sscan(strings.Join(fields, " "), &quota, &period); err != nil || period == 0 {
		return 0, errors.New("the processor quota of its control group cannot be understood")
	}
	return math.Round(100*float64(quota)/float64(period)) / 100, nil
}

func (l Limits) explained(load cloud.Load, quota *cloud.Quota) cloud.Load {
	for _, m := range load.Measures {
		if quota != nil && quota.Fault == "" && m.Name == pressureOf("cpu") && l.past(m) != "" {
			load.Why += fmt.Sprintf("; the processor quota of its service holds it back (processors: %v)", quota.Processors)
		}
	}
	return load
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
	found, err := numbersIn(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return 0, err
	}
	available, ok := found["MemAvailable"]
	total := found["MemTotal"]
	if !ok || total == 0 {
		return 0, errors.New("the memory of this machine cannot be understood")
	}
	least, limited := 100*available/total, false
	for _, dir := range controlGroups() {
		limit, left, err := roomIn(dir)
		if err != nil {
			return 0, err
		}
		if limit != 0 && limit < total {
			if free := 100 * min(available, left) / limit; !limited || free < least {
				least, limited = free, true
			}
		}
	}
	return least, nil
}

func roomIn(dir string) (limit, left float64, err error) {
	const kilo = 1 << 10
	fields, err := limitIn(dir, "memory.max")
	if err != nil || fields == nil {
		return 0, 0, err
	}
	limit, err = strconv.ParseFloat(fields[0], 64)
	if err != nil || limit <= 0 {
		return 0, 0, errors.New("the limit of memory of its control group cannot be understood")
	}
	text, err := os.ReadFile(filepath.Join(dir, "memory.current"))
	if err != nil {
		return 0, 0, err
	}
	used, err := strconv.ParseFloat(strings.TrimSpace(string(text)), 64)
	if err != nil {
		return 0, 0, errors.New("the memory that its control group uses cannot be understood")
	}
	held, err := numbersIn(filepath.Join(dir, "memory.stat"))
	if err == nil && len(held) == 0 {
		err = errors.New("what the kernel can drop of the memory of its control group cannot be understood")
	}
	if err != nil {
		return 0, 0, err
	}
	used -= held["active_file"] + held["inactive_file"] + held["slab_reclaimable"]
	return limit / kilo, max(0, limit-max(0, used)) / kilo, nil
}

func swapped() (m cloud.Measure, has bool) {
	found, err := numbersIn(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return measured(cloud.MeasureSwap, 0, err), true
	}
	all := found["SwapTotal"]
	if all == 0 {
		return m, false
	}
	free, ok := found["SwapFree"]
	if !ok {
		err = errors.New("the swap of this machine cannot be understood")
	}
	return measured(cloud.MeasureSwap, 100*(all-free)/all, err), true
}

func loadOfEach() (cloud.Measure, bool) {
	mean, processors, err := waiting()
	if err == nil && processors == 0 {
		err = errors.New("the processors of this machine cannot be counted")
	}
	m := measured(cloud.MeasureLoad, mean/float64(max(1, processors)), err)
	if err == nil {
		m.Of = strconv.Itoa(processors)
	}
	return m, true
}

func waiting() (mean float64, processors int, err error) {
	data, err := os.ReadFile(filepath.Join(procDir, "loadavg"))
	if err != nil {
		return 0, 0, err
	}
	first, _, _ := strings.Cut(string(data), " ")
	if mean, err = strconv.ParseFloat(first, 64); err != nil {
		return 0, 0, err
	}
	if data, err = os.ReadFile(filepath.Join(procDir, "stat")); err != nil {
		return 0, 0, err
	}
	for line := range strings.Lines(string(data)) {
		name, _, _ := strings.Cut(line, " ")
		if number, is := strings.CutPrefix(name, "cpu"); is && number != "" {
			processors++
		}
	}
	return mean, processors, nil
}

func (f *Factory) recall(now time.Time) {
	s := &beginning{at: now}
	if last, err := f.store.last(); err == nil {
		f.overruns.mu.Lock()
		f.overruns.read = last
		f.overruns.mu.Unlock()
	}
	if data, err := os.ReadFile(f.runtime(loadFile)); err != nil || json.Unmarshal(data, &s.left) != nil {
		s.left = cloud.Load{}
	}
	g := &f.gauge
	g.mu.Lock()
	defer g.mu.Unlock()
	g.at, g.busy, g.all, g.governor, g.last, g.start = time.Time{}, 0, 0, governor{}, nil, s
	g.held, g.before, g.strained = nil, nil, time.Time{}
	g.throttled, g.quota = nil, nil
	g.short, g.eased = nil, time.Time{}
	g.back, g.relaxed = nil, time.Time{}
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
	less := governor{fewer: s.left.Fewer.With(g.governor.fewer, s.at)}
	b := less.bounds(c, had, s.at)
	now := resumed(s.left, s.at, b)
	now.fewer = less.fewer
	g.governor = now
	if s.at.Sub(s.left.At) < remembered {
		g.short, g.back = s.left.Short, s.left.OutOfRoom()
	}
	return f.keepLoad(cloud.Load{At: s.at, Number: now.number, Most: b.highest(now.number), Why: now.began, By: now.by, Dynamic: b.dynamic, Short: g.short, Held: g.back})
}

func resumed(left cloud.Load, at time.Time, b bounds) governor {
	now := governor{wait: 1, past: map[string]time.Time{}, dynamic: b.dynamic}
	if left.Number > 0 && at.Sub(left.At) < remembered && (left.Dynamic || !b.dynamic) {
		now.number = b.within(left.Number)
		now.began = fmt.Sprintf("it began with the %s that it had when it stopped", several(now.number, "place"))
		if now.number < b.most {
			now.by = left.By
		}
		return now
	}
	now.count(b)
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
	holds := len(f.has(c)[f.me()])
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.governor.counted {
		return nil
	}
	b := g.governor.bounds(c, holds, time.Now())
	g.governor.count(b)
	g.governor.counted = false
	l := g.bare
	l.Number, l.Most, l.Why = g.governor.number, b.highest(g.governor.number), g.governor.began
	return f.keepLoad(l)
}

func (g *governor) count(b bounds) {
	g.number = b.within(max(b.holds, 1))
	g.began = "it began with one place, and had no item"
	if b.holds > 0 {
		g.began = fmt.Sprintf("it began with the %s that it still had", several(b.holds, "item"))
	}
}

func (f *Factory) becomesDynamic(c Config) error {
	g := &f.gauge
	g.mu.Lock()
	done := !c.Machine.Dynamic || g.last == nil || g.governor.dynamic
	g.mu.Unlock()
	if done {
		return nil
	}
	holds := len(placesIn(f.has(c)[f.me()]))
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.governor.dynamic {
		return nil
	}
	l, b := g.bare, g.governor.bounds(c, holds, time.Now())
	g.governor.turn(b, l.Number)
	g.governor.began = fmt.Sprintf("since %s is %d it goes on with at most one place more than it works on", engine.RunningMax, engine.Dynamic)
	l.Number, l.Most, l.Why, l.By, l.Dynamic = g.governor.number, b.highest(g.governor.number), g.governor.began, "", true
	return f.keepLoad(l)
}

func several(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func (f *Factory) keepLoad(l cloud.Load) error {
	f.gauge.bare = l
	if l.Fewer = f.gauge.governor.fewer; l.Fewer != nil && l.Dynamic {
		if l.Why += "; " + l.Fewer.String(); l.Number == l.Fewer.Most {
			l.By = byOverrun
		}
	}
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
	source, err := f.source()
	if err != nil {
		return err
	}
	if j, err := f.joined(); j != nil && err == nil && f.lacksAt(ctx, source) != nil {
		return nil
	}
	c, err := f.configAt(ctx, source)
	if err != nil {
		return err
	}
	err = f.gauges(c, now)
	if f.role.many() {
		number, _ := f.allows(c)
		f.able.may(number)
	}
	return err
}

func (f *Factory) gauges(c Config, now time.Time) error {
	if err := errors.Join(f.settle(c), f.becomesDynamic(c), f.overran(context.Background()), f.takesFewer(c, nil, now)); err != nil {
		return err
	}
	if !c.Machine.Dynamic {
		c.Machine.Limits.Load = 0
	}
	held := map[occupied]bool{}
	for place := range placesIn(f.has(c)[f.me()]) {
		held[occupied{f.Root, place}] = true
	}
	b := bounds{most: c.Machine.Most, dynamic: c.Machine.Dynamic, holds: len(held), begun: len(held)}
	g, p, own := &f.gauge, f.pool(), &c.Machine.Limits
	read, divided := g.read, dividedApart
	if p != nil {
		shared, quota := p.read(now)
		read = func() []cloud.Measure {
			g.quota = quota
			return shared
		}
		divided = func() *cloud.Division { return p.divided(f.Root) }
		b.crowded, b.shared = p.crowded(now)
		var load *Limits
		b.begun, b.settled, load = p.stands(f.Root)
		own = cmp.Or(load, own)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.at.IsZero() && now.Sub(g.at) < measuring {
		return nil
	}
	first := g.at.IsZero()
	g.at = now
	measures := read()
	if slices.ContainsFunc(measures, func(m cloud.Measure) bool { return !restrains(m) && c.Machine.Limits.past(m) != "" }) {
		g.strained = now
	}
	g.notes(held)
	was := g.short
	if b.short = g.shortage(now, measures, c.Machine.Limits, *own); (was == nil) != (b.short == nil) {
		f.share.hurry.Store(true)
	}
	kept := g.back
	if b.back = g.keepsBack(now, measures, c.Machine.Limits); !slices.EqualFunc(kept, b.back, func(a, b cloud.Shortage) bool { return a.Measure == b.Measure }) {
		f.share.hurry.Store(true)
	}
	if first && b.short == nil && len(b.back) == 0 {
		return nil
	}
	if b.idle = own.idle(measures); p == nil {
		b.settled = g.settled(held)
	}
	load := c.Machine.Limits.explained(g.governor.next(now, c.Machine.Limits, b, measures), g.quota)
	load.Quota, load.Uses = g.quota, divided()
	return f.keepLoad(load)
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
	f.becomesDynamic(c)
	f.takesFewer(c, nil, time.Now())
	b := bounds{most: c.Machine.Most}
	if l := f.loaded(); l != nil {
		return b.within(l.Number)
	}
	if c.Machine.Dynamic {
		return b.within(max(1, len(f.has(c)[f.me()])))
	}
	return b.most
}
