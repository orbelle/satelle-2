//go:build perf

package web_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/realsize"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	loadsOfAPage = 100
	loadsInATurn = 4
	loadsAlone   = 20
	withoutPages = 30 * time.Second
	allowed      = 200 * time.Millisecond
	workedOut    = 120

	betweenEvents  = time.Hour / 1000
	sizeOfOffer    = 3400
	aCall          = 10 * time.Second
	theStateIsMade = 3 * time.Hour

	itemsMadeUp    = 20_000
	openMadeUp     = 104
	eventsMadeUp   = 85_706
	bytesMadeUp    = 180_000_000
	versionsMadeUp = 60
	runsMadeUp     = 50
	eventsOfALife  = 60
	livesToOneFull = 30
)

func textOf(events []ledger.Event) (size int) {
	for _, e := range events {
		text, _ := json.Marshal(e)
		size += len(text)
	}
	return size
}

func versionsOf(t *testing.T) (applied []ledger.Event, runs []ledger.Event) {
	t.Helper()
	with := func(i int) func(*engine.Set) {
		return func(set *engine.Set) {
			set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: fmt.Sprintf("sweep-%d", i), Pass: "swept"}, "swept": {End: true}}}
			set.Schedules = map[string]engine.Schedule{"dust": {Workflow: "sweeping", Every: engine.Duration(1000 * time.Hour), On: engine.OnMachine, Repository: "abbey"}}
		}
	}
	f := &factory{t: t}
	for i := range versionsMadeUp {
		f.kept = lived(t, 10, 0, 3, everyPage, with(i))[:1]
		applied = append(applied, f.kept[0])
	}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	keeper := engine.Actor{Name: engine.Orchestrator, Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	for i := range runsMadeUp {
		on := fmt.Sprintf("host %d", 1000+i)
		_, err := f.book.StartSchedule("dust", on, []string{on}, func() (string, error) { return fmt.Sprintf("tsk_%08x", i), nil }, keeper)
		f.must(err)
		f.answer(engine.Passed, "", machine)
		f.next()
	}
	return applied, f.kept[1:]
}

func withdrawn(t *testing.T, reason int) []ledger.Event {
	t.Helper()
	f := &factory{t: t, kept: lived(t, 0, 0, 3, everyPage)[:1]}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	f.must(f.book.Create("sto_1", engine.Created{Title: "The title of a story that is withdrawn", Text: strings.Repeat("The text of a story. ", 70), Revision: engine.Revision{ID: "rev"}}, patron))
	f.must(f.book.Move("sto_1", "binned", "", strings.Repeat("It is not to be built. ", 1+reason/23), patron))
	return f.kept
}

func madeUp(t *testing.T) []ledger.Event {
	t.Helper()
	const stories, day = itemsMadeUp - runsMadeUp, 24 * time.Hour
	applied, runs := versionsOf(t)
	ended := time.Now().Add(-7 * day)
	of := func(reason int) (events []ledger.Event) {
		var open, past [][]ledger.Event
		for end := range 4 {
			life := lived(t, eventsOfALife, reason, end, everyPage)
			open, past = append(open, life), append(past, over(t, life, end%2 == 1))
		}
		brief := withdrawn(t, reason)
		first := open[0][0].Subject
		left := eventsMadeUp - len(applied) - len(runs)
		isOpen := func(i int) bool { return i*openMadeUp/stories != (i+1)*openMadeUp/stories }
		life := func(i int) []ledger.Event {
			if isOpen(i) {
				return open[i%4][1:]
			}
			if i%livesToOneFull == 0 {
				return past[i/livesToOneFull%4][1:]
			}
			return brief[1:]
		}
		for i := range stories {
			left -= len(life(i))
		}
		if left < 0 {
			t.Fatalf("the lives hold %d events too many", -left)
		}
		begins := ended.Add(-day * stories / endedDaily)
		add := func(e ledger.Event, at time.Time) {
			e.At = at.UTC().Format(time.RFC3339Nano)
			events = ledger.Append(events, e)
		}
		version := -1
		for i := range stories {
			from := begins.Add(day * time.Duration(i) / endedDaily)
			if v := i * versionsMadeUp / stories; v != version {
				version = v
				add(applied[v], from)
			}
			more := 0
			if isOpen(i) {
				nth := i * openMadeUp / stories
				more = left*(nth+1)/openMadeUp - left*nth/openMadeUp
			}
			all := life(i)
			for n := range len(all) + more {
				e := all[min(n, len(all)-1)]
				e.Subject, e.Evidence = fmt.Sprintf("sto_%08x", i), strings.ReplaceAll(e.Evidence, first, applied[version].Subject)
				add(e, from.Add(day/endedDaily*time.Duration(n)/time.Duration(len(all)+more)))
			}
		}
		for i, e := range runs {
			add(e, ended.Add(time.Duration(i)*time.Minute))
		}
		return events
	}
	const unit, trial = 28, 100
	least := textOf(of(0))
	most := textOf(of(unit * trial))
	return of(unit * int(math.Round(float64(bytesMadeUp-least)*trial/float64(most-least))))
}

type timed struct {
	mu    sync.Mutex
	pages time.Duration
}

type wire struct {
	ofPages bool
	waits   int
	began   time.Time
}

func (r *timed) asked(w *wire, kind byte, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == 0 || kind == 'S' || kind == 'Q' {
		if w.waits == 0 {
			w.began = time.Now()
		}
		w.waits++
	}
	if kind == 0 && bytes.Contains(body, []byte("enable_seqscan")) || (kind == 'P' || kind == 'Q') && bytes.Contains(body, []byte("cloud.sessions")) {
		w.ofPages = true
	}
}

func (r *timed) ready(w *wire) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w.waits--; w.waits == 0 && w.ofPages {
		r.pages += time.Since(w.began)
	}
}

func (r *timed) took() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pages
}

func message(in io.Reader, head []byte) (body []byte, err error) {
	if _, err := io.ReadFull(in, head); err != nil {
		return nil, err
	}
	size := int(binary.BigEndian.Uint32(head[len(head)-4:])) - 4
	if size < 0 || size > 1<<30 {
		return nil, fmt.Errorf("a message of Postgres has %d bytes", size)
	}
	body = make([]byte, size)
	_, err = io.ReadFull(in, body)
	return body, err
}

func (r *timed) carry(server, database net.Conn) {
	w, held := &wire{}, make(chan struct{}, 1)
	var mu sync.Mutex
	var answers []byte
	var over bool
	put := func(part []byte, end bool) {
		mu.Lock()
		answers, over = append(answers, part...), over || end
		mu.Unlock()
		select {
		case held <- struct{}{}:
		default:
		}
	}
	var all sync.WaitGroup
	all.Go(func() {
		defer put(nil, true)
		for {
			head := make([]byte, 5)
			body, err := message(database, head)
			if err != nil {
				return
			}
			if head[0] == 'Z' {
				r.ready(w)
			}
			put(append(head, body...), false)
		}
	})
	all.Go(func() {
		defer server.Close()
		for range held {
			mu.Lock()
			part, end := answers, over
			answers = nil
			mu.Unlock()
			if _, err := server.Write(part); err != nil || end {
				return
			}
		}
	})
	for head := make([]byte, 4); ; head = make([]byte, 5) {
		body, err := message(server, head)
		if err != nil {
			break
		}
		kind := byte(0)
		if len(head) == 5 {
			kind = head[0]
		}
		r.asked(w, kind, body)
		if _, err := database.Write(append(head, body...)); err != nil {
			break
		}
	}
	database.Close()
	all.Wait()
}

func relayed(t *testing.T, database string) (*timed, string) {
	t.Helper()
	u, err := url.Parse(database)
	if err != nil {
		t.Fatal(err)
	}
	to := net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "5432"))
	front, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &timed{}
	var all sync.WaitGroup
	t.Cleanup(all.Wait)
	t.Cleanup(func() { front.Close() })
	all.Go(func() {
		for {
			server, err := front.Accept()
			if err != nil {
				return
			}
			held, err := net.Dial("tcp", to)
			if err != nil {
				server.Close()
				continue
			}
			all.Go(func() { r.carry(server, held) })
		}
	})
	u.Host = front.Addr().String()
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return r, u.String()
}

type crowd struct {
	*large
	server *pinned
	hub    *pinned
	size   int
	atWork int
	each   time.Duration
	makes  func(n int) (ledger.Event, error)
	all    []*station

	mu     sync.Mutex
	lead   *station
	term   uint64
	gives  []cloud.Lease
	given  uint64
	unsent []ledger.Event
	last   ledger.Event

	began                     time.Time
	calls, late, primes, sent atomic.Int64
	inCalls, slowest          atomic.Int64
	firstFault                atomic.Value
	stop                      context.CancelFunc
	running                   sync.WaitGroup
}

type station struct {
	client.SignIn
	id     int64
	atWork bool
	leases []cloud.Lease
	last   uint64
	hash   string

	hears   atomic.Bool
	notices chan struct{}
}

func (c *crowd) call(what string, ask func(context.Context) error) error {
	ctx, end := context.WithTimeout(context.WithoutCancel(c.t.Context()), aCall)
	defer end()
	began := time.Now()
	err := ask(ctx)
	took := int64(time.Since(began))
	c.calls.Add(1)
	c.inCalls.Add(took)
	for was := c.slowest.Load(); took > was && !c.slowest.CompareAndSwap(was, took); was = c.slowest.Load() {
	}
	if err != nil && c.late.Add(1) == 1 {
		c.firstFault.Store(fmt.Sprintf("%s, after %s with status %d", what, time.Duration(took).Round(time.Millisecond), client.Status(err)))
	}
	return err
}

func (c *crowd) beat(m *station) (n cloud.Naming, err error) {
	now := time.Now().UTC()
	b := host.Says()
	b.Version = "2.3.0"
	for _, name := range []string{"scribe", "grumbler", "reader"} {
		b.Agents = append(b.Agents, cloud.Agent{Name: name, Program: "quill", Model: "goose", Effort: "high", State: cloud.Working, Checked: now})
	}
	offer := offers.Offer{Items: 3, Type: "linux", MaxStories: 4, Load: &cloud.Load{At: now, Number: 1, Most: 4, Why: "the load is low", Measures: []cloud.Measure{{Name: "processor", Value: 0.3}, {Name: "memory", Value: 0.5}}}}
	has := []string{"agent scribe", "agent grumbler", "agent reader"}
	for size := 300; size < sizeOfOffer; size += len(has[len(has)-1]) + 3 {
		has = append(has, fmt.Sprintf("tool number-%03d", len(has)))
	}
	offer.Has = has
	if b.Offer, err = offers.Write(offer); err != nil {
		return n, err
	}
	for _, l := range m.leases {
		b.Holds = append(b.Holds, cloud.Lease{ID: l.ID})
	}
	c.mu.Lock()
	if c.lead == m {
		b.Term, b.Gives, c.gives = c.term, c.gives, nil
	}
	c.mu.Unlock()
	if err = c.call("a call of a machine", func(ctx context.Context) (err error) {
		n, err = m.Beat(ctx, "north", b)
		return err
	}); err != nil {
		return n, err
	}
	for _, h := range n.Hosts {
		if h.This && m.id == 0 {
			m.id = h.ID
		}
	}
	m.leases = slices.DeleteFunc(slices.Clone(n.Leases), func(l cloud.Lease) bool { return l.Host != m.id })
	c.mu.Lock()
	defer c.mu.Unlock()
	if n.Prime && (c.lead != m || c.term != n.Term) {
		c.lead, c.term = m, n.Term
		c.primes.Add(1)
	} else if n.Prime && b.Term == n.Term {
		c.gives = nil
		for _, w := range c.all {
			if w.atWork && !slices.ContainsFunc(n.Leases, func(l cloud.Lease) bool { return l.Host == w.id }) {
				c.given++
				c.gives = append(c.gives, cloud.Lease{Event: c.given, Host: w.id})
			}
		}
	}
	return n, nil
}

func (c *crowd) joins() {
	c.t.Helper()
	calls := func(m *station) {
		if _, err := c.beat(m); err != nil {
			c.t.Fatalf("a machine is not answered: status %d", client.Status(err))
		}
	}
	working := 0
	for _, m := range c.all {
		if m.atWork {
			working++
		}
	}
	for i := len(c.all); i < c.size; i++ {
		m := &station{SignIn: signedIn(c.t, c.large.server, "", c.browser), atWork: i != 0 && working < c.atWork, notices: make(chan struct{}, 1)}
		if m.atWork {
			working++
		}
		m.Server, m.Hub = c.server.address, c.hub.address
		m.last, m.hash = c.last.Sequence, c.last.Hash
		if _, err := m.Join(c.t.Context(), "north", c.events[0], ""); err != nil {
			c.t.Fatalf("a machine cannot join: status %d", client.Status(err))
		}
		calls(m)
		c.all = append(c.all, m)
	}
	calls(c.lead)
	calls(c.lead)
	held := 0
	for _, m := range c.all {
		calls(m)
		held += len(m.leases)
	}
	if held != c.atWork {
		c.t.Fatalf("%d machines hold work, and not %d", held, c.atWork)
	}
}

func (c *crowd) callsOn() {
	c.t.Helper()
	ctx, stop := context.WithCancel(c.t.Context())
	c.stop, c.began = stop, time.Now()
	for _, n := range []*atomic.Int64{&c.calls, &c.inCalls, &c.slowest, &c.late, &c.primes, &c.sent} {
		n.Store(0)
	}
	c.t.Cleanup(c.ends)
	rest := func(d time.Duration) bool {
		select {
		case <-time.After(d):
			return ctx.Err() == nil
		case <-ctx.Done():
			return false
		}
	}
	for i, m := range c.all {
		c.running.Go(func() {
			for ok, pause := true, 2*time.Second; ok; ok, pause = rest(pause), min(2*pause, time.Minute) {
				m.Listen(ctx, "north", func() { m.hears.Store(true) }, func() {
					select {
					case m.notices <- struct{}{}:
					default:
					}
				})
				m.hears.Store(false)
			}
		})
		waits := func(d time.Duration) bool {
			select {
			case <-time.After(d):
			case <-m.notices:
			case <-ctx.Done():
			}
			return ctx.Err() == nil
		}
		c.running.Go(func() {
			for ok := rest(time.Duration(i) * time.Second / time.Duration(c.size)); ok; {
				asked := time.Now()
				n, err := c.beat(m)
				if err != nil {
					ok = waits(time.Until(asked.Add(host.Rests(cloud.LeaseLife, false))))
					continue
				}
				if !n.Prime && n.Head.Sequence > m.last {
					var more []ledger.Event
					if c.call("the new events for a machine", func(ctx context.Context) (err error) {
						more, err = host.Fetched(ctx, m.SignIn, "north", m.last, m.hash)
						return err
					}) == nil && len(more) != 0 {
						m.last, m.hash = ledger.Head(more)
					}
				}
				ok = waits(time.Until(asked.Add(host.Rests(time.Duration(n.Milliseconds)*time.Millisecond, !m.hears.Load() && (n.Prime || m.atWork)))))
			}
		})
	}
	c.running.Go(func() {
		made := 0
		for rest(time.Until(c.began.Add(time.Duration(made+1) * c.each))) {
			for ; made < int(time.Since(c.began)/c.each); made++ {
				if err := c.adds(made); err != nil {
					c.t.Errorf("a new event cannot be made: %v", err)
					return
				}
			}
			c.sends()
		}
	})
}

func describes(open []*engine.Item) func(n int) (ledger.Event, error) {
	return func(n int) (ledger.Event, error) {
		it := open[n%len(open)]
		evidence, err := json.Marshal(engine.Created{Category: it.Category, Tags: append(slices.Clone(it.Tags), fmt.Sprintf("measured-%d", n))})
		return ledger.Event{Actor: machine.Name, ActorKind: machine.Kind, Operation: engine.OpDescribed, Subject: it.ID, Station: it.Step, Evidence: string(evidence)}, err
	}
}

func (c *crowd) adds(n int) error {
	e, err := c.makes(n)
	if err != nil {
		return err
	}
	e.At = time.Now().UTC().Format(time.RFC3339Nano)
	c.last = ledger.Append([]ledger.Event{c.last}, e)[1]
	c.unsent = append(c.unsent, c.last)
	return nil
}

func (c *crowd) sends() {
	c.mu.Lock()
	m, term := c.lead, c.term
	c.mu.Unlock()
	var head cloud.Head
	if c.call("the prime asks how far the server is", func(ctx context.Context) (err error) {
		head, err = m.Head(ctx, "north")
		return err
	}) != nil {
		return
	}
	came := func() {
		before := len(c.unsent)
		c.unsent = slices.DeleteFunc(c.unsent, func(e ledger.Event) bool { return e.Sequence <= head.Sequence })
		c.sent.Add(int64(before - len(c.unsent)))
	}
	if came(); len(c.unsent) != 0 && c.call("new events of the prime", func(ctx context.Context) (err error) {
		head, err = m.Send(ctx, "north", term, c.unsent)
		return err
	}) == nil {
		came()
	}
}

func (c *crowd) ends() {
	c.stop()
	c.running.Wait()
}

type used struct {
	lasted, processor, held, database time.Duration
}

func (c *crowd) used(r *timed) used {
	return used{time.Since(c.began), c.server.used(), c.server.waited(), r.took()}
}

func (u used) since(was used) used {
	return used{u.lasted - was.lasted, u.processor - was.processor, u.held - was.held, u.database - was.database}
}

func (u used) and(o used) used {
	return used{u.lasted + o.lasted, u.processor + o.processor, u.held + o.held, u.database + o.database}
}

func (u used) share(of time.Duration) float64 { return 100 * of.Seconds() / u.lasted.Seconds() }

type measured struct {
	name, path, route      string
	sections               string
	status, late           int
	statements, rows, wait float64
	visits, looks          float64
	bytes                  []int
	took                   []time.Duration
	used                   used
	processor              time.Duration
}

func (m *measured) mean() (whole time.Duration) {
	for _, one := range m.took {
		whole += one
	}
	return whole / time.Duration(len(m.took))
}

func (m *measured) database(quiet used) time.Duration {
	return time.Duration((float64(m.used.database) - float64(quiet.database)*m.used.lasted.Seconds()/quiet.lasted.Seconds()) / float64(len(m.took)+m.late))
}

func (c *crowd) opens(m *measured) (status, size int, took time.Duration, read bool) {
	c.t.Helper()
	r, err := http.NewRequestWithContext(c.t.Context(), http.MethodGet, c.server.address+m.path, nil)
	if err != nil {
		c.t.Fatal("a page cannot be asked for")
	}
	if m.sections != "" {
		r.Header.Set("Satelle-Sections", m.sections)
	}
	r.AddCookie(c.browser.Cookie(c.large.server, "satelle-session"))
	began := time.Now()
	answer, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return 0, 0, 0, false
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return 0, 0, 0, false
	}
	return answer.StatusCode, len(body), time.Since(began), !bytes.Contains(body, []byte(isRead))
}

func (c *crowd) works(r *timed, m *measured) {
	c.t.Helper()
	before := c.used(r)
	for range loadsAlone {
		c.opens(m)
	}
	m.processor = c.used(r).since(before).processor / loadsAlone
}

func (c *crowd) metrics() string {
	c.t.Helper()
	answer, err := http.Get(c.server.metrics + "/metrics")
	if err != nil {
		c.t.Fatal(err)
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(text)
}

func (c *crowd) measure(r *timed, m *measured) {
	c.t.Helper()
	load := func() {
		status, size, took, whole := c.opens(m)
		switch {
		case status == 0 || status >= http.StatusInternalServerError:
			m.late++
		case !whole || status != http.StatusOK && (!strings.HasPrefix(m.name, "process") || status != http.StatusNotFound):
			c.t.Fatalf("%s is answered with status %d, and the ledger is read: %v", m.name, status, whole)
		default:
			m.status, m.bytes, m.took = status, append(m.bytes, size), append(m.took, took)
		}
	}
	figures := func(least float64) (count, statements, rows, seconds float64) {
		for {
			text := c.metrics()
			of := func(name string) float64 { return metricIn(c.t, text, name, m.route) }
			if count = of("satelle_request_seconds_count"); count >= least {
				return count, of("satelle_database_statements_total"), of("satelle_database_rows_total"), of("satelle_database_seconds_total")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	beside := func() (visits, looks float64) {
		text := c.metrics()
		return metricIn(c.t, text, "satelle_database_statements_total", "visit"), metricIn(c.t, text, "satelle_database_statements_total", "look")
	}
	count, statements, rows, seconds := figures(1)
	visits, looks := beside()
	before := c.used(r)
	for range loadsInATurn {
		load()
	}
	m.used = m.used.and(c.used(r).since(before))
	_, statementsNow, rowsNow, secondsNow := figures(count + loadsInATurn)
	m.statements, m.rows, m.wait = m.statements+statementsNow-statements, m.rows+rowsNow-rows, m.wait+secondsNow-seconds
	visitsNow, looksNow := beside()
	m.visits, m.looks = m.visits+visitsNow-visits, m.looks+looksNow-looks
}

func (m *measured) measuredWhole() bool { return len(m.took) >= loadsOfAPage || m.late >= loadsOfAPage }

func (m *measured) sums() {
	loads := float64(len(m.took) + m.late)
	m.wait = 1000 * m.wait / max(1, m.statements)
	m.statements, m.rows, m.visits = m.statements/loads, m.rows/loads, m.visits/loads
	slices.Sort(m.bytes)
	slices.Sort(m.took)
}

type ofSize struct {
	machines, atWork int
	pages            []*measured
	without          used
	lasted           time.Duration
	says             string
}

func ms(d time.Duration) float64 { return 1000 * d.Seconds() }

func (m *measured) most() time.Duration { return m.took[(len(m.took)*95+99)/100-1] }

func line(x, y []float64, at float64) float64 {
	n := float64(len(x))
	var sumX, sumY, sumXY, sumXX float64
	for i := range x {
		sumX, sumY, sumXY, sumXX = sumX+x[i], sumY+y[i], sumXY+x[i]*y[i], sumXX+x[i]*x[i]
	}
	slope := (n*sumXY - sumX*sumY) / (n*sumXX - sumX*sumX)
	return (sumY-slope*sumX)/n + slope*at
}

func (c *crowd) comesInParts(path string) bool {
	c.t.Helper()
	r, err := http.NewRequestWithContext(c.t.Context(), http.MethodGet, c.server.address+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	r.AddCookie(c.browser.Cookie(c.large.server, "satelle-session"))
	body, whole := realsize.Shown(c.t.Context(), r)
	if !whole {
		c.t.Fatal("the first page is not answered")
	}
	return strings.Contains(body, "data-loading")
}

func (c *crowd) said(r *ofSize) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%d machines, %d of them at work, made %d calls in %s. A call took %s on average and %s at most.", r.machines, r.atWork, c.calls.Load(), r.lasted.Round(time.Second),
		time.Duration(c.inCalls.Load()/max(1, c.calls.Load())).Round(time.Millisecond), time.Duration(c.slowest.Load()).Round(time.Millisecond))
	if n := c.late.Load(); n != 0 {
		fmt.Fprintf(&out, " %d calls had no answer, the first was %s.", n, c.firstFault.Load())
	}
	fmt.Fprintf(&out, " The prime changed %d times. Of %d new events %d came in.", c.primes.Load(), int(r.lasted/betweenEvents), c.sent.Load())
	return out.String()
}

func (r *ofSize) writes(out *strings.Builder) {
	fmt.Fprintf(out, "\n%s\nWithout a page the server ran on the processor for %.2f%% of the time, was held back by its share for %.0f%%, and the database worked for its pages for %.2f%%.\n\n",
		r.says, r.without.share(r.without.processor), r.without.share(r.without.held), r.without.share(r.without.database))
	fmt.Fprintln(out, "| Page | Status | No answer | Statements | Rows | Bytes | Median ms | 95th percentile ms | Mean ms | Database ms | Processor ms | Waiting ms | A statement, as the server sees it, ms |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	var whole, ofDatabase, ofProcessor time.Duration
	var loading used
	looks := 0.0
	for _, m := range r.pages {
		loading, looks = loading.and(m.used), looks+m.looks
		if len(m.took) == 0 {
			fmt.Fprintf(out, "| %s | | %d |\n", m.name, m.late)
			continue
		}
		database := m.database(r.without)
		whole, ofDatabase, ofProcessor = whole+m.mean(), ofDatabase+database, ofProcessor+m.processor
		fmt.Fprintf(out, "| %s | %d | %d | %.0f | %.0f | %d | %.0f | %.0f | %.0f | %.0f | %.0f | %.0f | %.1f |\n", m.name, m.status, m.late, m.statements+m.visits, m.rows, m.bytes[len(m.bytes)/2],
			ms(m.took[len(m.took)/2]), ms(m.most()), ms(m.mean()), ms(database), ms(m.processor), ms(m.mean()-database-m.processor), m.wait)
	}
	percent := func(d time.Duration) float64 { return 100 * d.Seconds() / max(whole.Seconds(), 1e-9) }
	fmt.Fprintf(out, "\nOf the time of all pages together the database took %.0f%%, the processor %.0f%%, and waiting for either %.0f%%.\n", percent(ofDatabase), percent(ofProcessor), percent(whole-ofDatabase-ofProcessor))
	fmt.Fprintf(out, "While the pages were loaded the server ran on the processor for %.2f%% of the time, and was held back by its share for %.0f%%.\n", loading.share(loading.processor), loading.share(loading.held))
	fmt.Fprintf(out, "The looks at the factory, which go by the time and not by the loads, took %.0f statements in that time.\n", looks)
}

func TestThePagesOfAFactoryAreMeasuredUnderTheCallsOfItsMachines(t *testing.T) {
	path, folder, chosen := os.Getenv("MEASURED_LEDGER"), os.Getenv("MEASURED_SERVER"), os.Getenv("PAGES")
	var sizes []int
	for _, n := range strings.Split(cmp.Or(os.Getenv("MACHINES"), "40,100"), ",") {
		size, err := strconv.Atoi(n)
		if err != nil || size < 2 || len(sizes) != 0 && size <= sizes[len(sizes)-1] {
			t.Fatalf("MACHINES holds rising numbers of at least 2 machines, and not %q", n)
		}
		sizes = append(sizes, size)
	}
	if len(sizes) < 2 {
		t.Fatal("what holds for more machines is worked out from at least two numbers in MACHINES")
	}
	quota := cmp.Or(os.Getenv("SHARE"), realsize.Share)
	var events []ledger.Event
	if path != "" {
		var err error
		if events, err = host.ReadCopy(path); err != nil {
			t.Fatalf("the copy of the ledger cannot be read: %v", err)
		}
	} else {
		events = madeUp(t)
	}
	if len(events) == 0 {
		t.Fatal("the ledger holds no event")
	}
	_, state, err := engine.Fold(events)
	if err != nil && path != "" {
		t.Fatal("the copy is not the whole ledger of a factory that this program can read")
	} else if err != nil {
		t.Fatal(err)
	}
	about := map[string]int{}
	for _, e := range events {
		about[e.Subject]++
	}
	var open []*engine.Item
	var longest [2]*engine.Item
	for _, it := range state.Items {
		if !it.Ended {
			open = append(open, it)
		}
		if of := &longest[map[bool]int{true: 1}[it.Ended]]; it.Run == nil && (*of == nil || about[it.ID] > about[(*of).ID]) {
			*of = it
		}
	}
	if longest[0] == nil || longest[1] == nil {
		t.Fatal("the ledger needs an open and an ended story")
	}
	slices.SortFunc(open, func(a, b *engine.Item) int { return strings.Compare(a.ID, b.ID) })
	size := textOf(events)
	if path == "" && (len(state.Items) != itemsMadeUp || len(open) != openMadeUp || len(events) != eventsMadeUp || math.Abs(float64(size-bytesMadeUp)) > bytesMadeUp/100) {
		t.Fatalf("the made-up ledger has %d items, %d of them open, and %d events with %d bytes", len(state.Items), len(open), len(events), size)
	}

	if folder == "" {
		folder = program(t)
	}
	l := placed(t, events)
	l.Stop()
	between, database := relayed(t, l.Database.Server)
	atHub, processors := testutil.Hold(t), fmt.Sprintf("0-%d", min(runtime.NumCPU(), realsize.Processors)-1)
	hub := &pinned{t: t, name: cloud.HubName, quiet: true}
	hub.starts(folder, processors, "SATELLE_HUB_BASE_URL="+atHub.URL, "SATELLE_HUB_DATABASE_URL="+l.Hub)
	hub.awaits()
	atHub.PassTo(strings.TrimPrefix(hub.address, "http://"))
	server := &pinned{t: t, name: cloud.ServerName, quiet: true}
	c := &crowd{large: l, server: server, hub: hub, each: betweenEvents, makes: describes(open), last: events[len(events)-1]}
	c.server.begins(folder, processors, append(l.settings(database), "SATELLE_SERVER_HUB_URL="+atHub.URL, "SATELLE_SERVER_HUB_LOGIN="+l.HubRole, "SATELLE_SERVER_HUB_PASSWORD="+cloudtest.Password,
		fmt.Sprintf("GOMAXPROCS=%d", realsize.Processors))...)
	from := time.Now()
	for end := from.Add(theStateIsMade); !l.reached(c.last.Sequence); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the server has not read the ledger within %s", theStateIsMade)
		}
	}
	cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
	t.Logf("the server has read the ledger in %s", time.Since(from).Round(time.Second))

	const home, route = "/f/north/", "GET /f/{factory}/"
	pages := []measured{{name: "the first page", path: home, route: route + "{$}"}}
	for _, name := range []string{"needs", "inbox", "process", "machines", "agents", "epics", "performance", "workflows", "tasks", "status", "stories"} {
		pages = append(pages, measured{name: name, path: home + name, route: route + name})
	}
	pages = append(pages, measured{name: "an open story", path: home + "stories/" + longest[0].ID, route: route + "stories/{item}"},
		measured{name: "an ended story", path: home + "stories/" + longest[1].ID, route: route + "stories/{item}"})
	if chosen != "" {
		pages = slices.DeleteFunc(pages, func(m measured) bool { return !slices.Contains(strings.Split(chosen, ","), m.name) })
	}
	if len(pages) == 0 {
		t.Fatal("PAGES names no page of the table")
	}
	if c.comesInParts(pages[0].path) {
		var parts []measured
		for _, m := range pages {
			content := m
			content.name, content.sections = m.name+", its content", "content,menu"
			parts = append(parts, m, content)
		}
		menu := pages[0]
		menu.name, menu.sections = "the menu", "menu"
		pages = append(parts, menu)
	}

	var runs []*ofSize
	for _, size := range sizes {
		c.size, c.atWork = size, size/2
		c.joins()
		c.server.share(quota)
		c.callsOn()
		r := &ofSize{machines: size, atWork: c.atWork}
		for _, m := range pages {
			r.pages = append(r.pages, &m)
			c.opens(&m)
		}
		before := c.used(between)
		time.Sleep(withoutPages)
		r.without = c.used(between).since(before)
		for turn := 1; slices.ContainsFunc(r.pages, func(m *measured) bool { return !m.measuredWhole() }); turn++ {
			for _, m := range r.pages {
				if !m.measuredWhole() {
					c.measure(between, m)
				}
			}
			t.Logf("with %d machines turn %d is measured, %s after they began to call", size, turn, time.Since(c.began).Round(time.Second))
		}
		for _, m := range r.pages {
			m.sums()
		}
		r.lasted = time.Since(c.began)
		c.ends()
		c.server.share("100%")
		r.says = c.said(r)
		runs = append(runs, r)
	}
	for i, m := range runs[0].pages {
		c.works(between, m)
		for _, r := range runs {
			r.pages[i].processor = m.processor
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "%d items, %d of them open, and %d events with %.0f MB; %s of a processor, on %d processors.\n", len(state.Items), len(open), len(events), float64(size)/1e6, quota, realsize.Processors)
	for _, r := range runs {
		r.writes(&out)
	}
	fmt.Fprintf(&out, "\n| 95th percentile ms |")
	for _, r := range runs {
		fmt.Fprintf(&out, " %d machines |", r.machines)
	}
	fmt.Fprintf(&out, " %d machines, worked out |\n|%s\n", workedOut, strings.Repeat("---|", len(runs)+2))
	for i, m := range runs[0].pages {
		fmt.Fprintf(&out, "| %s |", m.name)
		var at, took []float64
		for _, r := range runs {
			of := r.pages[i]
			if len(of.took) < loadsOfAPage {
				t.Errorf("with %d machines only %d loads of %s are answered", r.machines, len(of.took), of.name)
				fmt.Fprint(&out, " |")
				continue
			}
			at, took = append(at, float64(r.machines)), append(took, ms(of.most()))
			if fmt.Fprintf(&out, " %.0f |", ms(of.most())); of.most() > allowed {
				t.Errorf("with %d machines %s takes %.0f ms, and may take %.0f", r.machines, of.name, ms(of.most()), ms(allowed))
			}
			if all := of.statements + of.visits; all == 0 || all > 10 {
				t.Errorf("%s takes %.1f statements with the visit, and may take 10", of.name, all)
			}
		}
		if len(at) < 2 {
			fmt.Fprintln(&out, " |")
			continue
		}
		then := max(line(at, took, workedOut), took[len(took)-1])
		if fmt.Fprintf(&out, " %.0f |\n", then); then > ms(allowed) {
			t.Errorf("with %d machines %s would take %.0f ms, and may take %.0f", workedOut, m.name, then, ms(allowed))
		}
	}
	for id := range state.Items {
		if strings.Contains(out.String(), id) {
			t.Fatal("the result names an item of the ledger, and is not shown")
		}
	}
	t.Log("\n" + out.String())
}
