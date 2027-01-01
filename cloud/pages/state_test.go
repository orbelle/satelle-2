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
	"regexp"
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
	kept "github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	flat "github.com/orbelle/satelle/v2/internal/whole"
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

	ofAFactory = []string{"live_events", "live_items", "live_revisions", "live_schedules", "live_sets", "live", "states", "acts", "events"}
	ofAState   = []string{"state_items", "state_rows", "state_lines", "state_sets", "state_acts", "state_troubles", "state_strays"}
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
	of      map[string]int64
	names   map[int64]string
	events  map[string][]ledger.Event
	pages   *pages.Pages
	items   itemRows
}

type itemRows struct {
	mu         sync.Mutex
	rows       []int
	events     int
	refuses    string
	statements []string
}

type (
	statementKey struct{}
	apartKey     struct{}
)

func apart(ctx context.Context) context.Context { return context.WithValue(ctx, apartKey{}, true) }

func (i *itemRows) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.refuses != "" && strings.HasPrefix(data.SQL, i.refuses) {
		refused, cancel := context.WithCancel(ctx)
		cancel()
		ctx = refused
	}
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

var (
	itemsNamed  = regexp.MustCompile(`(?:FROM |JOIN |, )cloud\.state_items\b(?: (?:AS )?([a-z]+)\b)?`)
	bodyOfItems = regexp.MustCompile(`(?:^|[^.\w])(?:body|side|brief|stays|\*)(?:\W|$)`)
)

func readsItems(statement string) bool {
	return slices.ContainsFunc(itemsNamed.FindAllStringSubmatch(statement, -1), func(named []string) bool {
		of := regexp.QuoteMeta(named[1])
		rest := regexp.MustCompile(`\b`+of+`\.(?:factory|form|id|title)\b`).ReplaceAllString(strings.ReplaceAll(statement, named[0], ""), "")
		return of == "" || regexp.MustCompile(`\b`+of+`\b`).MatchString(rest) || bodyOfItems.MatchString(rest)
	})
}

func (i *itemRows) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if ctx.Value(apartKey{}) != nil {
		return
	}
	statement, _ := ctx.Value(statementKey{}).(string)
	i.notes(statement)
	i.counts(statement, data.CommandTag)
	if readsItems(statement) {
		i.mu.Lock()
		defer i.mu.Unlock()
		i.rows = append(i.rows, int(data.CommandTag.RowsAffected()))
	}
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

func (i *itemRows) asked() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	all := i.statements
	i.statements, i.events = nil, 0
	return all
}

func (i *itemRows) readings(stories int) (n int) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, rows := range i.rows {
		if rows >= stories {
			n++
		}
	}
	return n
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
		for _, table := range ofAFactory {
			if _, err := tx.Exec(ctx, "DELETE FROM cloud."+table+" WHERE factory = ANY(ARRAY(SELECT id FROM cloud.factories WHERE account = $1))", h.account); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM cloud.factories WHERE account = $1", h.account); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM cloud.accounts WHERE id = $1", h.account)
		return err
	}); err != nil || !vacuuming.TryLock() {
		return err
	}
	defer vacuuming.Unlock()
	_, err = conn.Exec(ctx, "VACUUM (SKIP_LOCKED, TRUNCATE false) cloud."+strings.Join(slices.Concat(ofAFactory, ofAState, []string{"factories", "accounts"}), ", cloud."))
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
	folded := site.Folded
	site.Folded = func(n int) {
		w.source.folds(n)
		if folded != nil {
			folded(n)
		}
	}
	w.source.held.pages = pages.New(w.source, site)
	w.handler = w.source.held.pages
}

func (s *source) folds(n int) {
	s.mu.Lock()
	s.read += n
	if s.stop != nil && s.read >= s.stopAt {
		s.stop()
	}
	s.mu.Unlock()
	time.Sleep(time.Duration(n) * s.takes)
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

func (s *source) State(ctx context.Context, factory, form string) (*kept.State, error) {
	s.mu.Lock()
	s.states++
	s.mu.Unlock()
	id, err := s.holds(factory)
	if err != nil {
		return nil, err
	}
	if err := s.stores(id); err != nil {
		return nil, err
	}
	o, err := s.held.server.StateOf(ctx, id, form)
	if err != nil {
		return nil, err
	}
	return s.lives(ctx, o, id, form)
}

func (s *source) CatchUp(ctx context.Context, factory string) error {
	id, err := s.holds(factory)
	if err != nil {
		return err
	}
	return s.held.server.CatchUpOf(ctx, id)
}

func (s *source) Live(ctx context.Context, factory string, dated bool) (*kept.Live, error) {
	s.mu.Lock()
	s.states++
	s.mu.Unlock()
	id, err := s.holds(factory)
	if err != nil {
		return nil, err
	}
	if err := s.stores(id); err != nil || s.unfilled || s.old {
		return nil, err
	}
	if err := s.fills(ctx, id); err != nil {
		return nil, err
	}
	return s.held.server.LiveOf(ctx, id, dated)
}

func (s *source) fills(ctx context.Context, factory int64) (err error) {
	h, filled := &s.held, false
	h.mu.Lock()
	err = h.conn.QueryRow(context.Background(), "SELECT coalesce((SELECT filled IS NOT NULL FROM cloud.live WHERE factory = $1), false)", factory).Scan(&filled)
	h.mu.Unlock()
	if err != nil || filled {
		return err
	}
	return s.settled(ctx)
}

func (s *source) Sent(_ *kept.Live, about ...string) ([]cloud.Act, error) {
	s.about++
	s.others++
	return around{nil, s, ""}.Sent(about...)
}

func (s *source) HostsIn(*kept.Live) ([]cloud.Host, error) { return s.Hosts(context.Background(), "") }

func (s *source) Stamps(ctx context.Context) (all []kept.Stamp, err error) {
	s.mu.Lock()
	factories, closed := slices.Clone(s.factories), s.closed
	s.mu.Unlock()
	if s.unfilled || s.old {
		err = s.forwards(ctx)
	}
	for _, f := range factories {
		s.mu.Lock()
		empty := len(s.events[f.ID]) == 0
		s.mu.Unlock()
		if f.ID == closed || empty || s.unfilled || s.old {
			continue
		}
		id, err := s.holds(f.ID)
		if err == nil {
			err = s.fills(ctx, id)
		}
		if err != nil {
			return nil, err
		}
	}
	if err == nil {
		all, err = s.held.server.Stamps(ctx, s.held.account)
	}
	for i := range all {
		all[i].Now, all[i].Serving, all[i].Ready = s.stamp(), s.serving(), all[i].Ready && !s.unfilled && !s.old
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

func (s *source) lives(ctx context.Context, o *kept.State, factory int64, form string) (*kept.State, error) {
	if !o.Made || o.Filled != (s.unfilled || s.old) {
		return o, nil
	}
	o.Close()
	if s.unfilled || s.old {
		if _, err := s.held.conn.Exec(ctx, "UPDATE cloud.live SET filled = NULL WHERE factory = $1", factory); err != nil {
			return nil, err
		}
	}
	for more := !s.unfilled && !s.old; more; {
		var err error
		if more, err = s.held.pages.Round(ctx, filler{s}, false); err != nil {
			return nil, err
		}
	}
	return s.held.server.StateOf(ctx, factory, form)
}

type filler struct{ *source }

func (filler) Behind(context.Context, string, string, ...int64) ([]kept.Behind, error) {
	return nil, nil
}

type onlyStates struct{ *source }

func (onlyStates) Unfilled(context.Context) ([]kept.Unfilled, error) { return nil, nil }

func (s *source) Unfilled(ctx context.Context) (all []kept.Unfilled, err error) {
	if s.old {
		return nil, nil
	}
	h := &s.held
	h.mu.Lock()
	defer h.mu.Unlock()
	every, err := h.server.Unfilled(apart(ctx))
	for _, u := range every {
		if h.names[u.Factory] != "" {
			all = append(all, u)
		}
	}
	return all, err
}

func (s *source) Fill(ctx context.Context, factory int64, form string, part func(*kept.State) (kept.FillPart, error), rest func()) error {
	parts := 0
	return s.held.server.Fill(ctx, factory, form, func(o *kept.State) (kept.FillPart, error) {
		if parts++; parts > 1 && s.breaks != nil {
			return kept.FillPart{}, s.breaks
		}
		if s.filling != nil {
			s.filling()
		}
		return part(o)
	}, rest)
}

func (s *source) Mend(ctx context.Context, factory int64) (bool, error) {
	return s.held.server.Mend(ctx, factory)
}

func (s *source) Turn(ctx context.Context, factory int64, turns *engine.Turns) error {
	return s.held.server.Turn(ctx, factory, turns)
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
	for {
		if more, err := s.held.pages.Round(ctx, s, false); err != nil || !more {
			return err
		}
	}
}

func (s *source) forwards(ctx context.Context) error {
	for {
		if more, err := s.held.pages.Round(ctx, onlyStates{s}, false); err != nil || !more {
			return err
		}
	}
}

func (s *source) Numbers(ctx context.Context, form string) ([]kept.Numbers, error) {
	if err := s.forwards(ctx); err != nil {
		return nil, err
	}
	all, err := s.held.server.Numbers(ctx, s.held.account, form)
	for i := range all {
		all[i].Serving = s.serving()
		if all[i].Factory == s.closed {
			all[i].Numbers = []byte("damaged")
		}
	}
	return all, err
}

func (s *source) Behind(ctx context.Context, form, program string, _ ...int64) (all []kept.Behind, err error) {
	s.mu.Lock()
	var ids []int64
	names := []string{}
	for _, f := range s.factories {
		if f.ID != s.closed && len(s.events[f.ID]) != 0 {
			names = append(names, f.ID)
		}
	}
	s.mu.Unlock()
	for _, name := range names {
		id, err := s.holds(name)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	all, err = s.held.server.Behind(ctx, form, program, ids...)
	for i := range all {
		all[i].Now = s.stamp()
	}
	return all, err
}

func (s *source) StateOf(ctx context.Context, factory int64, form string) (*kept.State, error) {
	return s.held.server.StateOf(ctx, factory, form)
}

type around struct {
	*kept.State
	of   *source
	name string
}

func (s *source) Around(o *kept.State) pages.Around {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := o.Name
	for _, f := range s.factories {
		if f.ID == o.Name {
			name = f.Name
		}
	}
	return around{o, s, name}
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

func (a around) Called() (id, name string) { return a.State.Name, a.name }

func (a around) Stamp() string { return a.of.stamp() }

func (a around) Hosts() ([]cloud.Host, error) {
	a.of.mu.Lock()
	defer a.of.mu.Unlock()
	return a.of.hosts, nil
}

func (a around) Crew() (kept.Access, error) { return kept.Access{}, nil }

func (a around) Sent(about ...string) ([]cloud.Act, error) {
	a.of.mu.Lock()
	for _, one := range a.of.acts {
		if one.Event == 0 && !one.Waiting() && (one.Handed || !one.Back) {
			about = append(about, one.ID)
		}
	}
	a.of.mu.Unlock()
	return a.of.sent(about...), nil
}

func (s *source) KeepForm(ctx context.Context, form string, layout *flat.Layout) error {
	return s.held.server.KeepForm(ctx, form, layout)
}

func (s *source) Unname(context.Context) error { return nil }

func (s *source) DropStates(context.Context, string, time.Duration) error { return nil }

func (s *source) Look(_ context.Context, factory, form string) func(context.Context) (pages.Seen, error) {
	return func(ctx context.Context) (pages.Seen, error) {
		s.mu.Lock()
		s.looked++
		seen, unseen := pages.Seen{Head: uint64(len(s.events[factory])), Hosts: s.seen}, s.unseen
		s.mu.Unlock()
		s.held.mu.Lock()
		id, held := s.held.of[factory]
		s.held.mu.Unlock()
		if !held {
			return seen, unseen
		}
		o, err := s.held.server.StateOf(apart(ctx), id, form)
		if err != nil {
			return seen, cmp.Or(unseen, err)
		}
		defer o.Close()
		seen.Reached = kept.Reached{Sequence: o.Sequence, Made: o.Made && !o.Remake, Stopped: o.Stopped}
		return seen, unseen
	}
}

func (s *source) LookAll(_ context.Context, form string) func(context.Context) (pages.Seen, error) {
	return func(ctx context.Context) (pages.Seen, error) {
		s.mu.Lock()
		s.looked++
		seen, unseen := pages.Seen{Factories: slices.Clone(s.factories)}, s.unseen
		s.mu.Unlock()
		if unseen != nil {
			return seen, unseen
		}
		var err error
		if seen.Stamps, err = s.Stamps(ctx); err == nil && slices.ContainsFunc(seen.Stamps, func(s kept.Stamp) bool { return !s.Ready }) {
			seen.Numbers, err = s.Numbers(ctx, form)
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

func (c *tally) statementsAnew(path string) int {
	c.t.Helper()
	c.statements(path)
	hosts := slices.Clone(c.source.hosts)
	hosts[0].Principal += "x"
	c.source.beat(hosts...)
	before := len(c.shown)
	c.pageOf("ann", path)
	if len(c.shown) == before {
		c.t.Fatalf("%s does not work its rows out again", path)
	}
	return len(c.source.held.items.asked())
}

func TestNoPageTakesMoreStatementsForMoreRowsTagsOrNames(t *testing.T) {
	eachWay(t, takesNoMoreStatements)
}

func takesNoMoreStatements(t *testing.T, live bool) {
	t.Parallel()
	w := stocked(t, crowding)
	w.source.old = !live
	c := counting(w)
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
	pages := map[string]int{home: 4, home + "?cleared=1": 4, needs: 12, home + "inbox": 16, wanted: 12, plants: 12, home + "agents": 12, standing: 12, membersAt: 12, home + "slack": 12, epics: 13, epics + "/epic-web": 13,
		workflows: 12, tasks: 12, tasks + "/workflow-sweeping": 16, performance: 16}
	anew := map[string]int{home: 26, home + "?cleared=1": 26}
	if live {
		anew = nil
		for path := range pages {
			pages[path] += 3
		}
		pages[home], pages[home+"?cleared=1"] = 6, 6
	}
	grows(0, 2)
	few, fewAnew := map[string]int{}, map[string]int{}
	for path := range anew {
		fewAnew[path] = c.statementsAnew(path)
	}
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
	for path, want := range anew {
		if many := c.statementsAnew(path); many != fewAnew[path] || many != want {
			t.Errorf("%s takes %d statements to work out few rows and %d for many, and took %d", path, fewAnew[path], many, want)
		}
	}
	w.source.staffed = true
	if many := w.statements(home, "cy"); many != own || many != 11 {
		t.Errorf("Your requests takes %d statements with few rows and %d with many, and took 11", own, many)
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
	found, err := conn.Query(t.Context(), "SELECT table_name::text FROM information_schema.columns WHERE table_schema = 'cloud' AND column_name = 'factory' AND data_type = 'bigint'")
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
			for _, table := range []string{"accounts", "factories", "events", "acts", "states", "state_items", "live", "live_items"} {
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
