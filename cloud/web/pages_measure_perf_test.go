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
	"path/filepath"
	"regexp"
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
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	loadsOfAPage  = 100
	loadsAlone    = 20
	clientsInTurn = 3
	withoutPages  = time.Minute

	machinesThatCall = 120
	machinesAtWork   = 60
	betweenEvents    = time.Hour / 1000
	sizeOfOffer      = 3400
	aCall            = 10 * time.Second
	theStateIsMade   = 3 * time.Hour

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
	for i := range c.size {
		m := &station{SignIn: signedIn(c.t, c.large.server, "", c.browser), atWork: i != 0 && i <= c.atWork, notices: make(chan struct{}, 1)}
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
	c.calls.Store(0)
	c.inCalls.Store(0)
	c.slowest.Store(0)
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
	c.t.Helper()
	text, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", c.server.group(), "cpu.stat"))
	if err != nil {
		c.t.Fatal(err)
	}
	of := func(name string) time.Duration {
		m := regexp.MustCompile(`(?m)^` + name + ` (\d+)$`).FindSubmatch(text)
		if m == nil {
			c.t.Fatalf("the control group of the server does not count %s", name)
		}
		n, err := strconv.ParseInt(string(m[1]), 10, 64)
		if err != nil {
			c.t.Fatal(err)
		}
		return time.Duration(n) * time.Microsecond
	}
	return used{time.Since(c.began), of("usage_usec"), of("throttled_usec"), r.took()}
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
	tool                   string
	tokens                 []string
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

func toolOf(name string, arguments map[string]any) string {
	text, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": arguments}})
	return string(text)
}

func (c *crowd) letsIn(m *measured) {
	c.t.Helper()
	if m.tokens = nil; m.tool == "" {
		return
	}
	for range clientsInTurn {
		_, token, _ := granted(c.t, c.large.server, c.browser)
		m.tokens = append(m.tokens, token)
	}
}

func (c *crowd) asks(m *measured) *http.Request {
	c.t.Helper()
	method := http.MethodGet
	if m.tool != "" {
		method = http.MethodPost
	}
	r, err := http.NewRequestWithContext(c.t.Context(), method, c.server.address+m.path, strings.NewReader(m.tool))
	if err != nil {
		c.t.Fatal("a page cannot be asked for")
	}
	if m.tool == "" {
		r.AddCookie(c.browser.Cookie(c.large.server, "satelle-session"))
		return r
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+m.tokens[0])
	m.tokens = append(m.tokens[1:], m.tokens[0])
	return r
}

func (c *crowd) opens(m *measured) (status, size int, took time.Duration, read bool) {
	c.t.Helper()
	r := c.asks(m)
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
	return answer.StatusCode, len(body), time.Since(began), !bytes.Contains(body, []byte(isRead)) && (m.tool == "" || !bytes.Contains(body, []byte(`"isError":true`)))
}

func (c *crowd) works(r *timed, m *measured) {
	c.t.Helper()
	c.letsIn(m)
	before := c.used(r)
	for range loadsAlone {
		if _, _, _, whole := c.opens(m); m.tool != "" && !whole {
			c.t.Fatalf("%s is not answered while no machine calls", m.name)
		}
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
	c.letsIn(m)
	load := func() {
		status, size, took, whole := c.opens(m)
		switch {
		case status == 0 || status >= http.StatusInternalServerError:
			m.late++
		case !whole || status != http.StatusOK && (m.name != "process" || status != http.StatusNotFound):
			c.t.Fatalf("%s is answered with status %d, and whole: %v", m.name, status, whole)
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
	load()
	m.late, m.bytes, m.took = 0, nil, nil
	beside := func() (visits, looks float64) {
		text := c.metrics()
		return metricIn(c.t, text, "satelle_database_statements_total", "visit"), metricIn(c.t, text, "satelle_database_statements_total", "look")
	}
	count, statements, rows, seconds := figures(1)
	visits, looks := beside()
	before := c.used(r)
	for len(m.took) < loadsOfAPage && m.late < loadsOfAPage {
		load()
	}
	m.used = c.used(r).since(before)
	loads := float64(len(m.took) + m.late)
	_, statementsNow, rowsNow, secondsNow := figures(count + loads)
	m.statements, m.rows = (statementsNow-statements)/loads, (rowsNow-rows)/loads
	visitsNow, looksNow := beside()
	m.visits, m.looks = (visitsNow-visits)/loads, looksNow-looks
	m.wait = 1000 * (secondsNow - seconds) / max(1, statementsNow-statements)
	slices.Sort(m.bytes)
	slices.Sort(m.took)
}

func TestThePagesOfAFactoryAreMeasuredUnderTheCallsOfItsMachines(t *testing.T) {
	path, folder, chosen := os.Getenv("MEASURED_LEDGER"), os.Getenv("MEASURED_SERVER"), os.Getenv("PAGES")
	if !scopes() {
		t.Fatal("the pages are measured in a control group of the server, which needs systemd for the user")
	}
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
	for _, id := range state.Order {
		it := state.Items[id]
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
	server := &pinned{t: t, name: cloud.ServerName, quiet: true}
	c := &crowd{large: l, server: server, hub: server, size: machinesThatCall, atWork: machinesAtWork, each: betweenEvents, makes: describes(open), last: events[len(events)-1]}
	c.server.begins(folder, "0", l.settings(database)...)
	from := time.Now()
	for end := from.Add(theStateIsMade); !l.reached(c.last.Sequence); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the server has not read the ledger within %s", theStateIsMade)
		}
	}
	cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
	t.Logf("the server has read the ledger in %s", time.Since(from).Round(time.Second))
	c.joins()
	awake(t, 0)
	c.server.share(share())
	c.callsOn()

	quiet := func() used {
		before := c.used(between)
		time.Sleep(withoutPages)
		return c.used(between).since(before)
	}
	const home, route = "/f/north/", "GET /f/{factory}/"
	pages := []*measured{{name: "the first page", path: home, route: route + "{$}"}}
	for _, name := range []string{"needs", "inbox", "process", "machines", "agents", "epics", "performance", "workflows", "tasks", "status", "stories"} {
		pages = append(pages, &measured{name: name, path: home + name, route: route + name})
	}
	pages = append(pages, &measured{name: "an open story", path: home + "stories/" + longest[0].ID, route: route + "stories/{item}"},
		&measured{name: "an ended story", path: home + "stories/" + longest[1].ID, route: route + "stories/{item}"})
	every := map[string]any{}
	for _, name := range []string{"stories", "actions", "messages", "releases", "runs", "machines", "events"} {
		every[name] = struct{}{}
	}
	var answers []*measured
	for _, one := range []struct {
		name string
		asks map[string]any
	}{
		{"read", map[string]any{"factories": []string{"north"}, "detailed": true, "parts": every}},
		{"overview", map[string]any{"factory": "north"}},
		{"stories", map[string]any{"factory": "north"}},
		{"story", map[string]any{"factory": "north", "story": longest[0].ID}},
		{"releases", map[string]any{"factory": "north"}},
		{"machines", map[string]any{"factory": "north"}},
	} {
		answers = append(answers, &measured{name: strings.ToUpper(one.name[:1]) + one.name[1:], path: "/mcp", route: "/mcp", tool: toolOf(one.name, one.asks)})
	}
	if chosen != "" {
		not := func(m *measured) bool { return !slices.Contains(strings.Split(chosen, ","), m.name) }
		pages, answers = slices.DeleteFunc(pages, not), slices.DeleteFunc(answers, not)
	}
	both := slices.Concat(pages, answers)
	if len(both) == 0 {
		t.Fatal("PAGES names no page and no answer of the tables")
	}
	for _, m := range both {
		c.letsIn(m)
		c.opens(m)
	}
	first := quiet()
	for _, m := range both {
		c.measure(between, m)
		t.Logf("%s is measured, %s after the machines began to call", m.name, time.Since(c.began).Round(time.Second))
	}
	without := first.and(quiet())
	lasted := time.Since(c.began)
	c.ends()
	c.server.share("100%")
	for _, m := range both {
		c.works(between, m)
	}

	var out strings.Builder
	fmt.Fprintf(&out, "%d items, %d of them open, and %d events with %.0f MB; %s of a processor.\n\n", len(state.Items), len(open), len(events), float64(size)/1e6, share())
	fmt.Fprintf(&out, "%d machines, %d of them at work, made %d calls in %s. A call took %s on average and %s at most.", len(c.all), machinesAtWork, c.calls.Load(), lasted.Round(time.Second),
		time.Duration(c.inCalls.Load()/max(1, c.calls.Load())).Round(time.Millisecond), time.Duration(c.slowest.Load()).Round(time.Millisecond))
	if n := c.late.Load(); n != 0 {
		fmt.Fprintf(&out, " %d calls had no answer, the first was %s.", n, c.firstFault.Load())
	}
	fmt.Fprintf(&out, " The prime changed %d times. Of %d new events %d came in.\n\n", c.primes.Load()-1, int(lasted/betweenEvents), c.sent.Load())
	fmt.Fprintf(&out, "Without a page the server ran on the processor for %.2f%% of the time, was held back by its share for %.0f%%, and the database worked for its pages for %.2f%%.\n\n",
		without.share(without.processor), without.share(without.held), without.share(without.database))
	ms := func(d time.Duration) float64 { return 1000 * d.Seconds() }
	var whole, ofDatabase, ofProcessor time.Duration
	var loading used
	looks := 0.0
	for _, table := range []struct {
		of  string
		all []*measured
	}{{"Page", pages}, {"Answer to an AI client", answers}} {
		if len(table.all) == 0 {
			continue
		}
		fmt.Fprintf(&out, "| %s | Status | No answer | Statements | Rows | Bytes | Median ms | 95th percentile ms | Mean ms | Database ms | Processor ms | Waiting ms | A statement, as the server sees it, ms |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|\n", table.of)
		for _, m := range table.all {
			loading, looks = loading.and(m.used), looks+m.looks
			if len(m.took) == 0 {
				fmt.Fprintf(&out, "| %s | | %d |\n", m.name, m.late)
				continue
			}
			database, processor := m.database(without), m.processor
			whole, ofDatabase, ofProcessor = whole+m.mean(), ofDatabase+database, ofProcessor+processor
			fmt.Fprintf(&out, "| %s | %d | %d | %.0f | %.0f | %d | %.0f | %.0f | %.0f | %.0f | %.0f | %.0f | %.1f |\n", m.name, m.status, m.late, m.statements, m.rows, m.bytes[len(m.bytes)/2],
				ms(m.took[len(m.took)/2]), ms(m.took[(len(m.took)*95+99)/100-1]), ms(m.mean()), ms(database), ms(processor), ms(m.mean()-database-processor), m.wait)
		}
		fmt.Fprintln(&out)
	}
	for _, m := range pages {
		if all := m.statements + m.visits; all == 0 || all > 10 {
			t.Errorf("%s takes %.1f statements with the visit, and may take 10", m.name, all)
		}
	}
	percent := func(d time.Duration) float64 { return 100 * d.Seconds() / whole.Seconds() }
	fmt.Fprintf(&out, "Of the time of all of them together the database took %.0f%%, the processor %.0f%%, and waiting for either %.0f%%.\n", percent(ofDatabase), percent(ofProcessor), percent(whole-ofDatabase-ofProcessor))
	fmt.Fprintf(&out, "While they were loaded the server ran on the processor for %.2f%% of the time, and was held back by its share for %.0f%%.\n", loading.share(loading.processor), loading.share(loading.held))
	fmt.Fprintf(&out, "The looks at the factory, which go by the time and not by the loads, took %.0f statements in that time.\n", looks)
	for id := range state.Items {
		if strings.Contains(out.String(), id) {
			t.Fatal("the result names an item of the ledger, and is not shown")
		}
	}
	t.Log("\n" + out.String())
}
