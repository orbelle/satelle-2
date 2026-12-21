package driver

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const DefaultPressureDir = "/proc/pressure"

func readPressure(dir, name string) (float64, error) {
	path := filepath.Join(dir, name)
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(b)) {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		for _, kv := range fields[1:] {
			if v, ok := strings.CutPrefix(kv, "avg60="); ok {
				return strconv.ParseFloat(v, 64)
			}
		}
	}
	return 0, errors.New(path + " holds no some avg60")
}

type routeBuffer struct {
	name     string
	size     int
	waiting  int
	upstream int
}

func (b routeBuffer) count() int { return b.waiting + b.upstream }

func (b routeBuffer) full() bool { return b.count() >= b.size }

type admission struct {
	host     string
	pressure string
	buffers  []routeBuffer
	report   *factory.HostAdmission
}

func (a admission) bufferHold(p *kernel.Process, it *factory.Item) string {
	flow, ok := p.Workflows[it.Workflow]
	if !ok {
		return ""
	}
	for _, b := range a.buffers {
		if !b.full() {
			continue
		}
		if _, upstream := p.BufferRoute(flow, b.name); upstream[it.Station] {
			return fmt.Sprintf("host %s holds new sessions on route %s: the work bound for %s is %d of its buffer %d (%d waiting for it, %d in sessions upstream of it)",
				a.host, it.Workflow, b.name, b.count(), b.size, b.waiting, b.upstream)
		}
	}
	return ""
}

func (a *admission) started(p *kernel.Process, it *factory.Item) {
	flow, ok := p.Workflows[it.Workflow]
	if !ok {
		return
	}
	for i := range a.buffers {
		b := &a.buffers[i]
		if _, upstream := p.BufferRoute(flow, b.name); !upstream[it.Station] {
			continue
		}
		b.upstream++
		a.report.Buffers[i].Count = b.count()
		if b.full() && a.report.Holding == "" {
			a.report.Holding = fmt.Sprintf("the routes through buffer %s is full (%d of %d)", b.name, b.count(), b.size)
		}
	}
}

func (d *Driver) hostDriver() policy.HostDriver {
	if d.Control == "" {
		return policy.HostDriver{}
	}
	settings, err := policy.LoadHostSettings(d.Control)
	why := ""
	if err != nil {
		why = fmt.Sprintf("admission: %v; this host applies only the policy's pressure limits and buffers", err)
	}
	d.mu.Lock()
	same := d.hostRefused == why
	d.hostRefused = why
	d.mu.Unlock()
	if !same && why != "" {
		d.logf("%s", why)
	}
	return settings.Driver
}

func merged[V any](base, over map[string]V) map[string]V {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]V{}
	}
	maps.Copy(out, over)
	return out
}

func (d *Driver) admission(pol *policy.Policy, s *factory.State, now int64) admission {
	local := d.hostDriver()
	a := admission{host: d.host()}
	limits := merged(pol.Driver.Pressure, local.Pressure)
	sizes := merged(pol.Driver.Buffers, local.Buffers)
	if len(limits) == 0 && len(sizes) == 0 {
		return a
	}
	a.report = &factory.HostAdmission{}
	dir := cmp.Or(local.PressureDir, DefaultPressureDir)
	var over []string
	for _, name := range slices.Sorted(maps.Keys(limits)) {
		hp := factory.HostPressure{Resource: name, Limit: limits[name]}
		v, err := readPressure(dir, name)
		switch {
		case err != nil:
			hp.Unread = err.Error()
		default:
			hp.Avg60 = v
			if v > hp.Limit {
				over = append(over, fmt.Sprintf("%s pressure some avg60 %.2f is above its limit %g", name, v, hp.Limit))
			}
		}
		a.report.Pressure = append(a.report.Pressure, hp)
	}
	if len(over) > 0 {
		a.pressure = fmt.Sprintf("host %s starts no new performer session: %s", a.host, strings.Join(over, ", "))
	}
	var full []string
	for _, name := range slices.Sorted(maps.Keys(sizes)) {
		b := routeBuffer{name: name, size: sizes[name]}
		for _, it := range s.Items {
			if it.Finished() != "" || it.Hold != nil {
				continue
			}
			flow, ok := pol.Workflows[it.Workflow]
			if !ok {
				continue
			}
			limited, upstream := pol.Process.BufferRoute(flow, name)
			switch {
			case limited[it.Station]:
				b.waiting++
			case upstream[it.Station] && it.HoldsPerformerSlot(now):
				b.upstream++
			}
		}
		a.buffers = append(a.buffers, b)
		a.report.Buffers = append(a.report.Buffers, factory.HostBuffer{Name: name, Count: b.count(), Buffer: b.size})
		if b.full() {
			full = append(full, fmt.Sprintf("buffer %s is full (%d of %d)", name, b.count(), b.size))
		}
	}
	a.report.Holding = a.pressure
	if a.report.Holding == "" && len(full) > 0 {
		a.report.Holding = "the routes through " + strings.Join(full, ", ")
	}
	return a
}

func (d *Driver) notePressure(why string) {
	d.mu.Lock()
	same := d.pressured == why
	d.pressured = why
	d.mu.Unlock()
	if !same && why != "" {
		d.logf("pressure: %s", why)
	}
}

func returnedForRework(p *kernel.Process, it *factory.Item) bool {
	flow := p.Workflows[it.Workflow]
	if factory.StationLands(flow, flow.Stations[it.Station]) {
		return false
	}
	return Reworks(flow, it, it.Station) > 0
}

func reworkFirst(p *kernel.Process, s *factory.State, queue []*factory.Item) {
	n := 0
	for n < len(queue) && queue[n].Kind == factory.StoryKind {
		n++
	}
	slices.SortStableFunc(queue[:n], func(x, y *factory.Item) int {
		if c := cmp.Compare(s.PriorityOf(x), s.PriorityOf(y)); c != 0 {
			return c
		}
		switch rx, ry := returnedForRework(p, x), returnedForRework(p, y); {
		case rx && !ry:
			return -1
		case ry && !rx:
			return 1
		}
		return 0
	})
}
