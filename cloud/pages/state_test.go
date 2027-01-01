package pages_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/query"
	kept "github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type whole struct {
	testing.TB
	last []func()
}

func (*whole) Helper()             {}
func (w *whole) Cleanup(do func()) { w.last = append(w.last, do) }
func (*whole) Context() context.Context {
	return context.Background()
}
func (*whole) Error(args ...any) { fmt.Fprintln(os.Stderr, args...) }
func (*whole) Fatal(args ...any) {
	fmt.Fprintln(os.Stderr, args...)
	os.Exit(1)
}

var (
	database cloudtest.Database
	accounts atomic.Int64

	ofAFactory = []string{"live_values", "live_events", "live_items", "live_revisions", "live_schedules", "live_sets", "live_troubles", "live_strays", "live_sections", "replays", "live", "acts", "events"}
	vacuuming  sync.Mutex
)

func TestMain(m *testing.M) {
	w := &whole{}
	database = cloudtest.Common(w)
	os.Exit(pgtest.Main(m, func() {
		for _, do := range slices.Backward(w.last) {
			do()
		}
	}))
}

type held struct {
	mu      sync.Mutex
	server  *kept.Server
	conn    *pgx.Conn
	account int64
	session string
	of      map[string]int64
	names   map[int64]string
	events  map[string][]ledger.Event
	pages   *pages.Pages
	items   itemRows
	raised  string
}

type itemRows struct {
	mu         sync.Mutex
	events     int
	refuses    string
	unread     []string
	statements []string
}

type statementKey struct{}

func (i *itemRows) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.refuses != "" && strings.HasPrefix(data.SQL, i.refuses) || strings.Contains(data.SQL, "cloud.events") && slices.ContainsFunc(data.Args, i.names) {
		refused, cancel := context.WithCancel(ctx)
		cancel()
		ctx = refused
	}
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

func (i *itemRows) names(arg any) bool {
	switch arg := arg.(type) {
	case string:
		return slices.Contains(i.unread, arg)
	case []uint64:
		return slices.ContainsFunc(arg, func(n uint64) bool { return slices.Contains(i.unread, fmt.Sprint(n)) })
	}
	return false
}

func (i *itemRows) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	statement, _ := ctx.Value(statementKey{}).(string)
	i.notes(statement)
	i.counts(statement, data.CommandTag)
}

func (*itemRows) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}

func (i *itemRows) TraceBatchQuery(_ context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	i.notes(data.SQL)
	i.counts(data.SQL, data.CommandTag)
}

func (i *itemRows) counts(statement string, tag pgconn.CommandTag) {
	if tag.Select() && strings.Contains(statement, "cloud.events") {
		i.mu.Lock()
		defer i.mu.Unlock()
		i.events += int(tag.RowsAffected())
	}
}

func (*itemRows) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

func (i *itemRows) notes(statement string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.statements = append(i.statements, statement)
}

func (i *itemRows) reads() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.events
}

func (i *itemRows) asked() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	all := i.statements
	i.statements, i.events = nil, 0
	return all
}

func (s *source) opens(t testing.TB) {
	t.Helper()
	pgtest.Shared(t).Place(t)
	s.serves(t, database.Server)
	conn, err := pgx.Connect(context.Background(), database.Server)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.held.mu.Lock()
		defer s.held.mu.Unlock()
		conn.Close(context.Background())
		s.held.server.Close()
		if err := s.held.removes(); err != nil {
			t.Error("removing what the test wrote:", err)
		}
	})
	h := &s.held
	h.conn, h.of, h.names, h.events = conn, map[string]int64{}, map[int64]string{}, map[string][]ledger.Event{}
	name := fmt.Sprint("world ", accounts.Add(1))
	if err := conn.QueryRow(context.Background(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('pages', $1, $1, $1) RETURNING id", name).Scan(&h.account); err != nil {
		t.Fatal(err)
	}
	h.session = kept.Secret()
	if _, err := conn.Exec(context.Background(), `WITH hall AS (INSERT INTO cloud.factories (account, name) VALUES ($2, 'hall') RETURNING id), member AS (INSERT INTO cloud.members (factory, account, name, role) SELECT id, $2, 'ann', 'patron' FROM hall)
		INSERT INTO cloud.sessions (hash, account, expires) VALUES (sha256(convert_to($1, 'UTF8')), $2, now() + interval '1 day')`, h.session, h.account); err != nil {
		t.Fatal(err)
	}
}

func (h *held) removes() error {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Patience)
	defer cancel()
	conn, err := pgx.Connect(ctx, database.Server)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, table := range slices.Concat(ofAFactory, []string{"members", "visits"}) {
			if _, err := tx.Exec(ctx, "DELETE FROM cloud."+table+" WHERE factory = ANY(ARRAY(SELECT id FROM cloud.factories WHERE account = $1))", h.account); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.factories WHERE account = $1", h.account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.sessions WHERE account = $1", h.account); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM cloud.accounts WHERE id = $1", h.account)
		return err
	}); err != nil || !vacuuming.TryLock() {
		return err
	}
	defer vacuuming.Unlock()
	_, err = conn.Exec(ctx, "VACUUM (SKIP_LOCKED, TRUNCATE false) cloud."+strings.Join(slices.Concat(ofAFactory, []string{"factories", "accounts"}), ", cloud."))
	return err
}

func (s *source) serves(t testing.TB, address string) {
	t.Helper()
	setup := database.Setup(cloudtest.Ann)
	setup.Address = address
	server, err := kept.OpenServer(context.Background(), setup, &s.held.items, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	s.held.server = server
}

func (s *source) reopens(t testing.TB, address string) {
	t.Helper()
	s.held.server.Close()
	s.serves(t, address)
}

func (w *world) serve(site pages.Site) {
	w.source.held.pages = pages.New(w.source, site)
	w.handler = w.source.held.pages
}

func (s *source) holds(factory string) (id int64, err error) {
	s.mu.Lock()
	events, ok := s.events[factory]
	ok = ok && factory != s.closed
	s.mu.Unlock()
	if !ok {
		return 0, errors.New("there is no such ledger")
	}
	h := &s.held
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := context.Background()
	id, ok = h.of[factory]
	if !ok {
		if err := h.conn.QueryRow(ctx, "INSERT INTO cloud.factories (account, name) VALUES ($1, $2) RETURNING id", h.account, factory).Scan(&id); err != nil {
			return 0, err
		}
		h.of[factory], h.names[id] = id, factory
	}
	there := h.events[factory]
	if len(there) > len(events) || !slices.Equal(there, events[:len(there)]) {
		for _, table := range ofAFactory {
			if _, err := h.conn.Exec(ctx, "DELETE FROM cloud."+table+" WHERE factory = $1", id); err != nil {
				return 0, err
			}
		}
		there = nil
	}
	more := events[len(there):]
	if _, err := h.conn.CopyFrom(ctx, pgx.Identifier{"cloud", "events"}, []string{"factory", "sequence", "hash", "event"},
		pgx.CopyFromSlice(len(more), func(i int) ([]any, error) {
			text, err := json.Marshal(more[i])
			return []any{id, int64(more[i].Sequence), more[i].Hash, string(text)}, err
		})); err != nil {
		return 0, err
	}
	for _, e := range more {
		if cloud.ActID(e.Session) {
			if _, err := h.conn.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act, event) VALUES ($1, $2, $3, $4, $5, '{}', $6) ON CONFLICT (factory, id) DO UPDATE SET event = excluded.event", id, e.Session, h.account, e.Actor, e.Subject, int64(e.Sequence)); err != nil {
				return 0, err
			}
		}
	}
	h.events[factory] = slices.Clone(events)
	return id, nil
}

func (s *source) Live(ctx context.Context, factory string, dated bool, shown string) (*kept.Live, error) {
	id, err := s.opened(ctx, factory, false)
	if err != nil {
		return nil, err
	}
	if err := s.raises(id); err != nil {
		return nil, err
	}
	return s.held.server.LiveOf(ctx, id, dated, shown)
}

func (s *source) raises(factory int64) error {
	s.mu.Lock()
	hosts := slices.Clone(s.hosts)
	s.mu.Unlock()
	for i := range hosts {
		hosts[i].Seen = time.Time{}
	}
	said, err := json.Marshal(hosts)
	if err != nil {
		return err
	}
	h, now := &s.held, string(said)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.raised == now {
		return nil
	}
	h.raised = now
	_, err = h.conn.Exec(context.Background(), "SELECT cloud.raises($1, ARRAY['active', 'agents', 'machines', 'menu', 'needs', 'status', 'waits'], 0)", factory)
	return err
}

func (s *source) Shell(ctx context.Context, factory, item string) *kept.Shell {
	id, err := s.prepared(ctx, factory, false)
	if err != nil {
		return nil
	}
	_, shell, err := s.held.server.Opens(ctx, s.held.session, factory, item)
	if err != nil || shell == nil {
		return nil
	}
	if err := s.raises(id); err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	shell.Machines, shell.Agents = len(s.hosts) != 0, slices.ContainsFunc(s.hosts, func(h cloud.Host) bool { return len(h.Agents) != 0 })
	return shell
}

func (s *source) Asked(ctx context.Context, factory string, q *query.Question, own *string) (*kept.Live, error) {
	id, err := s.opened(ctx, factory, true)
	if err != nil {
		return nil, err
	}
	person, err := s.held.server.Session(ctx, s.held.session)
	if err != nil {
		return nil, err
	}
	return s.held.server.Asked(ctx, person.In(s.held.names[id]), q, own)
}

func (s *source) opened(ctx context.Context, factory string, whole bool) (id int64, err error) {
	s.mu.Lock()
	s.states++
	s.mu.Unlock()
	return s.prepared(ctx, factory, whole)
}

func (s *source) prepared(ctx context.Context, factory string, whole bool) (id int64, err error) {
	if id, err = s.holds(factory); err != nil {
		return 0, err
	}
	if err := s.stores(id); err != nil || s.unfilled {
		return id, err
	}
	filled, late := false, false
	if err := s.reads("SELECT coalesce(bool_or(filled IS NOT NULL), false), coalesce(bool_or(sequence + 100 < (SELECT max(sequence) FROM cloud.events WHERE factory = $1)), false) FROM cloud.live WHERE factory = $1", id, &filled, &late); err != nil || filled && !whole && !late {
		return id, err
	}
	return id, s.fills(ctx, id, filled)
}

func (s *source) reads(what string, factory int64, into ...any) error {
	s.held.mu.Lock()
	defer s.held.mu.Unlock()
	return s.held.conn.QueryRow(context.Background(), what, factory).Scan(into...)
}

func (s *source) fills(ctx context.Context, factory int64, filled bool) error {
	return s.held.server.Fill(ctx, kept.Unfilled{Factory: factory, Filled: filled}, func() {
		if s.filling != nil {
			s.filling()
		}
	})
}

func (s *source) Sent(_ *kept.Live, about ...string) ([]cloud.Act, error) {
	s.about++
	s.others++
	s.mu.Lock()
	for _, one := range s.acts {
		if one.Event == 0 && !one.Waiting() && (one.Handed || !one.Back) {
			about = append(about, one.ID)
		}
	}
	s.mu.Unlock()
	s.settling()
	return s.sent(about...), nil
}

func (s *source) HostsIn(*kept.Live) ([]cloud.Host, error) { return s.Hosts(context.Background(), "") }

func (s *source) Stamps(ctx context.Context) (all []kept.Stamp, err error) {
	s.mu.Lock()
	factories, closed := slices.Clone(s.factories), s.closed
	s.mu.Unlock()
	for _, f := range factories {
		s.mu.Lock()
		empty := len(s.events[f.ID]) == 0
		s.mu.Unlock()
		if f.ID == closed || empty {
			continue
		}
		if _, err := s.opened(ctx, f.ID, false); err != nil {
			return nil, err
		}
	}
	all, err = s.held.server.Stamps(ctx, s.held.account)
	for i := range all {
		all[i].Now, all[i].Serving, all[i].Filled = s.stamp(), s.serving(), all[i].Filled || all[i].Factory == closed
	}
	return all, err
}

func (s *source) serving() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hosts {
		if h.Serves && !h.Gone {
			n++
		}
	}
	return n
}

func (s *source) stores(factory int64) error {
	s.mu.Lock()
	acts := slices.Clone(s.acts)
	s.mu.Unlock()
	h := &s.held
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, a := range acts {
		text, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if _, err := h.conn.Exec(context.Background(), "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (factory, id) DO UPDATE SET act = excluded.act",
			factory, a.ID, h.account, a.By, a.About, string(text)); err != nil {
			return err
		}
	}
	return nil
}

func (s *source) settled(ctx context.Context) error {
	s.mu.Lock()
	var names []string
	for _, f := range s.factories {
		if f.ID != s.closed && len(s.events[f.ID]) != 0 {
			names = append(names, f.ID)
		}
	}
	s.mu.Unlock()
	for _, name := range names {
		if _, err := s.opened(ctx, name, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *source) stamp() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var said []any
	for _, h := range s.hosts {
		said = append(said, h.ID, h.Machine, h.Principal, h.Does, h.Prime, h.Serves, h.Gone, h.Waits(), h.Cannot(), h.Lacks(), len(h.Agents))
	}
	return fmt.Sprintf("%+v %+v", said, s.acts)
}

func (s *source) Look(_ context.Context, factory string) func(context.Context, ...string) (pages.Seen, error) {
	return func(ctx context.Context, sections ...string) (pages.Seen, error) {
		s.mu.Lock()
		s.looked++
		seen, unseen := pages.Seen{Head: uint64(len(s.events[factory])), Hosts: s.seen}, s.unseen
		s.mu.Unlock()
		s.held.mu.Lock()
		id, held := s.held.of[factory]
		s.held.mu.Unlock()
		if !held || unseen != nil {
			return seen, unseen
		}
		var filled bool
		if err := s.reads("SELECT EXISTS (SELECT FROM cloud.live WHERE factory = $1 AND filled IS NOT NULL)", id, &filled); err != nil {
			return seen, err
		}
		if filled {
			if _, err := s.holds(factory); err != nil {
				return seen, err
			}
			if err := cmp.Or(s.raises(id), s.held.server.CatchUpOf(ctx, id)); err != nil {
				return seen, err
			}
		}
		person, err := s.held.server.Session(ctx, s.held.session)
		if err != nil {
			return seen, err
		}
		if _, _, seen.Versions, _, err = s.held.server.Look(ctx, person.ID, person.In(factory), sections...); err != nil {
			return seen, err
		}
		return seen, cmp.Or(unseen, s.reads("SELECT coalesce((SELECT sequence FROM cloud.live WHERE factory = $1), 0), EXISTS (SELECT FROM cloud.live WHERE factory = $1 AND filled IS NOT NULL), coalesce((SELECT reached FROM cloud.replays WHERE factory = $1), 0)",
			id, &seen.Reached.Sequence, &seen.Reached.Filled, &seen.Reached.Read))
	}
}

func (s *source) LookAll(context.Context) func(context.Context, ...string) (pages.Seen, error) {
	return func(ctx context.Context, _ ...string) (seen pages.Seen, err error) {
		s.mu.Lock()
		s.looked++
		seen, err = pages.Seen{Factories: slices.Clone(s.factories)}, s.unseen
		s.mu.Unlock()
		if err == nil {
			seen.Stamps, err = s.Stamps(ctx)
		}
		return seen, err
	}
}

func crowding(set *engine.Set) {
	for _, gate := range []string{"rhyme", "metre", "sense"} {
		set.Gates[gate] = engine.Gate{Command: gate}
	}
	set.Workflows["joint"] = engine.Workflow{Name: "joint", Start: "bench", Steps: map[string]engine.Step{"bench": {Gates: [][]string{{"rhyme", "metre", "sense"}}, Pass: "kept"}, "kept": {End: true}}}
	set.Rules.Rule = append(set.Rules.Rule, engine.Rule{Category: "joint", Workflow: "joint"}, engine.Rule{Category: "single", Workflow: "joint"})
}

var tenTags = []string{"mood:wet", "place:mill", "season:autumn", "metre:iambic", "reader:abbey", "paper:vellum", "ink:walnut", "long", "short", "aim:web"}

func (w *world) crowds(from, to int) {
	w.t.Helper()
	for i := from; i < to; i++ {
		id := fmt.Sprintf("sto_crowd%03d", i)
		w.create(id, engine.Created{Title: "Verse " + id, Category: "joint", Tags: tenTags})
		for range 3 {
			w.start(id)
		}
	}
}

func (w *world) statements(path string, person ...string) int {
	w.t.Helper()
	w.pageOf(append(person, "ann")[0], path)
	w.source.held.items.asked()
	w.pageOf(append(person, "ann")[0], path)
	return len(w.source.held.items.asked())
}

func TestNoPageTakesMoreStatementsForMoreRowsTagsOrNames(t *testing.T) {
	t.Parallel()
	w := stocked(t, crowding)
	grows := func(from, to int) {
		w.crowds(from, to)
		for i := from; i < to; i++ {
			w.wishes(fmt.Sprintf("sto_w%03d", i), "A wish", "It scratches.", "cy")
			w.asks(fmt.Sprintf("sto_a%03d", i), errand)
			run := w.starts("dust", "host 4", "host 4")[0]
			w.ends(run, engine.Passed, "", "")
			id := fmt.Sprintf("sto_e%03d", i)
			w.create(id, engine.Created{Title: "Ends", Tags: tenTags})
			w.must(w.book.Move(id, "binned", "", "no", patron))
			host := working(int64(100+i), fmt.Sprint("m", i))
			host.Agents = []cloud.Agent{{Name: fmt.Sprint("agent", i), Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten}}
			w.source.beat(append(w.source.hosts, host)...)
			w.source.crew.People = append(w.source.crew.People, cloud.Person{Name: fmt.Sprint("one", i), Role: "reader", Rights: []string{"ask"}, Last: beaten})
			w.source.slack.Channels = append(w.source.slack.Channels, cloud.SlackChannel{ID: fmt.Sprint("D", i), Name: fmt.Sprint("room", i)})
		}
	}
	pages := map[string]int{home: 6, home + "?cleared=1": 6, needs: 6, home + "inbox": 8, wanted: 6, plants: 7, home + "agents": 6, standing: 6, membersAt: 6, home + "slack": 6, epics: 7, epics + "/epic-web": 7,
		workflows: 6, tasks: 6, tasks + "/workflow-sweeping": 9, performance: 7}
	grows(0, 2)
	few := map[string]int{}
	for path := range pages {
		few[path] = w.statements(path)
	}
	w.source.staffed = true
	own := w.statements(home, "cy")
	w.source.staffed = false
	grows(2, 25)
	for path, want := range pages {
		if many := w.statements(path); many != few[path] || many != want {
			t.Errorf("%s takes %d statements with few rows and %d with many, and took %d", path, few[path], many, want)
		}
	}
	w.source.staffed = true
	if many := w.statements(home, "cy"); many != own || many != 8 {
		t.Errorf("Your requests takes %d statements with few rows and %d with many, and took 8", own, many)
	}
}

type ending struct {
	testing.TB
	last []func()
}

func (e *ending) Cleanup(do func()) { e.last = append(e.last, do) }
func (e *ending) Fatal(args ...any) {
	e.Log(args...)
	runtime.Goexit()
}

func (e *ending) ends() {
	last := e.last
	e.last = nil
	for _, do := range slices.Backward(last) {
		do()
	}
}

func rowsOfFactories(t *testing.T, conn *pgx.Conn, h *held) map[string]string {
	t.Helper()
	found, err := conn.Query(t.Context(), "SELECT c.relname::text FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid WHERE c.relnamespace = 'cloud'::regnamespace AND c.relkind = 'r' AND c.relpersistence = 'p' AND a.attname = 'factory' AND a.atttypid = 'bigint'::regtype")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(found, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{}
	read := func(name, where string, of any) {
		t.Helper()
		var rows string
		if err := conn.QueryRow(t.Context(), "SELECT coalesce(string_agg(to_jsonb(r)::text, E'\n' ORDER BY to_jsonb(r)::text), '') FROM cloud."+name+" r WHERE "+where, of).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != "" {
			all[name] = rows
		}
	}
	for _, table := range tables {
		read(table, "factory = ANY($1)", slices.Collect(maps.Values(h.of)))
	}
	read("factories", "account = $1", h.account)
	read("accounts", "id = $1", h.account)
	return all
}

func TestATestThatEndsLeavesNoRowAndChangesNothingOfTheOneBeside(t *testing.T) {
	t.Parallel()
	beside := storiesOf(t, 3, 3)
	shown := entriesOf(beside.page(listed))
	conn := cloudtest.Connect(t, database.Server)
	defer conn.Close(context.Background())
	for _, how := range []string{"passed", "failed"} {
		t.Run(how, func(t *testing.T) {
			test := &ending{TB: t}
			t.Cleanup(test.ends)
			s := &source{factories: beside.source.factories, events: maps.Clone(beside.source.events),
				acts: []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActHold, About: "sto_2", Made: time.Now()}}}
			s.opens(test)
			w := &world{t: t, source: s}
			w.serve(site)
			w.page(listed)
			if how == "failed" {
				gone := make(chan struct{})
				go func() {
					defer close(gone)
					ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
					defer cancel()
					_, err := s.held.conn.Exec(ctx, "SELECT pg_sleep(600)")
					test.Fatal(err)
				}()
				<-gone
				if !s.held.conn.IsClosed() {
					t.Fatal("the connection of the test that failed is open")
				}
			}
			before, there := rowsOfFactories(t, conn, &beside.source.held), rowsOfFactories(t, conn, &s.held)
			for _, table := range []string{"accounts", "factories", "events", "acts", "live", "live_items", "live_values", "live_sections"} {
				if there[table] == "" {
					t.Errorf("before the test ends it has no row in %s", table)
				}
			}
			test.ends()
			for table, rows := range rowsOfFactories(t, conn, &s.held) {
				t.Errorf("a test that %s leaves rows in %s:\n%.300s", how, table, rows)
			}
			if after := rowsOfFactories(t, conn, &beside.source.held); !maps.Equal(after, before) {
				t.Errorf("when a test that %s ends, the rows of the one beside change:\n%.3000v\nbefore:\n%.3000v", how, after, before)
			}
		})
	}
	if now := entriesOf(beside.page(listed)); len(shown) == 0 || !slices.Equal(now, shown) {
		t.Errorf("the page of the test beside shows %q and before %q", now, shown)
	}
}
