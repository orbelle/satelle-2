package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	WishLasts  = 10 * time.Second
	Untaken    = 30 * time.Second
	standsBack = 5 * time.Minute
	Unspoken   = 30 * time.Second
	startsIn   = 10 * time.Second
	PlacesFile = "places.json"
	OwnFile    = "machine.toml"
)

type Places struct {
	mu       sync.Mutex
	Tell     func(string)
	members  []*sharer
	Gauge    Gauge
	measures []cloud.Measure
	at       time.Time
	File     *OwnLimits
	Fault    string
	known    bool
	before   sharing
	Last     cloud.Load
	given    uint64
	written  string
	Crests   Crests
	fewer    *cloud.Fewer
}

type sharer struct {
	root   string
	since  time.Time
	spoke  bool
	adopts bool
	own    int
	most   int
	full   int
	less   bool
	held   map[string]bool
	begins map[string]int
	wishes map[string]wish
	last   uint64
	could  time.Time
	back   time.Time
	turn   time.Time
	ends   map[string]time.Time
	short  bool
	hold   string
	runs   bool
	began  time.Time
}

type wish struct {
	at  time.Time
	why string
}

type AtHand struct {
	Busy   []string
	Own    int
	Most   int
	Full   int
	Less   bool
	Unread bool
	Ends   map[string]time.Time
	Short  bool
	Hold   string
	Runs   bool
}

type OwnLimits struct {
	Items int
	Load  *Limits
}

type sharing struct {
	Load  cloud.Load
	Fault string `json:",omitempty"`
	Held  map[string][]string
	Waits map[string]map[string]string
	Fewer *cloud.Fewer `json:",omitempty"`
	Runs  []string     `json:",omitempty"`
}

func placesPath() (string, error) {
	dir, err := client.Folder("factories")
	return filepath.Join(dir, PlacesFile), err
}

func ReadSharing() (s sharing, err error) {
	path, err := placesPath()
	if err != nil {
		return s, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

func ReadOwnLimits() (*OwnLimits, error) {
	dir, err := client.Folder("")
	if err != nil {
		return nil, err
	}
	var file struct {
		Items     *int
		Load      *Limits
		RunMemory any `toml:"run_memory"`
	}
	err = Decode(filepath.Join(dir, OwnFile), &file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case file.Items == nil && file.Load == nil && file.RunMemory != nil:
		return nil, nil
	case file.Items == nil || *file.Items < 1:
		return nil, fmt.Errorf("%s: items is missing: how many places this machine has, at least 1", OwnFile)
	}
	l := OwnLimits{Items: *file.Items, Load: file.Load}
	if l.Load != nil {
		if fault := l.Load.fault(); fault != "" {
			return nil, fmt.Errorf("%s: load: %s", OwnFile, fault)
		}
	}
	return &l, nil
}

func (m *sharer) holds(item string) bool { return m.held[item] || m.begins[item] != 0 }

func (m *sharer) places() map[string]bool {
	all := maps.Clone(m.held)
	for item := range m.begins {
		all[item] = true
	}
	return all
}

func (m *sharer) count() int { return len(m.places()) }

func (m *sharer) seats(item string) bool {
	id, _, _ := strings.Cut(item, " ")
	for place := range m.places() {
		if of, _, _ := strings.Cut(place, " "); of == id {
			return true
		}
	}
	return false
}

func (m *sharer) works(now time.Time) bool { return m.runs || now.Sub(m.began) < startsIn }

func (p *Places) Besides(root string, now time.Time) (others Besides) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.beside(root, now)
}

func (p *Places) beside(root string, now time.Time) (others Besides) {
	for _, m := range p.members {
		if m.root != root {
			others.Places += m.count()
			others.Runs = others.Runs || m.works(now)
		}
	}
	return others
}

func (p *Places) Alone(root string, now time.Time, begin func() (bool, error)) (bool, error) {
	p.mu.Lock()
	m := p.member(root)
	if m == nil {
		p.mu.Unlock()
		return begin()
	}
	if p.beside(root, now).Runs {
		p.mu.Unlock()
		return false, nil
	}
	was := m.began
	m.began = now
	p.mu.Unlock()
	began, err := begin()
	if !began {
		p.mu.Lock()
		defer p.mu.Unlock()
		m.began = was
	}
	return began, err
}

func (p *Places) member(root string) *sharer {
	if i := slices.IndexFunc(p.members, func(m *sharer) bool { return m.root == root }); i >= 0 {
		return p.members[i]
	}
	return nil
}

func (p *Places) taken() (n int) {
	for _, m := range p.members {
		if n += m.count(); !m.turn.IsZero() {
			n++
		}
	}
	return n
}

func (p *Places) held() map[Occupied]bool {
	all := map[Occupied]bool{}
	for _, m := range p.members {
		for place := range m.places() {
			all[Occupied{m.root, place}] = true
		}
	}
	return all
}

func (p *Places) Stands(root string) (begun int, settled bool, load *Limits) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.member(root); m != nil {
		begun = m.count()
	}
	if p.File != nil {
		load = p.File.Load
	}
	return begun, p.Gauge.Settled(p.held()), load
}

func (p *Places) Number() (number, most int) {
	if p.File != nil {
		if p.File.Load == nil || p.Gauge.Governor.Number == 0 {
			return p.File.Items, p.File.Items
		}
		return min(p.Gauge.Governor.Number, p.File.Items), p.File.Items
	}
	for _, m := range p.members {
		number, most = max(number, m.own), max(most, m.most)
	}
	return number, most
}

func (p *Places) Crowded(now time.Time) (crowded bool, most int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.File != nil {
		return false, p.File.Items
	}
	number, _ := p.Number()
	return number != 0 && !p.unheard(now) && p.taken() >= number, 0
}

func (p *Places) unheard(now time.Time) bool {
	return slices.ContainsFunc(p.members, func(m *sharer) bool { return !m.spoke && now.Sub(m.since) < Unspoken })
}

func (p *Places) Joins(roots []string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(roots) == 0 {
		return nil
	}
	first, adopts := !p.known, false
	if first {
		left, err := ReadSharing()
		if err != nil {
			left, adopts = sharing{}, true
		}
		p.known, p.before, p.fewer = true, left, left.Fewer.At(now)
	}
	for _, root := range roots {
		m := p.member(root)
		if m == nil {
			m = &sharer{root: root, adopts: adopts, held: map[string]bool{}, begins: map[string]int{}, wishes: map[string]wish{}}
			for _, item := range p.before.Held[root] {
				m.held[item] = true
			}
			p.members = append(p.members, m)
		}
		delete(p.before.Held, root)
		m.since, m.spoke = now, false
	}
	if first {
		p.Looks()
		p.Last = cloud.Load{At: now, Why: p.basis()}
		if p.File != nil && p.File.Load != nil {
			g := Resumed(p.before.Load, now, Bounds{Most: p.File.Items, Holds: p.taken()})
			p.Gauge.Governor = g
			p.Last.Why, p.Last.By = g.Began, g.By
		}
	}
	return p.Keep(now)
}

func (p *Places) Leaves(root string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.member(root) == nil {
		return nil
	}
	p.members = slices.DeleteFunc(p.members, func(m *sharer) bool { return m.root == root })
	return p.Keep(now)
}

func (p *Places) Says(root string, look func() AtHand, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return nil
	}
	w, was := look(), p.taken()
	m.hold, m.runs = w.Hold, w.Runs
	if m.runs {
		m.began = time.Time{}
	}
	if m.adopts {
		for _, item := range w.Busy {
			m.held[item] = true
		}
	} else if !w.Unread {
		maps.DeleteFunc(m.held, func(item string, _ bool) bool { return !slices.Contains(w.Busy, item) })
	}
	if !w.Unread {
		m.own, m.most, m.full, m.less = w.Own, w.Most, w.Full, w.Less
	}
	m.spoke, m.adopts, m.ends, m.short = true, false, w.Ends, w.Short
	for range was - p.taken() {
		p.gives(m, now)
	}
	if g := &p.Gauge.Governor; g.Counted && p.File != nil {
		g.Count(Bounds{Most: p.File.Items, Holds: p.taken()})
		g.Counted = p.unheard(now)
		p.Last.Why = g.Began
	}
	return p.Keep(now)
}

func (m *sharer) before(o *sharer, now time.Time) int {
	rank := func(m *sharer) int {
		switch {
		case now.Before(m.back):
			return 2
		case m.count() != 0 || !m.turn.IsZero():
			return 1
		}
		return 0
	}
	if by := rank(m) - rank(o); by != 0 {
		return by
	}
	return cmp.Compare(m.last, o.last)
}

func (p *Places) unlowered() (number int) {
	number, _ = p.Number()
	if p.File == nil {
		for _, m := range p.members {
			number = max(number, m.full)
		}
	}
	return number
}

func (p *Places) Lowers(root string, less cloud.Fewer, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	less.For = slices.Clone(less.For)
	for i := range less.For {
		less.For[i].Factory = root
	}
	p.fewer = p.fewer.With(&less, now)
	return p.Keep(now)
}

func (p *Places) FewerFor(root string, now time.Time) *cloud.Fewer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seenFrom(root, now)
}

func (p *Places) seenFrom(root string, now time.Time) *cloud.Fewer {
	if p.fewer.At(now) == nil {
		return nil
	}
	less := *p.fewer
	less.For = nil
	for _, one := range p.fewer.For {
		if one.Factory != root {
			one = cloud.Overran{Limit: one.Limit}
		}
		if one.Factory = ""; !slices.Contains(less.For, one) {
			less.For = append(less.For, one)
		}
	}
	return &less
}

func (p *Places) room(line []*sharer, m *sharer, now time.Time) (room int, held bool) {
	if !m.less || p.fewer.At(now) == nil {
		return 0, false
	}
	room = p.fewer.Most - p.taken()
	for _, o := range line {
		if o == m {
			break
		}
		if o.less {
			room--
		}
	}
	return max(0, room), true
}

func (p *Places) heldBack(m *sharer, taken int, now time.Time) bool {
	return m.less && p.fewer.At(now) != nil && taken >= p.fewer.Most
}

func (m *sharer) wants(now time.Time) bool {
	maps.DeleteFunc(m.wishes, func(_ string, w wish) bool { return now.Sub(w.at) > WishLasts })
	return len(m.wishes) != 0
}

func (p *Places) halts(now time.Time) string {
	if p.unheard(now) {
		return "it is not known yet what still runs on this machine"
	}
	return ""
}

func (p *Places) isShort(m *sharer) bool { return m.short || p.Gauge.Short != nil }

func (p *Places) getsNoTurn(m *sharer) bool { return p.isShort(m) || m.hold != "" }

func (p *Places) free() int { return p.unlowered() - p.taken() }

func (p *Places) next(but *sharer, now time.Time, gets func(*sharer) bool) (first *sharer) {
	for _, m := range p.members {
		if m == but || p.getsNoTurn(m) || m.count() != 0 || !m.turn.IsZero() || !m.wants(now) || now.Before(m.back) || !gets(m) {
			continue
		}
		if first == nil || m.before(first, now) < 0 {
			first = m
		}
	}
	return first
}

func (p *Places) gives(but *sharer, now time.Time) {
	if p.halts(now) != "" || p.free() > 0 {
		return
	}
	if m := p.next(but, now, func(m *sharer) bool { return !p.heldBack(m, p.taken(), now) }); m != nil {
		m.turn = now
	}
}

func (p *Places) PassesOn(root, item string, now time.Time, runs func() bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil || m.hold != "" || !m.held[item] || m.begins[item] != 0 || p.halts(now) != "" || runs() {
		return false
	}
	_, free := p.line(now)
	taken := p.taken()
	to := p.next(m, now, func(o *sharer) bool {
		return !p.heldBack(o, taken-1, now) && (free <= 0 || p.heldBack(o, taken, now))
	})
	if to == nil {
		return false
	}
	delete(m.held, item)
	to.turn = now
	p.Keep(now)
	return true
}

func (p *Places) line(now time.Time) (line []*sharer, free int) {
	halts := p.halts(now) != ""
	for _, m := range p.members {
		if halts && !m.turn.IsZero() {
			m.turn = now
		}
		none := p.getsNoTurn(m)
		unused := !none && now.Sub(m.turn) >= Untaken
		if m.turn.IsZero() || m.wants(now) && !unused && !none {
			continue
		}
		if m.turn = (time.Time{}); unused {
			m.back = now.Add(standsBack)
		}
		p.gives(m, now)
	}
	free = p.free()
	for _, m := range p.members {
		if m.wants(now) {
			line = append(line, m)
		} else {
			m.could = time.Time{}
		}
	}
	inOrder(line, now)
	all := line
	line = slices.DeleteFunc(slices.Clone(all), func(m *sharer) bool {
		room, held := p.room(all, m, now)
		if held && room == 0 {
			m.could = time.Time{}
			return true
		}
		return false
	})
	for i, m := range line {
		switch {
		case i >= free || halts:
			m.could = time.Time{}
		case m.could.IsZero():
			m.could = now
		case now.Sub(m.could) >= Untaken:
			m.could, m.back = time.Time{}, now.Add(standsBack)
		}
	}
	inOrder(line, now)
	return line, free
}

func inOrder(line []*sharer, now time.Time) {
	slices.SortStableFunc(line, func(a, b *sharer) int { return a.before(b, now) })
}

func (p *Places) refuses(m *sharer, item string, now time.Time) (why string) {
	if m.holds(item) {
		return ""
	}
	if why := p.holdsBack(m, item); why != "" {
		delete(m.wishes, item)
		return why
	}
	m.wishes[item] = wish{now, m.wishes[item].why}
	defer func() { m.wishes[item] = wish{now, why} }()
	_, why = p.left(m, now)
	return why
}

func (p *Places) holdsBack(m *sharer, item string) string {
	if m.seats(item) || len(p.held()) == 0 {
		return ""
	}
	return m.hold
}

func (p *Places) HeldFrom(root, item, hold string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return ""
	}
	m.hold = hold
	return p.holdsBack(m, item)
}

func (p *Places) left(m *sharer, now time.Time) (more int, why string) {
	line, free := p.line(now)
	if !slices.Contains(line, m) {
		line = append(line, m)
		inOrder(line, now)
	}
	more = max(0, free-slices.Index(line, m))
	if room, held := p.room(line, m, now); held {
		more = min(more, room)
	}
	if !m.turn.IsZero() {
		more++
	}
	halts, others := p.halts(now), len(p.held())-m.count()
	switch {
	case halts != "":
		return 0, halts
	case more == 0 && (free <= 0 || p.heldBack(m, p.taken(), now)):
		why = fmt.Sprintf("the places of this machine are taken: it has %d, this factory holds %d and others hold %d", p.unlowered(), m.count(), others)
		if p.heldBack(m, p.taken(), now) {
			why = p.seenFrom(m.root, now).String()
		}
		if m.count() == 0 && others != 0 {
			why += "; " + p.passing(m, line, now)
		}
		return 0, why
	case more == 0:
		return 0, "the next free place of this machine goes to another factory"
	}
	return more, ""
}

func (p *Places) passing(m *sharer, line []*sharer, now time.Time) string {
	var first time.Time
	endless, kept := false, false
	for _, o := range p.members {
		if o != m && o.hold != "" && o.count() != 0 {
			kept = true
			continue
		}
		for place, end := range o.ends {
			switch {
			case o == m || !o.held[place]:
			case end.IsZero():
				endless = true
			case first.IsZero() || end.Before(first):
				first = end
			}
		}
	}
	says := "another factory holds the place, and "
	switch {
	case p.isShort(m):
		says += "no time can be told, because none passes on to this factory while the machine is short of memory"
	case p.heldBack(m, p.taken()-1, now):
		says += "no time can be told, because more places are held than the machine takes now"
	case m.hold != "" || first.IsZero() && kept:
		says += "no time can be told, because none passes on while the machine is held back"
	case first.IsZero() && endless:
		says += "no time can be told, because each place has a run without a limit"
	case first.IsZero():
		says += "the time is told when its next run has begun"
	case !now.Before(first):
		says += "the next one passes on now: its run is at its limit, and the result is being taken"
	default:
		says += "the next one passes on by " + first.Add(time.Second-1).UTC().Format(time.RFC3339) + " at the latest"
	}
	before := 0
	for _, o := range line[:slices.Index(line, m)] {
		if o.count() == 0 && o.turn.IsZero() {
			before++
		}
	}
	if before == 1 {
		return says + "; 1 other factory gets one before"
	}
	return says + fmt.Sprintf("; %d other factories get theirs before", before)
}

func (p *Places) Wished(root, item string, since time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	return m != nil && !m.wishes[item].at.Before(since)
}

func (p *Places) Shares() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.members) > 1
}

func (p *Places) May(root, item string, now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return ""
	}
	return p.refuses(m, item, now)
}

func (p *Places) Passes(root, item string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.member(root); m != nil {
		delete(m.wishes, item)
	}
}

func (p *Places) Begins(root, item string, now time.Time, begin func() (bool, error)) (bool, error) {
	p.mu.Lock()
	m := p.member(root)
	if m == nil {
		p.mu.Unlock()
		return begin()
	}
	if p.refuses(m, item, now) != "" {
		p.mu.Unlock()
		return false, nil
	}
	had, turn := m.holds(item), m.turn
	if !had {
		m.turn = time.Time{}
	}
	m.begins[item]++
	p.mu.Unlock()
	began, err := begin()
	p.mu.Lock()
	defer p.mu.Unlock()
	if m.begins[item]--; m.begins[item] == 0 {
		delete(m.begins, item)
	}
	if !began {
		if !had {
			m.turn = turn
		}
		return false, err
	}
	m.held[item], m.began = true, now
	delete(m.wishes, item)
	if !had {
		p.given++
		m.last, m.could, m.back = p.given, time.Time{}, time.Time{}
	}
	p.Keep(now)
	return true, err
}

func (p *Places) Could(root string, now time.Time) (more, holds int, why string, joined bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return 0, 0, "", false
	}
	more, why = p.left(m, now)
	return more, m.count(), why, true
}

func (p *Places) Read(now time.Time) (measures []cloud.Measure, quota float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	measures = p.reads(now)
	return measures, p.Gauge.Quota
}

func (p *Places) reads(now time.Time) []cloud.Measure {
	if p.Gauge.At.IsZero() || now.Sub(p.Gauge.At) >= Measuring {
		p.Gauge.At, p.measures = now, p.Gauge.Read()
		p.Gauge.Notes(p.held())
	}
	return p.measures
}

func (p *Places) Looks() {
	file, err := ReadOwnLimits()
	fault := ""
	if err != nil {
		fault = err.Error() + ", and it does not count until it is mended"
	} else {
		p.File = file
	}
	if p.Fault != fault && p.Tell != nil {
		p.Tell(fault)
	}
	p.Fault = fault
}

func (p *Places) basis() string {
	if p.File != nil {
		return "load is not set in " + OwnFile
	}
	return "as many as the factory with the most allows now"
}

func (p *Places) Measure(now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.members) == 0 || !p.at.IsZero() && now.Sub(p.at) < Measuring {
		return nil
	}
	first := p.at.IsZero()
	p.at = now
	p.Looks()
	measures := p.reads(now)
	if first {
		return p.Keep(now)
	}
	if p.File != nil && p.File.Load != nil {
		b := Bounds{Most: p.File.Items, Idle: p.File.Load.Idle(measures), Settled: p.Gauge.Settled(p.held())}
		if !p.unheard(now) {
			b.Begun = p.taken()
		}
		b.Short = p.Gauge.Shortage(now, measures, *p.File.Load)
		p.Last = p.File.Load.Explained(p.Gauge.Governor.Next(now, *p.File.Load, b, measures), p.Gauge.Quota)
	} else {
		p.Gauge.Governor, p.Gauge.Short = Governor{}, nil
		p.Last = cloud.Load{At: now, Measures: measures, Why: p.basis()}
	}
	return p.Keep(now)
}

func (p *Places) Keep(now time.Time) error {
	if len(p.members) != 0 {
		p.line(now)
		p.Last.Number, p.Last.Most = p.Number()
	}
	p.fewer = p.fewer.At(now)
	s := sharing{Load: p.Last, Fault: p.Fault, Held: map[string][]string{}, Waits: map[string]map[string]string{}, Fewer: p.fewer}
	taken := 0
	for _, m := range p.members {
		taken += len(m.held)
		if n := slices.Sorted(maps.Keys(m.held)); len(n) != 0 {
			s.Held[m.root] = n
		}
		if m.works(now) {
			s.Runs = append(s.Runs, m.root)
		}
		for item, w := range m.wishes {
			if w.why == "" {
				continue
			}
			if s.Waits[m.root] == nil {
				s.Waits[m.root] = map[string]string{}
			}
			s.Waits[m.root][item] = w.why
		}
	}
	p.Crests.Rises(taken)
	text, err := json.Marshal(s)
	if err != nil || string(text) == p.written {
		return err
	}
	path, err := placesPath()
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = Replace(path, string(text))
	}
	if err == nil {
		p.written = string(text)
	}
	return err
}

func (f *Factory) Pool() *Places {
	if f.Lent == nil {
		return nil
	}
	return f.Lent.Places
}

func (f *Factory) OwnOffer() Offer {
	load := f.Loaded()
	o := f.Able.Offer(load)
	maps.Copy(o.Lacks, f.commandLacksHere())
	if o.Check = f.CheckNow(); o.Check.State == cloud.CheckRuns || o.Check.State == cloud.CheckFailed {
		o.Items = 0
	}
	p := f.Pool()
	if p == nil {
		return o
	}
	if others := p.Besides(f.Root, time.Now()); others != (Besides{}) {
		o.Others = &others
	}
	if o.Items == 0 {
		return o
	}
	more, holds, why, joined := p.Could(f.Root, time.Now())
	if !joined {
		return o
	}
	if o.Full == "" && holds < o.Items {
		o.Full = why
	}
	o.Items = min(o.Items, max(1, holds+more))
	return o
}
