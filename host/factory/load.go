package factory

import (
	"cmp"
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
	Measuring  = 15 * time.Second
	longest    = 8
	Remembered = time.Hour
	Easing     = time.Minute
	LoadFile   = "load.json"

	CpuUse     = "cpu use"
	FreeMemory = "free memory"
)

var ProcDir = "/proc"

func LimitsOf(machineType string) Limits {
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
	data, err := os.ReadFile(filepath.Join(ProcDir, "pressure", name))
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
	all := map[string]float64{CpuUse: l.CPU, FreeMemory: l.Memory, cloud.MeasureSwap: l.Swap, cloud.MeasureDisk: l.Disk, cloud.MeasureLoad: l.Load}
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

func (l Limits) Past(m cloud.Measure) string {
	limit := l.all()[m.Name]
	switch {
	case limit == 0 || m.Fault != "":
		return ""
	case m.Name == FreeMemory && m.Value < limit:
		return fmt.Sprintf("%s is %s and the least is %v%%", m.Called(), m.Amount(), limit)
	case m.Name == cloud.MeasureLoad && m.Value > limit:
		return fmt.Sprintf("%s is %s and the most is %v", m.Called(), m.Amount(), limit)
	case m.Name != FreeMemory && m.Value > limit:
		return fmt.Sprintf("%s is %s and the most is %v%%", m.Called(), m.Amount(), limit)
	}
	return ""
}

func (l Limits) Idle(measures []cloud.Measure) bool {
	all, some := l.all(), false
	for _, m := range measures {
		limit := all[m.Name]
		switch {
		case l.Past(m) != "":
			return false
		case limit == 0 || m.Fault != "" || m.Name == FreeMemory || Restrains(m):
		case m.Value > limit/2:
			return false
		default:
			some = true
		}
	}
	return some
}

func isMemory(m cloud.Measure) bool {
	return m.Name == FreeMemory || m.Name == pressureOf("memory")
}

func isRoom(m cloud.Measure) bool {
	return m.Name == cloud.MeasureSwap || m.Name == cloud.MeasureDisk
}

func Restrains(m cloud.Measure) bool { return isRoom(m) || m.Name == cloud.MeasureLoad }

type Bounds struct {
	Most    int
	Dynamic bool
	Holds   int
	Crowded bool
	Shared  int
	Idle    bool
	Settled bool
	Begun   int
	fewer   int
	Short   *cloud.Shortage
	Back    []cloud.Shortage
}

func (b Bounds) Within(number int) int {
	return min(number, b.Highest(number), cmp.Or(b.fewer, number))
}

func (b Bounds) Highest(number int) int { return cmp.Or(b.Most, number) }

func (b Bounds) taken(holds, number int) bool {
	return (holds >= number || b.Crowded) && (b.Shared == 0 || number < b.Shared)
}

type Governor struct {
	Number  int
	Dynamic bool
	full    time.Time
	Wait    int
	rose    bool
	calm    time.Time
	Past    map[string]time.Time
	By      string
	Began   string
	Counted bool
	Fewer   *cloud.Fewer
}

func (g *Governor) heeding(b Bounds, now time.Time) Bounds {
	if less := g.Fewer.At(now); less != nil && b.Dynamic {
		b.fewer = less.Most
	}
	return b
}

func (g *Governor) Bounds(c Config, holds int, now time.Time) Bounds {
	return g.heeding(Bounds{Most: c.Machine.Most, Dynamic: c.Machine.Dynamic, Holds: holds}, now)
}

func (g *Governor) Lowered(to int) {
	if g.Fewer != nil {
		less := *g.Fewer
		less.Was = max(less.Was, g.Number)
		g.Fewer = &less
	}
	g.Number, g.Began, g.Counted = to, "", false
	g.calm, g.full = time.Time{}, time.Time{}
}

func (g *Governor) change(by int) {
	g.Number += by
	g.rose = by > 0
	g.calm, g.full = time.Time{}, time.Time{}
	clear(g.Past)
	g.Began, g.Counted = "", false
}

func (g *Governor) Turn(b Bounds, had int) {
	if g.Past == nil {
		*g = Governor{Number: g.Number, Wait: 1, Past: map[string]time.Time{}, Fewer: g.Fewer}
	}
	g.Number = b.Within(min(cmp.Or(g.Number, had, max(1, b.Holds)), b.Holds+1))
	g.Dynamic, g.calm, g.full = true, time.Time{}, time.Time{}
}

func (g *Governor) Next(now time.Time, limits Limits, b Bounds, measures []cloud.Measure) cloud.Load {
	l := cloud.Load{At: now, Measures: measures, Number: b.Most, Most: b.Most, Dynamic: b.Dynamic, Short: b.Short, Held: b.Back}
	g.Fewer = g.Fewer.At(now)
	b = g.heeding(b, now)
	if b.Dynamic && !g.Dynamic {
		g.Turn(b, 0)
	}
	if g.Dynamic = b.Dynamic; g.Number == 0 {
		*g = Governor{Number: b.Most, Wait: 1, Past: map[string]time.Time{}, Fewer: g.Fewer}
	}
	if g.Number > b.Highest(g.Number) {
		g.Number, g.Began, g.Counted = b.Most, "", false
	}
	if b.fewer != 0 && g.Number > b.fewer {
		g.Lowered(b.fewer)
	}
	worst, by, since := "", "", now
	for _, m := range measures {
		why := limits.Past(m)
		if why == "" || isMemory(m) || isRoom(m) {
			delete(g.Past, m.Name)
			continue
		}
		if _, ok := g.Past[m.Name]; !ok {
			g.Past[m.Name] = now
		}
		if worst == "" || g.Past[m.Name].Before(since) {
			worst, by, since = why, m.Name, g.Past[m.Name]
		}
	}
	switch {
	case worst != "":
		l.Why = g.pressed(worst, by, now.Sub(since), time.Duration(limits.Down))
	case b.Short != nil:
		g.calm, g.full = time.Time{}, time.Time{}
		l.Why = b.Short.String()
	case len(b.Back) != 0:
		g.calm, g.full = time.Time{}, time.Time{}
		l.Why = l.HeldBy()
	default:
		l.Why = g.calmed(now, time.Duration(limits.Up), b)
	}
	if g.Number == b.Highest(g.Number) {
		g.By = ""
	}
	if g.Began != "" {
		l.Why += "; " + g.Began
	}
	l.Number, l.Most, l.By = g.Number, b.Highest(g.Number), g.By
	return l
}

func (g *Governor) pressed(worst, by string, long, down time.Duration) string {
	g.calm = time.Time{}
	why := fmt.Sprintf("%s, for %s", worst, long.Round(time.Second))
	if long >= down {
		g.By = by
	}
	switch {
	case g.Number == 1:
		return why + ", and one item can always run"
	case long < down:
		return fmt.Sprintf("%s of the %s before one item less is taken", why, down)
	}
	if g.rose {
		g.Wait = min(2*g.Wait, longest)
	}
	g.change(-1)
	return why + ", so one item less is taken"
}

func (g *Governor) calmed(now time.Time, up time.Duration, b Bounds) string {
	if g.calm.IsZero() {
		g.calm = now
	}
	long, wait := now.Sub(g.calm), up*time.Duration(g.Wait)
	why := "all is within the limits"
	if long >= wait && g.rose {
		g.Wait, g.rose = 1, false
	}
	switch {
	case b.fewer != 0 && g.Number >= b.fewer:
		g.full = time.Time{}
		return why
	case g.Number == b.Most:
		return why
	case b.Dynamic && !b.taken(b.Holds, g.Number):
		g.full = time.Time{}
		return why + ", and one item more is taken only while all places are taken"
	case b.Dynamic && g.full.IsZero():
		g.full = now
	}
	if b.Dynamic {
		long = min(long, now.Sub(g.full))
	}
	full := b.Idle && b.taken(b.Begun, g.Number)
	switch {
	case full && !b.Settled:
		return fmt.Sprintf("this machine is idle, and one item more is taken at the next measurement before which no item began for %s", Measuring)
	case full:
		g.change(1)
		return "this machine is idle and all its places are taken, so one item more is taken"
	case long < wait:
		return fmt.Sprintf("%s for %s of the %s before one item more is taken", why, long.Round(time.Second), wait)
	}
	g.change(1)
	return fmt.Sprintf("%s for %s, so one item more is taken", why, long.Round(time.Second))
}

type Gauge struct {
	Mu        sync.Mutex
	At        time.Time
	Busy, All float64
	Throttled map[string]float64
	Quota     float64
	Governor  Governor
	Strained  time.Time
	Last      *cloud.Load
	Bare      cloud.Load
	Crests    Crests
	Start     *Beginning
	Held      map[Occupied]bool
	Before    map[Occupied]bool
	Short     *cloud.Shortage
	Eased     time.Time
	Back      []cloud.Shortage
	Relaxed   time.Time
}

func (g *Gauge) Shortage(now time.Time, measures []cloud.Measure, limits ...Limits) *cloud.Shortage {
	for _, m := range measures {
		for _, l := range limits {
			why := l.Past(m)
			if why == "" || !isMemory(m) {
				continue
			}
			if g.Eased = (time.Time{}); g.Short == nil {
				g.Short = &cloud.Shortage{Measure: m.Name, Why: why, Since: now}
			}
			return g.Short
		}
	}
	switch {
	case g.Short == nil:
	case g.Eased.IsZero():
		g.Eased = now
	case now.Sub(g.Eased) >= Easing:
		g.Short = nil
	}
	return g.Short
}

func (g *Gauge) KeepsBack(now time.Time, measures []cloud.Measure, l Limits) []cloud.Shortage {
	was := g.Back
	g.Back = nil
	for _, m := range measures {
		why := l.Past(m)
		if why == "" || !Restrains(m) {
			continue
		}
		s := cloud.Shortage{Measure: m.Called(), Why: why, Since: now}
		if i := slices.IndexFunc(was, func(o cloud.Shortage) bool { return o.Measure == s.Measure }); i >= 0 {
			s.Since = was[i].Since
			if s.OfRoom() {
				s.Why = was[i].Why
			}
		}
		g.Back = append(g.Back, s)
	}
	left := cloud.Load{Held: was}.OutOfRoom()
	switch {
	case len(left) == 0 || len(cloud.Load{Held: g.Back}.OutOfRoom()) != 0:
		g.Relaxed = time.Time{}
		return g.Back
	case g.Relaxed.IsZero():
		g.Relaxed = now
	}
	if now.Sub(g.Relaxed) < Easing {
		g.Back = append(left, g.Back...)
	}
	return g.Back
}

func (g *Gauge) StrainedSince(began time.Time) bool {
	g.Mu.Lock()
	defer g.Mu.Unlock()
	if g.At.Before(began) {
		began = g.At
	}
	return !g.Strained.IsZero() && !g.Strained.Before(began)
}

type Occupied struct{ Root, Place string }

func (g *Gauge) Notes(held map[Occupied]bool) { g.Held, g.Before = held, g.Held }

func (g *Gauge) Settled(held map[Occupied]bool) bool {
	for h := range held {
		if !g.Before[h] {
			return false
		}
	}
	return g.Before != nil
}

type Beginning struct {
	At   time.Time
	Left cloud.Load
}

func measured(name string, value float64, err error) cloud.Measure {
	if err != nil {
		return cloud.Measure{Name: name, Fault: err.Error()}
	}
	return cloud.Measure{Name: name, Value: math.Round(value*10) / 10}
}

func pressureOf(name string) string { return name + " pressure" }

func (g *Gauge) Read() []cloud.Measure {
	use, err := g.use()
	free, unread := unused()
	found := []cloud.Measure{measured(CpuUse, use, err), measured(FreeMemory, free, unread)}
	for _, r := range (Pressure{}).limits() {
		now, err := pressed(r.name)
		found = append(found, measured(pressureOf(r.name), now, err))
	}
	for _, look := range []func() (cloud.Measure, bool){swapped, MemoryDisk, loadOfEach} {
		if m, has := look(); has {
			found = append(found, m)
		}
	}
	g.Quota = g.throttling()
	return found
}

func (g *Gauge) throttling() (least float64) {
	before := g.Throttled
	g.Throttled = map[string]float64{}
	data, _ := os.ReadFile(filepath.Join(ProcDir, "self", "cgroup"))
	for line := range strings.Lines(string(data)) {
		group, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		for group = path.Join("/", group); ; group = path.Dir(group) {
			dir := filepath.Join(CgroupDir, group)
			if count, ok := throttledIn(dir); ok {
				g.Throttled[group] = count
				had, known := before[group]
				if quota := quotaOf(dir); known && count > had && quota > 0 && (least == 0 || quota < least) {
					least = quota
				}
			}
			if group == "/" {
				break
			}
		}
	}
	return least
}

func throttledIn(dir string) (float64, bool) {
	data, _ := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "nr_throttled "); ok {
			count, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			return float64(count), err == nil
		}
	}
	return 0, false
}

func quotaOf(dir string) float64 {
	data, _ := os.ReadFile(filepath.Join(dir, "cpu.max"))
	var quota, period uint64
	if _, err := fmt.Sscan(string(data), &quota, &period); err != nil || period == 0 {
		return 0
	}
	return float64(quota) / float64(period)
}

func (l Limits) Explained(load cloud.Load, quota float64) cloud.Load {
	for _, m := range load.Measures {
		if quota > 0 && m.Name == pressureOf("cpu") && l.Past(m) != "" {
			load.Why += fmt.Sprintf("; the processor quota of its service holds it back (processors: %v)", math.Round(quota*100)/100)
		}
	}
	return load
}

func (g *Gauge) use() (float64, error) {
	busy, all := g.Busy, g.All
	var err error
	if g.Busy, g.All, err = ticks(); err != nil {
		return 0, err
	}
	if all == 0 || g.All <= all {
		return 0, errors.New("it takes two readings")
	}
	return max(0, 100*(g.Busy-busy)/(g.All-all)), nil
}

func ticks() (busy, all float64, err error) {
	const idle, iowait, steal = 3, 4, 7
	data, err := os.ReadFile(filepath.Join(ProcDir, "stat"))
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

func meminfo() (map[string]float64, error) {
	data, err := os.ReadFile(filepath.Join(ProcDir, "meminfo"))
	if err != nil {
		return nil, err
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
	return found, nil
}

func unused() (float64, error) {
	found, err := meminfo()
	if err != nil {
		return 0, err
	}
	available, ok := found["MemAvailable"]
	if !ok || found["MemTotal"] == 0 {
		return 0, errors.New("the memory of this machine cannot be understood")
	}
	return 100 * available / found["MemTotal"], nil
}

func swapped() (m cloud.Measure, has bool) {
	found, err := meminfo()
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
	data, err := os.ReadFile(filepath.Join(ProcDir, "loadavg"))
	if err != nil {
		return 0, 0, err
	}
	first, _, _ := strings.Cut(string(data), " ")
	if mean, err = strconv.ParseFloat(first, 64); err != nil {
		return 0, 0, err
	}
	if data, err = os.ReadFile(filepath.Join(ProcDir, "stat")); err != nil {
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

func Resumed(left cloud.Load, at time.Time, b Bounds) Governor {
	now := Governor{Wait: 1, Past: map[string]time.Time{}, Dynamic: b.Dynamic}
	if left.Number > 0 && at.Sub(left.At) < Remembered && (left.Dynamic || !b.Dynamic) {
		now.Number = b.Within(left.Number)
		now.Began = fmt.Sprintf("it began with the %s that it had when it stopped", several(now.Number, "place"))
		if now.Number < b.Most {
			now.By = left.By
		}
		return now
	}
	now.Count(b)
	now.Counted = true
	return now
}

func (g *Governor) Count(b Bounds) {
	g.Number = b.Within(max(b.Holds, 1))
	g.Began = "it began with one place, and had no item"
	if b.Holds > 0 {
		g.Began = fmt.Sprintf("it began with the %s that it still had", several(b.Holds, "item"))
	}
}

func several(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func (f *Factory) Loaded() *cloud.Load {
	f.Gauge.Mu.Lock()
	last := f.Gauge.Last
	f.Gauge.Mu.Unlock()
	if last != nil || !f.Serving() {
		return last
	}
	var l cloud.Load
	data, err := os.ReadFile(f.Runtime(LoadFile))
	if err != nil || json.Unmarshal(data, &l) != nil {
		return nil
	}
	return &l
}
