package pgtest

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func opened(t *testing.T, address string) *Server {
	t.Helper()
	s, err := Open(t.Context(), address)
	must(t, err)
	t.Cleanup(func() { _ = s.conn.Close(context.Background()) })
	return s
}

func filled(t *testing.T, s *Server) (name string) {
	t.Helper()
	name, err := s.Name()
	must(t, err)
	must(t, s.Make(t.Context(), "CREATE DATABASE "+name, "CREATE ROLE "+name+"_server", "CREATE ROLE "+name+"_hub", "GRANT "+name+"_hub TO "+name+"_server"))
	return name
}

func on(t *testing.T, address, database string) string {
	t.Helper()
	u, err := url.Parse(address)
	must(t, err)
	u.Path = "/" + database
	return u.String()
}

func read(t *testing.T, s *Server, query string) []string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.column(t.Context(), query)
	must(t, err)
	return all
}

func ofRun(t *testing.T, s *Server, run string) []string {
	t.Helper()
	all := read(t, s, "SELECT datname FROM pg_database UNION ALL SELECT rolname FROM pg_roles ORDER BY 1")
	return slices.DeleteFunc(all, func(name string) bool { return !strings.Contains(name, run) })
}

func dead(t *testing.T, s, watch *Server) {
	t.Helper()
	must(t, s.conn.Close(t.Context()))
	testutil.Until(t, 20*time.Millisecond, "the server has seen that the run is gone", func() bool {
		watch.mu.Lock()
		defer watch.mu.Unlock()
		live, err := watch.live(t.Context())
		must(t, err)
		return !slices.Contains(live, s.run)
	}, nil)
}

func TestTwoRunsAtOnceLeaveEachOtherAlone(t *testing.T) {
	t.Parallel()
	s := Shared(t)
	first := opened(t, s.Address)
	name := filled(t, first)
	between, err := s.Name()
	must(t, err)
	t.Cleanup(func() {
		if err := s.Remove(context.Background(), between); err != nil {
			t.Error(err)
		}
	})
	must(t, s.Make(t.Context(), "CREATE DATABASE "+between))
	second := opened(t, on(t, s.Address, between))
	must(t, second.Close(t.Context()))
	conn, err := pgx.Connect(t.Context(), on(t, s.Address, name))
	if err != nil {
		t.Fatalf("the database of a run is gone when another has ended: %v", err)
	}
	must(t, conn.Close(t.Context()))
	if got, want := ofRun(t, s, first.run), []string{name, name + "_hub", name + "_server"}; !slices.Equal(got, want) {
		t.Errorf("after another run there are %q, not %q", got, want)
	}
	must(t, first.Close(t.Context()))
	if left := ofRun(t, s, first.run); len(left) != 0 {
		t.Errorf("a run that ended leaves %q", left)
	}
}

func TestOnlyATestInsideOneThatHasRoomSharesItsRoom(t *testing.T) {
	t.Parallel()
	s := Shared(t)
	database, err := s.Name()
	must(t, err)
	t.Cleanup(func() {
		if err := s.Remove(context.Background(), database); err != nil {
			t.Error(err)
		}
	})
	must(t, s.Make(t.Context(), "CREATE DATABASE "+database))
	run := opened(t, on(t, s.Address, database))
	run.Places = 2
	takes := func(test string) *place {
		t.Helper()
		p, err := run.take(t.Context(), test)
		must(t, err)
		return p
	}
	one, two := takes("TestA/one"), takes("TestA/two")
	if one == nil || two == nil || one == two {
		t.Fatalf("two tests side by side have the places %v and %v", one, two)
	}
	if p := takes("TestA/one/inside"); p != one {
		t.Errorf("a test inside another has the place %v, not %v", p, one)
	}
	if p := takes("TestA/onemore"); p != nil {
		t.Errorf("with no place left a test gets %v", p)
	}
	must(t, run.leave(t.Context(), one))
	if p := takes("TestB"); p != nil {
		t.Errorf("a place that is still used is given to another test: %v", p)
	}
	must(t, run.leave(t.Context(), one))
	if p := takes("TestB"); p == nil || p.number != one.number {
		t.Errorf("a place that was given back is not given to the next test: %v", p)
	}
	run.Places = 8
	var more []*place
	for i := range run.Places - 2 {
		more = append(more, takes(fmt.Sprint("TestC", i)))
	}
	for _, p := range more {
		must(t, run.leave(t.Context(), p))
	}
	if left := read(t, run, "SELECT objid::text FROM pg_locks WHERE locktype = 'advisory' AND objsubid = 2 AND pid = pg_backend_pid()"); len(left) != 2 {
		t.Errorf("a run with two places in use keeps the places %v from other runs", left)
	}
}

func TestRunsThatRemoveTheSameLeftoversAtOnceAllStart(t *testing.T) {
	t.Parallel()
	s := Shared(t)
	killed := opened(t, s.Address)
	for range 3 {
		filled(t, killed)
	}
	dead(t, killed, s)
	type start struct {
		s   *Server
		err error
	}
	starts := make(chan start)
	for range 4 {
		go func() {
			s, err := Open(t.Context(), s.Address)
			starts <- start{s, err}
		}()
	}
	for range 4 {
		next := <-starts
		if next.err != nil {
			t.Errorf("a run did not start: %v", next.err)
			continue
		}
		if err := next.s.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}
	if left := ofRun(t, s, killed.run); len(left) != 0 {
		t.Errorf("four runs leave %q of the one before", left)
	}
}

func TestWhatNoTestMadeStaysOnTheServer(t *testing.T) {
	t.Parallel()
	NeedsContainer(t)
	address, stop, err := Start(t.Context())
	must(t, err)
	t.Cleanup(func() { stop(0, nil) })
	watch := opened(t, address)
	const rows = `SELECT 'database ' || datname || ' ' || xmin FROM pg_database UNION ALL SELECT 'role ' || rolname || ' ' || xmin FROM pg_authid ORDER BY 1`
	for _, name := range []string{"satelle_test_notes", "cloud_0123", "satelle_test_0123456789abcdef", "satelle_test_0123456789abcdef_01234567_", "my_satelle_test_0123456789abcdef_01234567"} {
		must(t, watch.Make(t.Context(), "CREATE DATABASE "+name, "CREATE ROLE "+name))
	}
	before := read(t, watch, rows)
	killed := opened(t, address)
	filled(t, killed)
	dead(t, killed, watch)
	next := opened(t, address)
	must(t, next.Close(t.Context()))
	after := read(t, watch, rows)
	if !slices.Equal(before, after) {
		t.Errorf("the server held\n%s\nand now holds\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
}

func TestOnlyTheNameOfARunIsTakenForOne(t *testing.T) {
	t.Parallel()
	const run = "0123456789abcdef"
	for name, want := range map[string][2]string{
		"satelle_test_" + run + "_01234567":              {run, ""},
		"satelle_test_" + run + "_01234567_server":       {"", run},
		"satelle_test_" + run + "_01234567_server_maker": {"", run},
		"satelle_test_" + run + "_01234567_":             {},
		"satelle_test_" + run + "_01234567\n":            {},
		"satelle_test_" + run + "_01234567_a b":          {},
		"satelle_test_" + run + "_0123456":               {},
		"satelle_test_" + run:                            {},
		"satelle_test_0123456789ABCDEF_01234567":         {},
		"satelle_test_notes":                             {},
		"my_satelle_test_" + run + "_01234567":           {},
		"cloud_0123":                                     {},
		"postgres":                                       {},
	} {
		if got := [2]string{runOf(name, false), runOf(name, true)}; got != want {
			t.Errorf("as a database and as a role %q is of the runs %q, not %q", name, got, want)
		}
	}
}
