package host

import (
	"cmp"
	"context"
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
	"github.com/orbelle/satelle/v2/engine"
)

const (
	wishLasts  = 10 * time.Second
	untaken    = 30 * time.Second
	standsBack = 5 * time.Minute
	unspoken   = 30 * time.Second
	startsIn   = 10 * time.Second
	placesFile = "places.json"
	ownFile    = "machine.toml"
)

type places struct {
	mu       sync.Mutex
	tell     func(string)
	members  []*sharer
	gauge    gauge
	measures []cloud.Measure
	at       time.Time
	file     *ownLimits
	fault    string
	known    bool
	before   sharing
	last     cloud.Load
	given    uint64
	written  string
}

type sharer struct {
	root   string
	since  time.Time
	spoke  bool
	adopts bool
	own    int
	most   int
	held   map[string]bool
	begins map[string]int
	wishes map[string]wish
	last   uint64
	could  time.Time
	back   time.Time
	hold   string
	runs   bool
	began  time.Time
}

type wish struct {
	at  time.Time
	why string
}

type atHand struct {
	busy   []string
	own    int
	most   int
	unread bool
	hold   string
	runs   bool
}

type ownLimits struct {
	Items int
	Load  *Limits
}

type sharing struct {
	Load  cloud.Load
	Fault string `json:",omitempty"`
	Held  map[string][]string
	Waits map[string]map[string]string
	Runs  []string `json:",omitempty"`
}

type Shared struct {
	Number int
	Most   int
	Here   int
	Others int
	Why    string
	Fault  string `json:",omitempty"`
}

func (s Shared) String() string {
	text := fmt.Sprintf("places: this machine has %d of at most %d, this factory holds %d and others hold %d: %s", s.Number, s.Most, s.Here, s.Others, s.Why)
	if s.Fault != "" {
		text += "; " + s.Fault
	}
	return text
}

func placesPath() (string, error) {
	dir, err := client.Folder("factories")
	return filepath.Join(dir, placesFile), err
}

func readSharing() (s sharing, err error) {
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

func readOwnLimits() (*ownLimits, error) {
	dir, err := client.Folder("")
	if err != nil {
		return nil, err
	}
	var file struct {
		Items     *int
		Load      *Limits
		RunMemory any `toml:"run_memory"`
	}
	err = decode(filepath.Join(dir, ownFile), &file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case file.Items == nil && file.Load == nil && file.RunMemory != nil:
		return nil, nil
	case file.Items == nil || *file.Items < 1:
		return nil, fmt.Errorf("%s: items is missing: how many places this machine has, at least 1", ownFile)
	}
	l := ownLimits{Items: *file.Items, Load: file.Load}
	if l.Load != nil {
		if fault := l.Load.fault(); fault != "" {
			return nil, fmt.Errorf("%s: load: %s", ownFile, fault)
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

func (p *places) besides(root string, now time.Time) (others besides) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.beside(root, now)
}

func (p *places) beside(root string, now time.Time) (others besides) {
	for _, m := range p.members {
		if m.root != root {
			others.Places += m.count()
			others.Runs = others.Runs || m.works(now)
		}
	}
	return others
}

func (p *places) alone(root string, now time.Time, begin func() (bool, error)) (bool, error) {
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

func (p *places) member(root string) *sharer {
	if i := slices.IndexFunc(p.members, func(m *sharer) bool { return m.root == root }); i >= 0 {
		return p.members[i]
	}
	return nil
}

func (p *places) taken() (n int) {
	for _, m := range p.members {
		n += m.count()
	}
	return n
}

func (p *places) held() map[occupied]bool {
	all := map[occupied]bool{}
	for _, m := range p.members {
		for place := range m.places() {
			all[occupied{m.root, place}] = true
		}
	}
	return all
}

func (p *places) stands(root string) (begun int, settled bool, load *Limits) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.member(root); m != nil {
		begun = m.count()
	}
	if p.file != nil {
		load = p.file.Load
	}
	return begun, p.gauge.settled(p.held()), load
}

func (p *places) number() (number, most int) {
	if p.file != nil {
		if p.file.Load == nil || p.gauge.governor.number == 0 {
			return p.file.Items, p.file.Items
		}
		return min(p.gauge.governor.number, p.file.Items), p.file.Items
	}
	for _, m := range p.members {
		number, most = max(number, m.own), max(most, m.most)
	}
	return number, most
}

func (p *places) crowded(now time.Time) (crowded bool, most int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.file != nil {
		return false, p.file.Items
	}
	number, _ := p.number()
	return number != 0 && !p.unheard(now) && p.taken() >= number, 0
}

func (p *places) unheard(now time.Time) bool {
	return slices.ContainsFunc(p.members, func(m *sharer) bool { return !m.spoke && now.Sub(m.since) < unspoken })
}

func (p *places) joins(roots []string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(roots) == 0 {
		return nil
	}
	first, adopts := !p.known, false
	if first {
		left, err := readSharing()
		if err != nil {
			left, adopts = sharing{}, true
		}
		p.known, p.before = true, left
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
		p.looks()
		p.last = cloud.Load{At: now, Why: p.basis()}
		if p.file != nil && p.file.Load != nil {
			g := resumed(p.before.Load, now, bounds{most: p.file.Items, holds: p.taken()})
			p.gauge.governor = g
			p.last.Why, p.last.By = g.began, g.by
		}
	}
	return p.keep(now)
}

func (p *places) leaves(root string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.member(root) == nil {
		return nil
	}
	p.members = slices.DeleteFunc(p.members, func(m *sharer) bool { return m.root == root })
	return p.keep(now)
}

func (p *places) says(root string, look func() atHand, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return nil
	}
	w := look()
	m.hold, m.runs = w.hold, w.runs
	if m.runs {
		m.began = time.Time{}
	}
	if m.adopts {
		for _, item := range w.busy {
			m.held[item] = true
		}
	} else if !w.unread {
		maps.DeleteFunc(m.held, func(item string, _ bool) bool { return !slices.Contains(w.busy, item) })
	}
	if !w.unread {
		m.own, m.most = w.own, w.most
	}
	m.spoke, m.adopts = true, false
	if g := &p.gauge.governor; g.counted && p.file != nil {
		g.count(bounds{most: p.file.Items, holds: p.taken()})
		g.counted = p.unheard(now)
		p.last.Why = g.began
	}
	return p.keep(now)
}

func (m *sharer) before(o *sharer, now time.Time) int {
	rank := func(m *sharer) int {
		switch {
		case now.Before(m.back):
			return 2
		case m.count() != 0:
			return 1
		}
		return 0
	}
	if by := rank(m) - rank(o); by != 0 {
		return by
	}
	return cmp.Compare(m.last, o.last)
}

func (p *places) line(now time.Time) (line []*sharer, free int) {
	number, _ := p.number()
	free = number - p.taken()
	for _, m := range p.members {
		maps.DeleteFunc(m.wishes, func(_ string, w wish) bool { return now.Sub(w.at) > wishLasts })
		if len(m.wishes) != 0 {
			line = append(line, m)
		} else {
			m.could = time.Time{}
		}
	}
	inOrder(line, now)
	for i, m := range line {
		switch {
		case i >= free || p.unheard(now):
			m.could = time.Time{}
		case m.could.IsZero():
			m.could = now
		case now.Sub(m.could) >= untaken:
			m.could, m.back = time.Time{}, now.Add(standsBack)
		}
	}
	inOrder(line, now)
	return line, free
}

func inOrder(line []*sharer, now time.Time) {
	slices.SortStableFunc(line, func(a, b *sharer) int { return a.before(b, now) })
}

func (p *places) refuses(m *sharer, item string, now time.Time) (why string) {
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

func (p *places) holdsBack(m *sharer, item string) string {
	if m.seats(item) || p.taken() == 0 {
		return ""
	}
	return m.hold
}

func (p *places) heldFrom(root, item, hold string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return ""
	}
	m.hold = hold
	return p.holdsBack(m, item)
}

func (p *places) left(m *sharer, now time.Time) (more int, why string) {
	line, free := p.line(now)
	if !slices.Contains(line, m) {
		line = append(line, m)
		inOrder(line, now)
	}
	more = max(0, free-slices.Index(line, m))
	switch {
	case p.unheard(now):
		return 0, "it is not known yet what still runs on this machine"
	case free <= 0:
		number, _ := p.number()
		return 0, fmt.Sprintf("the places of this machine are taken: it has %d, this factory holds %d and others hold %d", number, m.count(), p.taken()-m.count())
	case more == 0:
		return 0, "the next free place of this machine goes to another factory"
	}
	return more, ""
}

func (p *places) may(root, item string, now time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return ""
	}
	return p.refuses(m, item, now)
}

func (p *places) passes(root, item string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := p.member(root); m != nil {
		delete(m.wishes, item)
	}
}

func (p *places) begins(root, item string, now time.Time, begin func() (bool, error)) (bool, error) {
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
	had := m.holds(item)
	m.begins[item]++
	p.mu.Unlock()
	began, err := begin()
	p.mu.Lock()
	defer p.mu.Unlock()
	if m.begins[item]--; m.begins[item] == 0 {
		delete(m.begins, item)
	}
	if !began {
		return false, err
	}
	m.held[item], m.began = true, now
	delete(m.wishes, item)
	if !had {
		p.given++
		m.last, m.could, m.back = p.given, time.Time{}, time.Time{}
	}
	p.keep(now)
	return true, err
}

func (p *places) could(root string, now time.Time) (more, holds int, why string, joined bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.member(root)
	if m == nil {
		return 0, 0, "", false
	}
	more, why = p.left(m, now)
	return more, m.count(), why, true
}

func (p *places) read(now time.Time) (measures []cloud.Measure, quota float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	measures = p.reads(now)
	return measures, p.gauge.quota
}

func (p *places) reads(now time.Time) []cloud.Measure {
	if p.gauge.at.IsZero() || now.Sub(p.gauge.at) >= measuring {
		p.gauge.at, p.measures = now, p.gauge.read()
		p.gauge.notes(p.held())
	}
	return p.measures
}

func (p *places) looks() {
	file, err := readOwnLimits()
	fault := ""
	if err != nil {
		fault = err.Error() + ", and it does not count until it is mended"
	} else {
		p.file = file
	}
	if p.fault != fault && p.tell != nil {
		p.tell(fault)
	}
	p.fault = fault
}

func (p *places) basis() string {
	if p.file != nil {
		return "load is not set in " + ownFile
	}
	return "as many as the factory with the most allows now"
}

func (p *places) measure(now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.members) == 0 || !p.at.IsZero() && now.Sub(p.at) < measuring {
		return nil
	}
	first := p.at.IsZero()
	p.at = now
	p.looks()
	measures := p.reads(now)
	if first {
		return p.keep(now)
	}
	if p.file != nil && p.file.Load != nil {
		b := bounds{most: p.file.Items, idle: p.file.Load.idle(measures), settled: p.gauge.settled(p.held())}
		if !p.unheard(now) {
			b.begun = p.taken()
		}
		b.short = p.gauge.shortage(now, measures, *p.file.Load)
		p.last = p.file.Load.explained(p.gauge.governor.next(now, *p.file.Load, b, measures), p.gauge.quota)
	} else {
		p.gauge.governor, p.gauge.short = governor{}, nil
		p.last = cloud.Load{At: now, Measures: measures, Why: p.basis()}
	}
	return p.keep(now)
}

func (p *places) keep(now time.Time) error {
	if len(p.members) != 0 {
		p.line(now)
		p.last.Number, p.last.Most = p.number()
	}
	s := sharing{Load: p.last, Fault: p.fault, Held: map[string][]string{}, Waits: map[string]map[string]string{}}
	for _, m := range p.members {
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
	text, err := json.Marshal(s)
	if err != nil || string(text) == p.written {
		return err
	}
	path, err := placesPath()
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = replace(path, string(text))
	}
	if err == nil {
		p.written = string(text)
	}
	return err
}

func (f *Factory) pool() *places {
	if f.lent == nil {
		return nil
	}
	return f.lent.places
}

func (f *Factory) allows(c Config) (number, most int) {
	if f.self().TakesNone() {
		return 0, 0
	}
	number = f.number(c)
	return number, cmp.Or(c.Machine.Most, number)
}

func (f *Factory) speaks(c Config, unread bool, now time.Time) error {
	p := f.pool()
	if p == nil {
		return nil
	}
	w := atHand{unread: unread, hold: saidBack(f.loadAt(cloud.Host{This: true}).Held), runs: f.runsHere()}
	if !unread {
		w.own, w.most = f.allows(c)
	}
	return p.says(f.Root, func() atHand {
		w.busy = slices.Collect(maps.Keys(placesIn(f.busyHere(c))))
		return w
	}, now)
}

func (f *Factory) placeless(c Config, place string) string {
	if p := f.pool(); p != nil {
		now := time.Now()
		if err := f.speaks(c, false, now); err != nil {
			f.tell("the places of this machine are not kept: " + err.Error())
		}
		return p.may(f.Root, place, now)
	}
	if f.holder() != byService {
		return ""
	}
	s, _ := readSharing()
	return s.Waits[f.Root][place]
}

func (f *Factory) getsPlace(ctx context.Context, a engine.Action) (why string, got bool) {
	begin := func() (bool, error) { return ctx.Err() == nil, nil }
	for p := f.pool(); ctx.Err() == nil; wait(ctx, every) {
		if why := f.shortHere(a); why != "" {
			return why, false
		}
		switch place := placeFor(a, f.held()[f.me()][a.Item]); {
		case a.NoPlace:
			if why = f.heldHere(a); why == "" {
				got = f.runsQuick(ctx, a) == ""
			}
			if got && p != nil && f.startsAlone(a) {
				got, _ = p.alone(f.Root, time.Now(), begin)
			}
		case f.mayClear(a):
			got = true
		case p == nil:
			why, got = f.getsSeat(a)
		default:
			if why = p.heldFrom(f.Root, place, saidBack(f.loadAt(cloud.Host{This: true}).Held)); why == "" {
				got, _ = p.begins(f.Root, place, time.Now(), begin)
			}
		}
		if got || why != "" {
			return why, got
		}
	}
	return "", false
}

func (f *Factory) keepPlaces(ctx context.Context, now time.Time) error {
	p := f.pool()
	c, unread := f.Config(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if p == nil {
		if unread == nil {
			f.keepSeats(c)
		}
		return nil
	}
	err := errors.Join(f.speaks(c, unread != nil, now), p.measure(now))
	if _, may := f.role.may(); may || unread != nil || !f.role.many() || f.ends.Load() {
		f.called = false
		return err
	}
	busy := f.busyHere(c)
	said, _ := waits(f.role.known())
	i := slices.IndexFunc(said.Places, func(id string) bool { _, ok := busy[id]; return !ok })
	number, _ := f.allows(c)
	called := i >= 0 && len(placesIn(busy)) < number && p.may(f.Root, said.Places[i], now) == ""
	if called && !f.called {
		f.share.hurry.Store(true)
	}
	f.called = called
	return err
}

func (f *Factory) ownOffer() offer {
	load := f.loaded()
	o := f.able.offer(load)
	maps.Copy(o.Lacks, f.commandLacksHere())
	if o.Check = f.checkNow(); o.Check.State == cloud.CheckRuns || o.Check.State == cloud.CheckFailed {
		o.Items = 0
	}
	p := f.pool()
	if p == nil {
		return o
	}
	if others := p.besides(f.Root, time.Now()); others != (besides{}) {
		o.Others = &others
	}
	if o.Items == 0 {
		return o
	}
	more, holds, why, joined := p.could(f.Root, time.Now())
	if !joined {
		return o
	}
	if o.Full == "" && holds < o.Items {
		o.Full = why
	}
	o.Items = min(o.Items, max(1, holds+more))
	return o
}

func (f *Factory) shared() *Shared {
	if f.holder() != byService {
		return nil
	}
	s, err := readSharing()
	if err != nil || s.Load.Number == 0 {
		return nil
	}
	now := &Shared{Number: s.Load.Number, Most: s.Load.Most, Why: s.Load.Why, Fault: s.Fault}
	for root, items := range s.Held {
		if root == f.Root {
			now.Here = len(items)
		} else {
			now.Others += len(items)
		}
	}
	return now
}
