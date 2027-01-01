//go:build perf

package web_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	eventsAtOnce = 500
	liveLoads    = 100

	mostLockedAtTheMedian = 10 * time.Millisecond
	mostLockedAt95        = 50 * time.Millisecond
	mostProcessor         = 10 * time.Millisecond
	mostForALoad          = 75 * time.Millisecond
)

type lengths []time.Duration

func (r lengths) at(share float64) time.Duration {
	if len(r) == 0 {
		return 0
	}
	all := slices.Sorted(slices.Values(r))
	return all[min(len(all)-1, int(share*float64(len(all))))]
}

func (r lengths) String() string {
	return fmt.Sprintf("%8.2f %8.2f %8.2f", inMs(r.at(0.5)), inMs(r.at(0.95)), inMs(r.mean()))
}

func (r lengths) mean() (whole time.Duration) {
	for _, one := range r {
		whole += one
	}
	return whole / time.Duration(max(1, len(r)))
}

func inMs(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func isOpen(it *engine.Item) bool { return !it.Ended || len(it.Open) != 0 || it.Call != nil }

type instant struct {
	at            time.Time
	own, postgres time.Duration
}

type window struct{ lock, start, begun, ended instant }

type locked struct {
	t          *testing.T
	statements atomic.Int64
	counted    atomic.Bool
	open       sync.Map
	last       window
}

func (l *locked) of(conn *pgx.Conn) *window {
	w, _ := l.open.LoadOrStore(conn, &window{})
	return w.(*window)
}

func (l *locked) now(conn *pgx.Conn) instant {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		l.t.Fatal(err)
	}
	n := instant{own: time.Duration(u.Utime.Nano() + u.Stime.Nano())}
	if name, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", conn.PgConn().PID())); err == nil && strings.HasPrefix(string(name), "postgres") {
		if text, err := os.ReadFile(fmt.Sprintf("/proc/%d/schedstat", conn.PgConn().PID())); err == nil {
			spent, err := strconv.ParseInt(strings.Fields(string(text))[0], 10, 64)
			n.postgres = time.Duration(spent)
			l.counted.Store(err == nil)
		}
	}
	n.at = time.Now()
	return n
}

func (l *locked) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.statements.Add(1)
	return context.WithValue(ctx, l, d.SQL)
}

func (l *locked) TraceQueryEnd(ctx context.Context, conn *pgx.Conn, _ pgx.TraceQueryEndData) {
	switch text := ctx.Value(l).(string); {
	case strings.Contains(text, "pg_advisory_xact_lock"):
		*l.of(conn) = window{lock: l.now(conn)}
	case text == "commit":
		if w := l.of(conn); !w.start.at.IsZero() {
			w.ended = l.now(conn)
			l.last, *w = *w, window{}
		}
	}
}

func (l *locked) TraceBatchStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	w := l.of(conn)
	first := !w.lock.at.IsZero() && w.start.at.IsZero() && strings.Contains(d.Batch.QueuedQueries[0].SQL, "FROM cloud.live ")
	if first {
		w.start = l.now(conn)
	}
	return context.WithValue(ctx, l, first)
}

func (l *locked) TraceBatchQuery(_ context.Context, conn *pgx.Conn, d pgx.TraceBatchQueryData) {
	if l.statements.Add(1); strings.Contains(d.SQL, "pg_advisory_xact_lock") {
		*l.of(conn) = window{lock: l.now(conn)}
	}
}

func (l *locked) TraceBatchEnd(ctx context.Context, conn *pgx.Conn, _ pgx.TraceBatchEndData) {
	if first, _ := ctx.Value(l).(bool); first {
		l.of(conn).begun = l.now(conn)
	}
}

func busiestHour(events []ledger.Event) (from, to int) {
	of, best := map[string]int{}, ""
	for _, e := range events {
		of[e.At[:13]]++
	}
	for _, hour := range slices.Sorted(maps.Keys(of)) {
		if of[hour] > of[best] {
			best = hour
		}
	}
	from = slices.IndexFunc(events, func(e ledger.Event) bool { return e.At[:13] == best })
	for i, e := range events {
		if e.At[:13] == best {
			to = i + 1
		}
	}
	return from, to
}

func TestTheLiveRowsOfABusyHourAreMeasured(t *testing.T) {
	events := []ledger.Event(nil)
	if path := os.Getenv("MEASURED_LEDGER"); path != "" {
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
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	from, to := busiestHour(events)
	_, state, err := engine.Fold(events[:to])
	if err != nil {
		t.Fatal("the copy is not the whole ledger of a factory that this program can read")
	}
	stands, open := map[string]string{}, 0
	for id, it := range state.Items {
		if stands[id] = fmt.Sprintf("%s %t", it.Step, it.Ended); isOpen(it) {
			open++
		}
	}
	state = engine.State{}

	s := cloudtest.New(t)
	hubAt := s.StartHub().URL
	at := s.StartServer(cloudtest.Ann, hubAt).URL
	s.Stop()
	browser := s.SignIn(at, cloudtest.Ann)
	seen := &locked{t: t}
	hub, err := store.OpenHub(t.Context(), s.Hub, seen)
	must(err)
	defer hub.Close()
	who, err := hub.Who(t.Context(), signedIn(t, at, hubAt, browser).Token)
	must(err)
	names := []string{"live", "plain"}
	for _, name := range names {
		_, err := hub.Join(t.Context(), who, name, events[0], "")
		must(err)
	}
	var batches lengths
	for some := range slices.Chunk(events[1:from], eventsAtOnce) {
		began := time.Now()
		_, err := hub.Add(t.Context(), who, "live", 0, some)
		must(err)
		batches = append(batches, time.Since(began))
	}
	conn, err := pgx.Connect(t.Context(), s.Owner)
	must(err)
	defer conn.Close(context.Background())
	var plain int64
	must(conn.QueryRow(t.Context(), "SELECT id FROM cloud.factories WHERE name = 'plain'").Scan(&plain))
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.events DISABLE TRIGGER USER")
	cloudtest.Hold(t, s.Owner, plain, events[1:from])
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.events ENABLE TRIGGER USER", fmt.Sprintf("DELETE FROM cloud.live_events WHERE factory = %d", plain), fmt.Sprintf("DELETE FROM cloud.live WHERE factory = %d", plain), "VACUUM ANALYZE")
	all, hour := len(events), slices.Clone(events[from:to])
	events = nil
	runtime.GC()

	var alone, with, longer, statements lengths
	var own, postgres lengths
	for i, e := range hour {
		took := map[string]time.Duration{}
		ownOf, postgresOf := map[string]time.Duration{}, map[string]time.Duration{}
		for n := range names {
			name := names[(i+n)%len(names)]
			seen.statements.Store(0)
			_, err := hub.Add(t.Context(), who, name, 0, []ledger.Event{e})
			must(err)
			w := seen.last
			since := w.start
			if name == "plain" {
				since = w.begun
			} else {
				statements = append(statements, time.Duration(seen.statements.Load())*time.Millisecond)
			}
			took[name] = w.start.at.Sub(w.lock.at) + w.ended.at.Sub(since.at)
			ownOf[name], postgresOf[name] = w.ended.own-since.own, w.ended.postgres-since.postgres
		}
		alone, with, longer = append(alone, took["plain"]), append(with, took["live"]), append(longer, took["live"]-took["plain"])
		own, postgres = append(own, ownOf["live"]-ownOf["plain"]), append(postgres, postgresOf["live"]-postgresOf["plain"])
	}

	var sequence, head uint64
	var stopped int
	must(conn.QueryRow(t.Context(), "SELECT sequence, (SELECT max(sequence) FROM cloud.events e WHERE e.factory = l.factory), (SELECT count(*) FROM cloud.live_items WHERE stopped IS NOT NULL) + (l.stopped IS NOT NULL)::int FROM cloud.live l").Scan(&sequence, &head, &stopped))
	if sequence != head || stopped != 0 {
		t.Errorf("the rows are at %d of %d, and %d of them are stopped", sequence, head, stopped)
	}
	rows, err := conn.Query(t.Context(), "SELECT id, stands || ' ' || ended FROM cloud.live_items")
	must(err)
	var id, is string
	differ := len(stands)
	_, err = pgx.ForEachRow(rows, []any{&id, &is}, func() error {
		if stands[id] == is {
			differ--
		}
		return nil
	})
	must(err)
	if differ != 0 {
		t.Errorf("%d of %d items do not stand in the rows as the ledger says", differ, len(stands))
	}

	t.Logf("the ledger: %d events; at the end of its busiest hour %d items, %d of them open; that hour: %d events", all, len(stands), open, len(hour))
	t.Logf("%-58s %8s %8s %8s", "one event of the busiest hour, in ms", "median", "95th", "mean")
	t.Logf("%-58s %s", "lock to commit, the event alone", alone)
	t.Logf("%-58s %s", "lock to commit, with its live rows", with)
	t.Logf("%-58s %s", "longer", longer)
	t.Logf("%-58s %s", "more work of the processor in the program", own)
	t.Logf("%-58s %s", "more work of the processor in Postgres", postgres)
	t.Logf("%-58s %s", "statements with its live rows", statements)
	t.Logf("%-58s %s", fmt.Sprintf("a batch of %d events of a ledger that joins", eventsAtOnce), batches)

	held := s.Database.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer held.Close()
	var factory int64
	must(conn.QueryRow(t.Context(), "SELECT id FROM cloud.factories WHERE name = 'live'").Scan(&factory))
	var loads lengths
	for range liveLoads {
		began := time.Now()
		l, err := held.LiveOf(t.Context(), factory, false, "")
		must(err)
		book, err := engine.OpenLive(&ledgerless{}, l.LiveHead, l, time.Now, func(engine.Applied, engine.State) []uint64 { return nil })
		must(err)
		_, err = book.Due()
		must(err)
		l.Close()
		loads = append(loads, time.Since(began))
	}
	t.Logf("%-58s %s", "a load of the open items, and what is next", loads)

	cookie := browser.Cookie(at, "satelle-session")
	for _, page := range [][2]string{{"/f/live/", "Active with the menu"}, {"/f/", "the numbers in the list of factories"}} {
		var took, own, postgres lengths
		for i := range liveLoads + 1 {
			before, began := seen.now(conn).own, time.Now()
			spent := spentBy(t, conn)
			r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, at+page[0], nil)
			must(err)
			r.AddCookie(cookie)
			r.Header.Set("Satelle-Sections", "whole")
			got, err := http.DefaultClient.Do(r)
			must(err)
			body, err := io.ReadAll(got.Body)
			got.Body.Close()
			must(err)
			if got.StatusCode != http.StatusOK || page[0] != "/f/" && (strings.Contains(string(body), isRead) || strings.Contains(string(body), "is behind")) {
				t.Fatalf("%s answers %d", page[1], got.StatusCode)
			}
			if i != 0 {
				took, own, postgres = append(took, time.Since(began)), append(own, seen.now(conn).own-before), append(postgres, spentBy(t, conn)-spent)
			}
		}
		t.Logf("%-58s %s", page[1], took)
		t.Logf("%-58s %s", "  work of the processor in the program", own)
		t.Logf("%-58s %s", "  work of the processor in Postgres", postgres)
		if of := own.mean() + postgres.mean(); of > mostForALoad {
			t.Errorf("a load of %s takes %.2f ms of the processor, and docs/LIVE.md allows %.2f", page[1], inMs(of), inMs(mostForALoad))
		}
	}

	rows, err = conn.Query(t.Context(), `SELECT relname, n_live_tup, pg_table_size(relid) >> 10, pg_indexes_size(relid) >> 10, CASE WHEN n_tup_upd = 0 THEN 0 ELSE 100 * n_tup_hot_upd / n_tup_upd END
		FROM pg_stat_user_tables WHERE schemaname = 'cloud' AND relname LIKE 'live%' ORDER BY relname`)
	must(err)
	t.Logf("%-20s %10s %10s %10s %10s", "table", "rows", "KiB", "indexes", "in place %")
	var name string
	var n, size, indexes, hot int64
	_, err = pgx.ForEachRow(rows, []any{&name, &n, &size, &indexes, &hot}, func() error {
		t.Logf("%-20s %10d %10d %10d %10d", name, n, size, indexes, hot)
		return nil
	})
	must(err)

	if longer.at(0.5) > mostLockedAtTheMedian || longer.at(0.95) > mostLockedAt95 {
		t.Errorf("an event locks its factory longer than docs/LIVE.md allows: %s", longer)
	}
	if !seen.counted.Load() {
		t.Log("the processor of Postgres cannot be read here, because it is not a process of this machine")
	}
	if more := own.mean() + postgres.mean(); more > mostProcessor {
		t.Errorf("an event takes %.2f ms more of the processor, and docs/LIVE.md allows %.2f", inMs(more), inMs(mostProcessor))
	}
}

func spentBy(t *testing.T, conn *pgx.Conn) (all time.Duration) {
	t.Helper()
	rows, err := conn.Query(t.Context(), "SELECT pid FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()")
	if err != nil {
		t.Fatal(err)
	}
	pids, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range pids {
		name, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
		text, err := os.ReadFile(fmt.Sprintf("/proc/%d/schedstat", pid))
		if err != nil || !strings.HasPrefix(string(name), "postgres") {
			continue
		}
		spent, err := strconv.ParseInt(strings.Fields(string(text))[0], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		all += time.Duration(spent)
	}
	return all
}

type ledgerless struct{}

func (ledgerless) Read(uint64) ([]ledger.Event, error) { return nil, nil }

func (ledgerless) Append([]ledger.Event) error { return errors.New("nothing is written") }
