package pages_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	kept "github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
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
	statements []string
}

type statementKey struct{}

func (*itemRows) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

func (i *itemRows) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	statement, _ := ctx.Value(statementKey{}).(string)
	i.notes(statement)
	if strings.Contains(statement, "FROM cloud.state_items") {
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
	i.statements = nil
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
	server, err := kept.OpenServer(context.Background(), database.Setup(cloudtest.Ann), &s.held.items, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(context.Background(), database.Server)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.held.mu.Lock()
		defer s.held.mu.Unlock()
		conn.Close(context.Background())
		server.Close()
	})
	h := &s.held
	h.server, h.conn, h.of, h.names, h.events = server, conn, map[string]int64{}, map[int64]string{}, map[string][]ledger.Event{}
	name := fmt.Sprint("world ", accounts.Add(1))
	if err := conn.QueryRow(context.Background(), "INSERT INTO cloud.accounts (namespace, subject, email, principal) VALUES ('pages', $1, $1, $1) RETURNING id", name).Scan(&h.account); err != nil {
		t.Fatal(err)
	}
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
		for _, table := range []string{"live_items", "live_revisions", "live_schedules", "live_sets", "live", "states", "acts", "events"} {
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
			if _, err := h.conn.Exec(ctx, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act, event) VALUES ($1, $2, $3, $4, $5, '{}', $6) ON CONFLICT DO NOTHING", id, e.Session, h.account, e.Actor, e.Subject, int64(e.Sequence)); err != nil {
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
	return s.held.server.StateOf(ctx, id, form)
}

func (s *source) Live(ctx context.Context, factory string) (*kept.Live, error) {
	id, err := s.holds(factory)
	if err != nil {
		return nil, err
	}
	if s.unfilled {
		_, err := s.held.conn.Exec(ctx, "UPDATE cloud.live SET filled = NULL WHERE factory = $1", id)
		if err != nil {
			return nil, err
		}
	}
	for more := !s.unfilled; more; {
		if more, err = s.held.pages.Round(ctx, filler{s}, false); err != nil {
			return nil, err
		}
	}
	return s.held.server.LiveOf(ctx, id)
}

type filler struct{ *source }

func (filler) Behind(context.Context, string, string, ...int64) ([]kept.Behind, error) {
	return nil, nil
}

func (s *source) Unfilled(ctx context.Context) (all []kept.Unfilled, err error) {
	h := &s.held
	h.mu.Lock()
	defer h.mu.Unlock()
	every, err := h.server.Unfilled(ctx)
	for _, u := range every {
		if h.names[u.Factory] != "" {
			all = append(all, u)
		}
	}
	return all, err
}

func (s *source) Fill(ctx context.Context, factory int64, head engine.LiveChange, rows func(put func(engine.LiveChange) error) error) error {
	return s.held.server.Fill(ctx, factory, head, func(put func(engine.LiveChange) error) error {
		return rows(func(c engine.LiveChange) error { return cmp.Or(put(c), s.breaks) })
	})
}

func (s *source) Mend(ctx context.Context, factory int64) (bool, error) {
	return s.held.server.Mend(ctx, factory)
}

func (s *source) settled(ctx context.Context) error {
	for {
		if more, err := s.held.pages.Round(ctx, s, false); err != nil || !more {
			return err
		}
	}
}

func (s *source) Numbers(ctx context.Context, form string) ([]kept.Numbers, error) {
	if err := s.settled(ctx); err != nil {
		return nil, err
	}
	all, err := s.held.server.Numbers(ctx, s.held.account, form)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range all {
		all[i].Serving = 0
		for _, h := range s.hosts {
			if h.Serves && !h.Gone {
				all[i].Serving++
			}
		}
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
		all[i].Stale = true
	}
	return all, err
}

func (s *source) StateOf(ctx context.Context, factory int64, form string) (*kept.State, error) {
	return s.held.server.StateOf(ctx, factory, form)
}

func (s *source) HostsOf(context.Context, int64) ([]cloud.Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hosts, nil
}

func (s *source) ActsOf(_ context.Context, _ int64, about ...string) ([]cloud.Act, error) {
	return s.sent(about...), nil
}

func (s *source) CrewOf(context.Context, int64) (kept.Access, error) { return kept.Access{}, nil }

func (s *source) Count(ctx context.Context, factory int64, form string, sequence uint64, digest string, numbers []byte) error {
	return s.held.server.Count(ctx, factory, form, sequence, digest, numbers)
}

func (s *source) KeepForm(ctx context.Context, form string, layout *flat.Layout) error {
	return s.held.server.KeepForm(ctx, form, layout)
}

func (s *source) DropStates(context.Context, string, time.Duration) error { return nil }

func (s *source) Look(_ context.Context, factory, form string) func(context.Context) (pages.Seen, error) {
	return func(ctx context.Context) (pages.Seen, error) {
		s.mu.Lock()
		s.looked++
		seen, unseen := pages.Seen{Head: uint64(len(s.events[factory])), Hosts: s.seen}, s.unseen
		s.mu.Unlock()
		reached, err := s.held.server.Reached(ctx, s.held.account, factory, form)
		if errors.Is(err, cloud.ErrNotFound) {
			err = nil
		}
		seen.Reached = reached
		return seen, cmp.Or(unseen, err)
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
		seen.Numbers, err = s.Numbers(ctx, form)
		return seen, err
	}
}
