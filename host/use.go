package host

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	useFile = "use.json"
	tick    = 10 * time.Millisecond
)

type lineage struct {
	parent int
	used   time.Duration
}

type tally struct {
	used time.Duration
	gone bool
}

type spending struct {
	mu   sync.Mutex
	over map[string]map[string]time.Duration
}

func (s *spending) notes(who, run string, used time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over == nil {
		s.over = map[string]map[string]time.Duration{}
	}
	if s.over[who] == nil {
		s.over[who] = map[string]time.Duration{}
	}
	s.over[who][run] = used
}

func (s *spending) take() map[string]map[string]time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	over := s.over
	s.over = nil
	return over
}

type meter struct {
	at    time.Time
	all   time.Duration
	runs  map[string]map[string]tally
	spent spending
}

func (m *meter) forget() {
	m.at, m.all, m.runs = time.Time{}, 0, nil
	m.spent.take()
}

func (m *meter) read(now time.Time, self int, runs map[string]map[string]int) (uses map[string]cloud.Use, rest cloud.Use) {
	all := processes()
	uses = map[string]cloud.Use{}
	if _, ok := all[self]; !ok {
		m.forget()
		for who := range runs {
			uses[who] = cloud.Use{}
		}
		return uses, rest
	}
	over, span := m.spent.take(), now.Sub(m.at)
	type run struct{ who, name string }
	roots, used, held := map[int]run{}, map[run]time.Duration{}, map[string]*memoryHeld{"": {}}
	for who, of := range runs {
		held[who] = &memoryHeld{}
		for name, pid := range of {
			if all[pid].parent == self {
				roots[pid] = run{who, name}
				used[run{who, name}] = 0
			}
		}
	}
	total := time.Duration(0)
	for pid, p := range all {
		at := pid
		for range all {
			if _, is := roots[at]; is || at == self || at == 0 {
				break
			}
			at = all[at].parent
		}
		of, is := roots[at]
		if !is && at != self {
			continue
		}
		total += p.used
		if is {
			used[of] += p.used
		}
		held[of.who].adds(pid)
	}
	next, known, others := map[string]map[string]tally{}, !m.at.IsZero() && span > 0, total-m.all
	for who := range runs {
		had, measured := m.runs[who]
		next[who] = map[string]tally{}
		grown := time.Duration(0)
		for of, is := range used {
			if _, ended := over[who][of.name]; of.who == who && !ended {
				next[who][of.name] = tally{used: is}
				grown += max(0, is-had[of.name].used)
			}
		}
		for name, is := range over[who] {
			grown += max(0, is-had[name].used)
		}
		for name, was := range had {
			_, lives := next[who][name]
			if _, ended := over[who][name]; !lives && !ended && !was.gone {
				next[who][name] = tally{was.used, true}
			}
		}
		use := cloud.Use{Memory: held[who].memory()}
		if measured && span > 0 {
			use.Processors = rateOver(grown, span)
		} else {
			known = false
		}
		others -= grown
		uses[who] = use
	}
	rest.Memory = held[""].memory()
	if known {
		rest.Processors = rateOver(others, span)
	}
	m.at, m.all, m.runs = now, total, next
	return uses, rest
}

func rateOver(grown, span time.Duration) *float64 {
	n := math.Round(100*max(0, grown.Seconds()/span.Seconds())) / 100
	return &n
}

func processes() map[int]lineage {
	const parent, times = 1, 11
	all := map[int]lineage{}
	stats, _ := filepath.Glob(filepath.Join(procDir, "[0-9]*", "stat"))
	for _, stat := range stats {
		data, _ := os.ReadFile(stat)
		said := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(stat)))
		if err != nil || len(said) < times+4 {
			continue
		}
		var p lineage
		p.parent, err = strconv.Atoi(said[parent])
		for _, field := range said[times : times+4] {
			n, fault := strconv.ParseInt(field, 10, 64)
			if fault != nil {
				err = fault
			}
			p.used += time.Duration(n) * tick
		}
		if err == nil {
			all[pid] = p
		}
	}
	return all
}

type memoryHeld struct {
	kilobytes float64
	unread    bool
}

func (h *memoryHeld) adds(pid int) {
	n, ok := memoryUsed(pid)
	h.kilobytes += n
	h.unread = h.unread || !ok
}

func (h *memoryHeld) memory() *int64 {
	if h.unread {
		return nil
	}
	n := int64(math.Round(h.kilobytes/(1<<10))) << 20
	return &n
}

func memoryUsed(pid int) (kilobytes float64, known bool) {
	dir := filepath.Join(procDir, strconv.Itoa(pid))
	if held, err := numbersIn(filepath.Join(dir, "smaps_rollup")); err == nil {
		if n, ok := held["Pss"]; ok {
			return n, true
		}
	}
	held, err := numbersIn(filepath.Join(dir, "status"))
	if err != nil {
		return 0, !exists(dir)
	}
	_, lives := held["VmRSS"]
	own, has := held["RssAnon"]
	return own + held["RssShmem"], has || !lives
}

func apartUseFile() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, useFile), err
}

func dividedApart() *cloud.Division {
	if os.Getenv(isApart) == "" {
		return nil
	}
	file, err := apartUseFile()
	if err != nil || !exists(file) {
		return nil
	}
	var d cloud.Division
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &d) != nil {
		return &cloud.Division{}
	}
	return &d
}

func othersOf(uses map[string]cloud.Use, but string) (all cloud.Use) {
	memory, processors := int64(0), 0.0
	all = cloud.Use{Memory: &memory, Processors: &processors}
	for who, use := range uses {
		if who == but {
			continue
		}
		if use.Memory == nil || all.Memory == nil {
			all.Memory = nil
		} else {
			memory += *use.Memory
		}
		if use.Processors == nil || all.Processors == nil {
			all.Processors = nil
		} else {
			processors += *use.Processors
		}
	}
	processors = math.Round(100*processors) / 100
	return all
}

func (f *Factory) counts(run string) func(time.Duration) {
	p := f.pool()
	if p == nil {
		return func(time.Duration) {}
	}
	return func(used time.Duration) { p.meter.spent.notes(f.Root, run, used) }
}

func timeOf(p *os.ProcessState) time.Duration {
	if p == nil {
		return 0
	}
	return p.UserTime() + p.SystemTime()
}

func divided(uses map[string]cloud.Use, who string) *cloud.Division {
	return &cloud.Division{Here: uses[who], Others: othersOf(uses, who)}
}
