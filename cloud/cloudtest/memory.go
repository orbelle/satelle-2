package cloudtest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	quietFor  = 5 * time.Minute
	forgotten = 10 * time.Minute
	unheard   = time.Minute
	keptFor   = 30 * 24 * time.Hour
	looksEach = 250 * time.Millisecond
	pageOf    = 500
	maker     = 1
)

var (
	errOtherUse  = cloud.Refuse(http.StatusConflict, "this ID was used for something else, and nothing was sent")
	errNoCommand = cloud.Refuse(http.StatusNotFound, "this machine has no command with this ID, or it ran out")
	errNotHeld   = cloud.Refuse(http.StatusNotImplemented, "the server in memory does not answer this")
)

type Memory struct {
	Now func() time.Time

	mu       sync.Mutex
	accounts []string
	signed   []signing
	crew     []staff.Member
	roles    map[string][]string
	people   map[string][]string
	name     string
	hosts    map[int64]*seat
	term     uint64
	prime    int64
	until    time.Time
	served   time.Time
	running  engine.Running
	events   []ledger.Event
	wrote    []int64
	leases   []*lent
	given    int64
	orders   []*asked
}

type signing struct {
	token, machine, as string
	account            int64
	works              bool
}

type seat struct {
	id                       int64
	seen, serves, lost       time.Time
	grace                    time.Time
	does                     string
	handed, chosen, commands bool
	gave, despite            bool
	freed                    time.Time
	beat                     cloud.Beat
}

type lent struct {
	cloud.Lease
	until time.Time
}

type asked struct {
	id                string
	until             time.Time
	order             cloud.Order
	command           *cloud.Command
	answer            *cloud.Answer
	handed, withdrawn bool
}

type hearing struct {
	m     *Memory
	host  int64
	told  chan struct{}
	known map[string]bool
	over  chan struct{}
	ends  func()
}

func NewMemory(principal string) *Memory {
	return &Memory{Now: time.Now, accounts: []string{principal}, hosts: map[int64]*seat{}}
}

func (m *Memory) Handler() http.Handler {
	return machine.Over(&service.Service{Report: service.NewReport(cloud.HubName), Log: log.New(io.Discard, "", 0)}, m, nil)
}

func (m *Memory) account(principal string) int64 {
	if !slices.Contains(m.accounts, principal) {
		m.accounts = append(m.accounts, principal)
	}
	return int64(slices.Index(m.accounts, principal) + 1)
}

func (m *Memory) SignIn(principal, machine, as string) (token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	token = store.Secret()
	m.signed = append(m.signed, signing{token: token, machine: machine, as: as, account: m.account(principal)})
	return token
}

func (m *Memory) Gives(host int64, name, role string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crew = append(m.crew, staff.Member{Name: m.accounts[maker-1], Role: "admin"}, staff.Member{Name: name, Role: role})
	m.signed[host-1].account = m.account(name)
}

func (m *Memory) Role(name, role string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crew[slices.IndexFunc(m.crew, func(of staff.Member) bool { return of.Name == name })].Role = role
}

func (m *Memory) Does(host int64, duty string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hosts[host].does = duty
}

func (m *Memory) LeadEnds(at func(now, until time.Time) time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.until = at(m.Now(), m.until)
}

func (m *Memory) OrdersEnd(at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.orders {
		o.until = at
	}
}

func (m *Memory) Silent(d time.Duration, hosts ...int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range hosts {
		h := m.hosts[int64(id)]
		h.seen, h.serves = h.seen.Add(-d), h.serves.Add(-d)
	}
	for _, l := range m.leases {
		if slices.Contains(hosts, int(l.Host)) {
			l.until = l.until.Add(-d)
		}
	}
}

func (m *Memory) Prime() (host int64, number uint64, until time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prime, m.term, m.until
}

func (m *Memory) LeadEndsBut(host int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if over := m.Now().Add(-time.Minute); m.prime != host && m.until.After(over) {
		m.until = over
	}
}

func (m *Memory) Passes(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.until = m.until.Add(-d)
	for _, h := range m.hosts {
		h.seen, h.serves = h.seen.Add(-d), h.serves.Add(-d)
		if !h.grace.IsZero() {
			h.grace = h.grace.Add(-d)
		}
	}
	for _, l := range m.leases {
		l.until = l.until.Add(-d)
	}
}

func (m *Memory) Leases(host int64) (all []cloud.Lease) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	for _, l := range m.leases {
		if l.Host == host {
			lease := l.Lease
			lease.Milliseconds = l.until.Sub(now).Milliseconds()
			all = append(all, lease)
		}
	}
	return all
}

func (m *Memory) LeasesEnd(hosts ...int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	for _, id := range hosts {
		m.hosts[id].serves = now
	}
	for _, l := range m.leases {
		if slices.Contains(hosts, l.Host) {
			l.until = now
		}
	}
}

func (m *Memory) Lends(host int64, event uint64, turn int, until time.Time, result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.given++
	m.leases = append(m.leases, &lent{Lease: cloud.Lease{ID: m.given, Event: event, Turn: turn, Host: host, Result: result}, until: until})
}

func (m *Memory) Seen(host int64, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hosts[host].seen = at
}

func (m *Memory) Serves(host int64, until time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hosts[host].serves = until
}

func (m *Memory) Spares(host int64, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h := m.hosts[host]; !h.grace.IsZero() {
		h.grace = h.grace.Add(d)
	}
}

func (m *Memory) Renamed(host int64, machine, as string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.signed[host-1].machine, m.signed[host-1].as = machine, as
}

func (m *Memory) OnlyWorks(host int64, machine string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	by := &m.signed[host-1]
	by.machine, by.as, by.works = machine, cloud.ByDevice, true
}

func (m *Memory) Revoked(host int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.signed[host-1].token = store.Secret()
	delete(m.hosts, host)
	m.leases = slices.DeleteFunc(m.leases, func(l *lent) bool { return l.Host == host })
	if m.prime == host {
		m.prime = 0
	}
}

func (m *Memory) Offer(host int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return offertest.Text(m.hosts[host].beat.Offer)
}

func (m *Memory) Offers(host int64, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hosts[host].beat.Offer = offertest.Of(text)
}

func (m *Memory) Wrote(word string) (hosts []int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, e := range m.events {
		if text, _ := json.Marshal(e); strings.Contains(string(text), word) && !slices.Contains(hosts, m.wrote[i]) {
			hosts = append(hosts, m.wrote[i])
		}
	}
	return hosts
}

func (m *Memory) Alters(sequence uint64, operation string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events[sequence-1].Operation = operation
}

func (m *Memory) Answered() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.orders, func(o *asked) bool { return o.answer != nil && !o.withdrawn })
}

func (m *Memory) Texts() (all []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range m.hosts {
		all = append(all, offertest.Text(h.beat.Offer))
	}
	for _, l := range m.leases {
		all = append(all, l.Result)
	}
	for _, e := range m.events {
		text, _ := json.Marshal(e)
		all = append(all, string(text))
	}
	return all
}

func (m *Memory) staff() staff.Staff {
	members := m.crew
	if len(members) == 0 {
		members = []staff.Member{{Name: m.accounts[maker-1]}}
	}
	return staff.Staff{Roles: m.roles, People: m.people, Members: members, Out: map[string]bool{}, Maker: m.accounts[maker-1]}
}

func (m *Memory) rightsOf(account int64) []string {
	name, of := m.accounts[account-1], m.staff()
	if !slices.ContainsFunc(of.Members, func(one staff.Member) bool { return one.Name == name }) {
		return nil
	}
	return of.Rights(name)
}

func (m *Memory) in(who store.Machine, factory string) (rights []string, err error) {
	if m.name == "" || m.name != factory {
		return nil, cloud.ErrNotFound
	}
	if rights = m.rightsOf(who.Account); len(rights) == 0 {
		return nil, cloud.ErrNotFound
	}
	if len(m.crew) == 0 && who.Account == maker {
		rights = staff.Rights()
	}
	if len(dutiesOf(rights)) == 0 {
		return nil, cloud.ErrNotFound
	}
	return rights, nil
}

func dutiesOf(rights []string) []string {
	return slices.DeleteFunc(staff.Duties(), func(duty string) bool { return !slices.Contains(rights, staff.Needs(duty)) })
}

func (m *Memory) dutyOf(who store.Machine, rights []string) string {
	chose := ""
	if h := m.hosts[who.Host]; h != nil {
		chose = h.does
	}
	return staff.Fits(chose, rights)
}

func (m *Memory) head() (head cloud.Head) {
	head.Sequence, head.Hash = ledger.Head(m.events)
	return head
}

func (m *Memory) valid(now time.Time) bool { return m.prime != 0 && m.until.After(now) }

func (m *Memory) spared(now time.Time, all []*serving) bool {
	return m.prime != 0 && !m.valid(now) && (m.hosts[m.prime].grace.After(now) || m.missed(now, all))
}

func (m *Memory) missed(now time.Time, all []*serving) bool {
	if !m.until.Add(unheard-store.Lease).After(now) || m.served.After(m.until) {
		return false
	}
	waits := false
	for _, s := range all {
		switch {
		case s.ID == m.prime:
			waits = s.Leads() && !s.handed
		case s.chosen && !s.held && !s.freed.Add(quietFor).After(m.until.Add(-store.Lease)):
			return false
		}
	}
	return waits
}

func (m *Memory) Who(_ context.Context, token string) (store.Machine, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.signed, func(s signing) bool { return s.token == token })
	if i < 0 {
		return store.Machine{}, cloud.ErrNotFound
	}
	who := store.Machine{Host: int64(i + 1), Account: m.signed[i].account, Makes: true, Works: m.signed[i].works}
	if who.Works {
		who.Only = m.name
	}
	return who, nil
}

func (m *Memory) Check(context.Context, string) (string, cloud.Head, error) {
	return "", cloud.Head{}, errNotHeld
}

func (m *Memory) Ask(context.Context, store.Machine, string, *query.Question) (query.Said, error) {
	return query.Said{}, errNotHeld
}

func (m *Memory) Content(context.Context, store.Machine, string, string) (string, error) {
	return "", errNotHeld
}

func (m *Memory) Join(_ context.Context, who store.Machine, name string, first ledger.Event, does string) (cloud.Head, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if does != "" && staff.Needs(does) == "" {
		return cloud.Head{}, cloud.Refuse(http.StatusBadRequest, "a machine does %s, and not %q", strings.Join(staff.Duties(), ", "), does)
	}
	if first.Sequence != 1 {
		return cloud.Head{}, store.Mismatch("a factory joins with the first event of its ledger")
	}
	made := m.name == "" && who.Account == maker
	if made {
		m.name = name
	}
	rights, err := m.in(who, name)
	if err != nil {
		return cloud.Head{}, err
	}
	if may := staff.Fits(does, rights); does != "" && may != does {
		return cloud.Head{}, cloud.Refuse(http.StatusForbidden, "%s needs the right %s, which %s has not got in this factory. This machine may do %s", does, staff.Needs(does), m.accounts[who.Account-1], strings.Join(dutiesOf(rights), ", "))
	}
	fresh, err := m.fresh([]ledger.Event{first})
	if err != nil {
		if made {
			m.name = ""
		}
		var other store.Mismatch
		if errors.As(err, &other) {
			err = store.Mismatch(fmt.Sprintf("another factory has joined as %s, and its ledger is not this one: %s", name, other))
		}
		return cloud.Head{}, err
	}
	now := m.Now()
	h := m.hosts[who.Host]
	if h == nil {
		h = &seat{id: who.Host, serves: now}
		m.hosts[who.Host] = h
	}
	h.seen, h.chosen, h.handed, h.does = now, h.chosen && !h.handed, false, cmp.Or(does, h.does)
	if len(fresh) != 0 {
		m.names(now, h, false)
		m.add(who.Host, fresh)
		m.prime, m.until = 0, now
	}
	return m.head(), nil
}

func (m *Memory) fresh(events []ledger.Event) ([]ledger.Event, error) {
	if len(events) == 0 || events[0].Sequence == 0 {
		return nil, store.Mismatch("there is no event with a number")
	}
	first, held := events[0].Sequence, uint64(len(m.events))
	if err := ledger.Continue(first-1, events[0].Prev, events); err != nil {
		return nil, store.Mismatch(err.Error())
	}
	if first > held+1 {
		return nil, store.Mismatch(fmt.Sprintf("event %d is next, and not %d", held+1, first))
	}
	known := min(held+1-first, uint64(len(events)))
	at, prev := first-1, events[0].Prev
	if known != 0 {
		at, prev = events[known-1].Sequence, events[known-1].Hash
	}
	switch {
	case at == 0 && prev != "":
		return nil, store.Mismatch("event 1 follows another event")
	case at != 0 && m.events[at-1].Hash != prev:
		return nil, store.Mismatch(fmt.Sprintf("event %d is held with another hash", at))
	}
	return events[known:], nil
}

func (m *Memory) add(host int64, fresh []ledger.Event) {
	m.events = append(m.events, fresh...)
	for _, e := range fresh {
		m.wrote = append(m.wrote, host)
		var said struct {
			Set struct{ Roles, People map[string][]string }
		}
		if e.Operation == staff.Applied && json.Unmarshal([]byte(e.Evidence), &said) == nil {
			m.roles, m.people = said.Set.Roles, said.Set.People
		}
		var set struct{ Changes []engine.RunningChange }
		if (e.Operation == engine.OpRunningTaken || e.Operation == engine.OpRunningSet) && json.Unmarshal([]byte(e.Evidence), &set) == nil {
			m.running = m.running.With(set.Changes, e.Actor, time.Time{}, "")
		}
	}
}

func (m *Memory) Head(_ context.Context, who store.Machine, name string) (cloud.Head, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.in(who, name)
	if err != nil {
		return cloud.Head{}, err
	}
	return m.head(), nil
}

func (m *Memory) Events(_ context.Context, who store.Machine, name string, after uint64) ([]ledger.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return nil, err
	}
	left := m.events[min(after, uint64(len(m.events))):]
	return slices.Clone(left[:min(len(left), pageOf)]), nil
}

func (m *Memory) Add(_ context.Context, who store.Machine, name string, term uint64, events []ledger.Event) (cloud.Head, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rights, err := m.in(who, name)
	if err != nil {
		return cloud.Head{}, err
	}
	if !slices.Contains(rights, staff.Manage) {
		return cloud.Head{}, store.ErrNotPrime
	}
	if term == 0 {
		term = m.beat(who, cloud.Beat{}).Term
	}
	if !m.valid(m.Now()) || m.prime != who.Host || m.term != term {
		return cloud.Head{}, store.ErrNotPrime
	}
	fresh, err := m.fresh(events)
	if err != nil {
		return cloud.Head{}, err
	}
	m.add(who.Host, fresh)
	return m.head(), nil
}

type serving struct {
	cloud.Host
	*seat
	last, silent, held, left bool
	rank                     int
}

func (m *Memory) serving(now time.Time, this int64) (all []*serving) {
	for _, id := range slices.Sorted(maps.Keys(m.hosts)) {
		h, by := m.hosts[id], m.signed[id-1]
		rights := m.rightsOf(by.account)
		s := &serving{seat: h, left: by.works && id != this && h.seen.Before(now.Add(-forgotten)), Host: cloud.Host{ID: id, Machine: by.machine, Signed: by.as, ForWork: by.works, Seen: h.seen, Prime: m.valid(now) && m.prime == id, This: id == this, HandedBack: h.handed,
			Aside: h.beat.Aside, Version: h.beat.Version, Agents: h.beat.Agents, Principal: m.accounts[by.account-1], Gone: h.seen.Before(now.Add(-store.Lease)), Serves: h.serves.After(now),
			Does: staff.Fits(h.does, rights), Manages: slices.Contains(rights, staff.Manage), Attachments: h.beat.AnswerAttachments, Offer: h.beat.Offer}}
		if s.Offer.IsZero() {
			s.Offer = offertest.Of("null")
		}
		if chose := cmp.Or(h.does, staff.Lead); chose != s.Host.Does {
			s.Chose = chose
		}
		s.last = s.LastResort()
		all = append(all, s)
	}
	return all
}

func lastHeard(all []*serving) (heard *serving) {
	for _, s := range all {
		if at := s.SessionHeard(); !at.IsZero() && (heard == nil || at.After(heard.SessionHeard())) {
			heard = s
		}
	}
	return heard
}

func (m *Memory) present(now time.Time, all []*serving) []*serving {
	heard := lastHeard(slices.DeleteFunc(slices.Clone(all), func(s *serving) bool { return !s.left }))
	return slices.DeleteFunc(slices.Clone(all), func(s *serving) bool {
		return s.left && s != heard && !slices.ContainsFunc(m.leases, func(l *lent) bool { return l.Host == s.ID }) &&
			!slices.ContainsFunc(m.orders, func(o *asked) bool {
				return o.command == nil && o.answer == nil && o.until.After(now) && o.order.Host == s.ID
			})
	})
}

func (s *serving) before(o *serving) bool {
	for _, by := range [][2]bool{{o.last, s.last}, {s.rank < o.rank, o.rank < s.rank}, {s.chosen, o.chosen}, {o.silent, s.silent}, {o.handed, s.handed}} {
		if by[0] != by[1] {
			return by[0]
		}
	}
	return s.Signed != cloud.ByDevice && o.Signed == cloud.ByDevice
}

func (m *Memory) names(now time.Time, h *seat, back bool) {
	again := m.valid(now) && m.prime == h.id
	if !again {
		m.term++
		if m.prime != 0 && m.prime != h.id {
			m.hosts[m.prime].lost = now
		}
	}
	m.prime, m.until = h.id, now.Add(store.Lease)
	if again && !back {
		return
	}
	for _, l := range m.leases {
		if l.until.Before(m.until) {
			l.until = m.until
		}
	}
	for _, h := range m.hosts {
		h.grace = time.Time{}
	}
}

func (m *Memory) spare(now time.Time, who int64, grace *int64) {
	var seen time.Time
	for _, h := range m.hosts {
		if h.seen.After(seen) {
			seen = h.seen
		}
	}
	if grace == nil || *grace <= 0 || m.prime == 0 || m.prime == who || now.Sub(seen) <= store.Lease/3 {
		return
	}
	if prime := m.hosts[m.prime]; seen.Before(m.until) || seen.Before(prime.grace) {
		prime.grace = now.Add(time.Duration(*grace) * time.Millisecond)
	}
}

func (m *Memory) choice(now time.Time, all []*serving) {
	i := slices.IndexFunc(all, func(s *serving) bool { return s.chosen })
	if i < 0 {
		return
	}
	if s := all[i]; !s.Leads() || s.handed || !s.Serves && !(m.spared(now, all) && s.ID == m.prime) && !s.returns(now) {
		s.chosen = false
	}
}

func (s *serving) returns(now time.Time) bool {
	recent := now.Add(-store.Lease)
	return (s.gave || s.freshly(now)) && !s.Stopped() && (s.seen.After(recent) || s.lost.After(recent))
}

func (h *seat) freshly(now time.Time) bool { return h.freed.After(now.Add(-quietFor)) }

func (m *Memory) heldBack(h cloud.Host) bool {
	return h.ShortOfMemory() || m.running.TakesNothing(h.Machine)
}

func (s *serving) otherAble(all []*serving) bool {
	return slices.ContainsFunc(all, func(o *serving) bool {
		return o.ID != s.ID && o.Leads() && o.Serves && !o.last && !o.handed && !o.held
	})
}

func (m *Memory) weigh(now time.Time, all []*serving) {
	for _, s := range all {
		back := m.heldBack(s.Host)
		s.held = back && !(s.chosen && s.despite)
		s.despite = s.despite && back
	}
	for _, s := range all {
		other := s.otherAble(all)
		switch {
		case s.gave && !s.held:
			s.gave, s.freed = false, now
		case !s.gave && s.held && (s.freshly(now) || other && s.ID == m.prime && (s.This || !m.valid(now))):
			s.gave = true
		}
		switch {
		case !other:
		case s.held:
			s.rank = 2
		case s.freshly(now):
			s.rank = 1
		}
	}
}

func (m *Memory) Beat(_ context.Context, who store.Machine, name string, b cloud.Beat) (cloud.Naming, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return cloud.Naming{}, err
	}
	return m.beat(who, b), nil
}

func (m *Memory) beat(who store.Machine, b cloud.Beat) (n cloud.Naming) {
	now := m.Now()
	m.spare(now, who.Host, b.Grace)
	h := m.hosts[who.Host]
	if h == nil {
		h = &seat{id: who.Host}
		m.hosts[who.Host] = h
	}
	if m.served = (time.Time{}); m.prime != 0 {
		m.served = m.hosts[m.prime].serves
	}
	h.seen, h.serves, h.beat, h.commands = now, now.Add(store.Lease), b, b.Commands
	if b.Leaves {
		h.serves = now
	}
	if m.prime != 0 && !slices.Contains(m.rightsOf(m.signed[m.prime-1].account), staff.Manage) {
		m.prime, m.until = 0, now
	}
	all := m.serving(now, who.Host)
	mine := m.valid(now) && m.prime == who.Host
	m.choice(now, all)
	n.Others = slices.ContainsFunc(all, func(s *serving) bool { return s.left })
	all = m.present(now, all)
	m.weigh(now, all)
	me := all[slices.IndexFunc(all, func(s *serving) bool { return s.This })]
	for _, s := range all {
		s.silent = s.lost.After(now.Add(-quietFor)) && !(mine && s.This)
	}
	can := func(s *serving) bool { return s.Leads() && s.Serves }
	passed := slices.ContainsFunc(all, func(s *serving) bool {
		return s.ID == m.prime && (s.rank == 2 && !m.missed(now, all) || s.last && slices.ContainsFunc(all, func(s *serving) bool { return can(s) && !s.last }))
	})
	better := slices.ContainsFunc(all, func(s *serving) bool { return !s.left && can(s) && s.before(me) })
	if mine && me.held && !me.last && !me.handed && !me.otherAble(all) {
		better = false
	}
	names := func() {
		m.names(now, h, b.Grace != nil)
		if h.gave || h.freshly(now) {
			h.gave, h.freed = false, time.Time{}
		}
	}
	switch {
	case b.Leaves:
		if m.prime == who.Host {
			m.prime, m.until = 0, now
		}
	case m.spared(now, all) && !passed:
		if m.prime == who.Host {
			if n.Yield = me.rank == 2; n.Yield {
				m.names(now, h, b.Grace != nil)
			} else {
				names()
			}
		}
	case better || !me.Leads():
		n.Yield = mine
	case mine || !m.valid(now):
		names()
	}
	n.Term, n.Head, n.Milliseconds = m.term, m.head(), store.Lease.Milliseconds()
	if n.Prime = m.valid(now) && m.prime == who.Host; n.Prime {
		n.Milliseconds = m.until.Sub(now).Milliseconds()
	}
	n.Hosts = []cloud.Host{}
	takes := map[int64]bool{}
	for _, s := range all {
		if s.left {
			continue
		}
		if s.Prime = m.valid(now) && s.ID == m.prime; b.Duties || s.This || s.TakesAny() && s.Manages {
			n.Hosts, takes[s.ID] = append(n.Hosts, s.Host), !s.TakesNone()
		}
	}
	leads := n.Prime && !n.Yield && b.Term == m.term
	n.Leases = m.lease(now, who.Host, b, leads, takes)
	if leads {
		n.Orders = m.answers(now, b.Answers)
		if b.Commands {
			n.Commands = m.hands(now)
		}
	}
	heard := lastHeard(slices.DeleteFunc(slices.Clone(all), func(s *serving) bool {
		return !s.left && !slices.ContainsFunc(n.Hosts, func(h cloud.Host) bool { return h.ID == s.ID })
	}))
	for _, s := range all {
		if s.left && (s == heard || slices.ContainsFunc(n.Leases, func(l cloud.Lease) bool { return l.Host == s.ID }) || slices.ContainsFunc(n.Orders, func(o cloud.Order) bool { return o.Host == s.ID })) {
			n.Left = append(n.Left, s.Host)
		}
	}
	return n
}

func (m *Memory) lease(now time.Time, host int64, b cloud.Beat, leads bool, takes map[int64]bool) (all []cloud.Lease) {
	for _, l := range m.leases {
		if l.Host != host {
			continue
		}
		if i := slices.IndexFunc(b.Holds, func(held cloud.Lease) bool { return held.ID == l.ID }); i >= 0 {
			l.until, l.Result = now.Add(store.Lease), cmp.Or(l.Result, b.Holds[i].Result)
		} else if b.Leaves {
			l.until = now
		}
	}
	if leads {
		m.leases = slices.DeleteFunc(m.leases, func(l *lent) bool { return slices.Contains(b.Ends, l.ID) })
		for _, g := range b.Gives {
			to := m.hosts[g.Host]
			if to == nil || !takes[g.Host] || slices.ContainsFunc(m.leases, func(l *lent) bool { return l.Event == g.Event && l.Turn == g.Turn }) {
				continue
			}
			m.given++
			l := &lent{Lease: cloud.Lease{ID: m.given, Event: g.Event, Turn: g.Turn, Host: g.Host}, until: now}
			if to.serves.After(now) {
				l.until = now.Add(store.Lease)
			}
			m.leases = append(m.leases, l)
		}
	}
	for _, l := range m.leases {
		if l.Host == host || leads {
			l.Milliseconds = l.until.Sub(now).Milliseconds()
			all = append(all, l.Lease)
		}
	}
	return all
}

func (m *Memory) Hosts(_ context.Context, who store.Machine, name string) ([]cloud.Host, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return nil, err
	}
	return m.listed(who.Host), nil
}

func (m *Memory) listed(this int64) []cloud.Host {
	found := []cloud.Host{}
	for _, s := range m.serving(m.Now(), this) {
		if !s.left {
			found = append(found, s.Host)
		}
	}
	return found
}

func (m *Memory) HandBack(_ context.Context, who store.Machine, name string) ([]cloud.Host, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return nil, err
	}
	now := m.Now()
	h := m.hosts[who.Host]
	if h == nil {
		h = &seat{id: who.Host, serves: now}
		m.hosts[who.Host] = h
	}
	h.seen, h.handed = now, true
	return m.listed(who.Host), nil
}

func (m *Memory) Lead(_ context.Context, who store.Machine, name string, l cloud.Lead) ([]cloud.Host, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rights, err := m.in(who, name)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(rights, staff.Manage) || !m.valid(m.Now()) || m.prime != who.Host || m.term != l.Term {
		return nil, store.ErrNotPrime
	}
	found := m.listed(who.Host)
	called := cloud.NameOf(found, l.Host)
	i := slices.IndexFunc(found, func(h cloud.Host) bool { return h.ID == l.Host })
	switch {
	case i < 0:
		return nil, cloud.Refuse(http.StatusConflict, "%s is not in this factory", called)
	case found[i].LastResort():
		return nil, cloud.Refuse(http.StatusConflict, "%s cannot lead: it was started with the roles %s, and %s is not among them", called, strings.Join(staff.MachineRoles(found[i].CanRun()), ", "), staff.Lead)
	case found[i].HandedBack:
		return nil, cloud.Refuse(http.StatusConflict, "%s handed the role back, and satelle join --as lead, run there, ends that", called)
	case !found[i].Leads():
		return nil, cloud.Refuse(http.StatusConflict, "%s cannot lead: it does %s", called, found[i].DoesNow())
	case !found[i].Serves:
		return nil, cloud.Refuse(http.StatusConflict, "%s does not serve now", called)
	}
	for id, h := range m.hosts {
		if h.chosen || id == l.Host {
			h.chosen, h.despite = id == l.Host, id == l.Host && m.heldBack(found[i])
		}
	}
	m.hosts[l.Host].gave, m.hosts[l.Host].freed = false, time.Time{}
	return found, nil
}

func (m *Memory) runOut(now time.Time) {
	m.orders = slices.DeleteFunc(m.orders, func(o *asked) bool {
		return !o.until.After(now) && (!o.handed || o.answer != nil || !o.until.After(now.Add(-keptFor)))
	})
}

func (m *Memory) asked(id string) *asked {
	if i := slices.IndexFunc(m.orders, func(o *asked) bool { return o.id == id }); i >= 0 {
		return m.orders[i]
	}
	return nil
}

func (m *Memory) Order(_ context.Context, who store.Machine, name string, o cloud.Order) (cloud.Answer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rights, err := m.in(who, name)
	if err != nil {
		return cloud.Answer{}, err
	}
	if m.dutyOf(who, rights) == staff.Watch {
		return cloud.Answer{}, cloud.Refuse(http.StatusForbidden, "this machine only watches the factory, and gives no order")
	}
	now := m.Now()
	m.runOut(now)
	o.Host = who.Host
	held := m.asked(o.ID)
	switch {
	case held == nil:
		m.orders = append(m.orders, &asked{id: o.ID, until: now.Add(store.Lease), order: o})
	case held.command != nil:
		return cloud.Answer{}, errOtherUse
	case held.answer != nil:
		m.orders = slices.DeleteFunc(m.orders, func(o *asked) bool { return o == held })
		return *held.answer, nil
	default:
		held.until = now.Add(store.Lease)
	}
	return cloud.Answer{ID: o.ID}, nil
}

func (m *Memory) commanded(now time.Time, host int64, id string, withdraws bool) (a cloud.Answer, withdrawn bool, err error) {
	o := m.asked(id)
	if o == nil || o.command == nil || o.command.Host != host || !o.until.After(now) {
		return a, false, errNoCommand
	}
	if o.withdrawn = o.withdrawn || withdraws; o.answer == nil {
		o.until = now.Add(store.Lease)
	} else {
		a = *o.answer
	}
	a.ID, a.Handed = id, o.handed
	return a, o.withdrawn, nil
}

func (m *Memory) Command(_ context.Context, who store.Machine, name string, c cloud.Command) (cloud.Answer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rights, err := m.in(who, name)
	if err != nil {
		return cloud.Answer{}, err
	}
	if who.Works {
		return cloud.Answer{}, cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for work, and gives no command")
	}
	if m.dutyOf(who, rights) == staff.Watch {
		return cloud.Answer{}, cloud.Refuse(http.StatusForbidden, "this machine only watches the factory, and gives no command")
	}
	now := m.Now()
	m.runOut(now)
	a, withdrawn, err := m.commanded(now, who.Host, c.ID, false)
	switch {
	case withdrawn:
		return cloud.Answer{}, cloud.Refuse(http.StatusConflict, "this command was withdrawn")
	case err == nil:
		return a, nil
	case !m.valid(now):
		return cloud.Answer{}, cloud.Refuse(http.StatusConflict, "no machine leads now, and the command was not carried out")
	case !m.hosts[m.prime].commands:
		return cloud.Answer{}, cloud.Refuse(http.StatusConflict, "the lead does not carry out commands of other machines: it needs a newer satelle")
	case m.asked(c.ID) != nil:
		return cloud.Answer{}, errOtherUse
	}
	c.Host, c.Account = who.Host, m.accounts[who.Account-1]
	m.orders = append(m.orders, &asked{id: c.ID, until: now.Add(store.Lease), command: &c})
	return cloud.Answer{ID: c.ID}, nil
}

func (m *Memory) Commanded(_ context.Context, who store.Machine, name, id string) (cloud.Answer, error) {
	return m.again(who, name, id, false)
}

func (m *Memory) Withdraw(_ context.Context, who store.Machine, name, id string) (cloud.Answer, error) {
	return m.again(who, name, id, true)
}

func (m *Memory) again(who store.Machine, name, id string, withdraws bool) (cloud.Answer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return cloud.Answer{}, err
	}
	now := m.Now()
	m.runOut(now)
	a, _, err := m.commanded(now, who.Host, id, withdraws)
	return a, err
}

func (m *Memory) answers(now time.Time, answers []cloud.Answer) (open []cloud.Order) {
	for _, a := range answers {
		if o := m.asked(a.ID); o != nil && o.answer == nil {
			a.Refused = strings.ReplaceAll(a.Refused, "\x00", "\uFFFD")
			o.answer = &a
		}
	}
	for _, o := range m.orders {
		if o.command == nil && o.answer == nil && o.until.After(now) {
			open = append(open, o.order)
		}
	}
	return open
}

func (m *Memory) hands(now time.Time) (given []cloud.Command) {
	for _, o := range m.orders {
		if o.command != nil && o.answer == nil && !o.withdrawn && o.until.After(now) {
			o.handed = true
			given = append(given, *o.command)
		}
	}
	return given
}

func (m *Memory) Listen(_ context.Context, _ string, who store.Machine, name string) (machine.Notices, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.in(who, name); err != nil {
		return nil, err
	}
	h := &hearing{m: m, host: who.Host, told: make(chan struct{}, 1), over: make(chan struct{})}
	h.ends = sync.OnceFunc(func() { close(h.over) })
	go h.look()
	return h, nil
}

func (h *hearing) Told() <-chan struct{} { return h.told }

func (h *hearing) Close() { h.ends() }

func (h *hearing) look() {
	for {
		h.tells()
		select {
		case <-h.over:
			return
		case <-time.After(looksEach):
		}
	}
}

func (h *hearing) tells() {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	keys := h.m.newsFor(h.m.Now(), h.host)
	news := slices.ContainsFunc(slices.Collect(maps.Keys(keys)), func(key string) bool { return !h.known[key] })
	ended := slices.ContainsFunc(slices.Collect(maps.Keys(h.known)), func(key string) bool { return strings.HasPrefix(key, "lease ") && !keys[key] })
	if h.known = keys; news || ended {
		select {
		case h.told <- struct{}{}:
		default:
		}
	}
}

func (m *Memory) newsFor(now time.Time, host int64) map[string]bool {
	keys := map[string]bool{fmt.Sprintf("prime %d %d", m.term, m.prime): true}
	for _, l := range m.leases {
		if l.Host == host && l.Event <= uint64(len(m.events)) {
			keys[fmt.Sprintf("lease %d", l.ID)] = true
		}
		if m.prime == host && l.Result != "" {
			keys[fmt.Sprintf("result %d", l.ID)] = true
		}
	}
	if m.prime != host {
		return keys
	}
	can := "can"
	for _, id := range slices.Sorted(maps.Keys(m.hosts)) {
		if h := m.hosts[id]; id != host && h.serves.After(now) {
			can += " " + h.can()
		}
	}
	keys[can] = true
	for _, o := range m.orders {
		if o.answer == nil && !o.withdrawn && o.until.After(now) {
			keys["order "+o.id] = true
		}
	}
	return keys
}

func (h *seat) can() string {
	offer := h.beat.Offer.Said()
	var check offers.Check
	if offer.Check != nil {
		check = *offer.Check
	}
	var passed []string
	for _, p := range check.Parts {
		if p.Passed {
			passed = append(passed, p.Name)
		}
	}
	return fmt.Sprint(h.id, h.does, offer.Items, offer.Full != "", offer.Ends, offer.Has, slices.Sorted(maps.Keys(offer.Lacks)), check.State, passed)
}
