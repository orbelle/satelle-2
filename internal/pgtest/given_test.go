package pgtest_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	apart = "GO_TEST_ON_A_GIVEN_SERVER"
	made  = "made "
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func onGiven(t *testing.T, tests string, env ...string) *exec.Cmd {
	t.Helper()
	run := exec.Command(os.Args[0], "-test.run=^("+tests+")$", "-test.count=1", "-test.timeout=10m")
	run.Env = append(append(os.Environ(), pgtest.Env+"="+pgtest.Shared(t).Address, pgtest.Container+"="), env...)
	return run
}

func count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), pgtest.Shared(t).Address)
	must(t, err)
	defer conn.Close(context.Background())
	must(t, conn.QueryRow(t.Context(), query, args...).Scan(&n))
	return n
}

func leftOf(t *testing.T, run string) int {
	t.Helper()
	return count(t, "SELECT count(*) FROM (SELECT datname AS name FROM pg_database UNION ALL SELECT rolname FROM pg_roles) s WHERE strpos(name, $1) > 0", run)
}

func runIn(t *testing.T, name string) string {
	t.Helper()
	parts := strings.Split(name, "_")
	if len(parts) < 4 || len(parts[2]) != 16 {
		t.Fatalf("%q names no run", name)
	}
	return parts[2]
}

func TestAPackageOnAGivenServer(t *testing.T) {
	switch os.Getenv(apart) {
	case "clears":
		for _, e := range os.Environ() {
			if name, _, _ := strings.Cut(e, "="); strings.HasPrefix(name, "SATELLE_") {
				must(t, os.Unsetenv(name))
			}
		}
		cloudtest.Migrated(t)
	case "waits":
		makes := func(t *testing.T) {
			var name string
			conn := cloudtest.Connect(t, cloudtest.Empty(t).Owner)
			defer conn.Close(context.Background())
			must(t, conn.QueryRow(t.Context(), "SELECT current_database()").Scan(&name))
			fmt.Println(made + name)
		}
		makes(t)
		t.Run("a second database", makes)
	case "leaves":
		d := cloudtest.Migrated(t)
		cloudtest.Exec(t, d.Owner, "CREATE ROLE "+d.ServerRole+"_more", "GRANT "+d.HubRole+" TO "+d.ServerRole+"_more")
		s := pgtest.Shared(t)
		name, err := s.Name()
		must(t, err)
		must(t, s.Make(t.Context(), "CREATE DATABASE "+name, "CREATE ROLE "+name+"_server"))
		fmt.Println(made + name)
	}
}

func TestAPackageThatClearsItsSettingsStillUsesTheGivenServer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	must(t, os.WriteFile(filepath.Join(dir, "docker"), fmt.Appendf(nil, "#!/bin/sh\necho \"$*\" >> %q\nexit 1\n", calls), 0o755))
	run := onGiven(t, "TestAPackageOnAGivenServer|TestAC3TheDataFolderOfARunningContainerIsATmpfs", apart+"=clears", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := run.CombinedOutput(); err != nil {
		t.Errorf("the tests fail: %v\n%s", err, out)
	}
	if called, err := os.ReadFile(calls); err == nil {
		t.Errorf("docker was called:\n%s", called)
	}
}

func TestARunThatEndedLeavesNoDatabaseAndNoRole(t *testing.T) {
	t.Parallel()
	out, err := onGiven(t, "TestAPackageOnAGivenServer", apart+"=leaves").CombinedOutput()
	_, name, found := strings.Cut(string(out), made)
	if err != nil || !found {
		t.Fatalf("the run failed: %v\n%s", err, out)
	}
	name, _, _ = strings.Cut(name, "\n")
	if n := leftOf(t, runIn(t, name)); n != 0 {
		t.Errorf("the run leaves %d databases and roles", n)
	}
}

func TestATestWaitsUntilTheServerHasRoomForItsDatabase(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	places := cloudtest.Connect(t, d.Owner)
	defer places.Close(context.Background())
	_, err := places.Exec(t.Context(), "SELECT pg_advisory_lock($1::int, n) FROM generate_series(1, $2::int) n", pgtest.PlaceClass, pgtest.Shared(t).Places)
	must(t, err)
	cmd := onGiven(t, "TestAPackageOnAGivenServer", apart+"=waits")
	cmd.Env = append(cmd.Env, pgtest.Env+"="+d.Owner)
	run := testutil.Start(t, cmd)
	var waiting []string
	testutil.Until(t, 20*time.Millisecond, "the run waits for room", func() bool {
		run.Alive()
		rows, err := places.Query(t.Context(), `SELECT lpad(to_hex(l.classid::bigint), 8, '0') || lpad(to_hex(l.objid::bigint), 8, '0')
			FROM pg_locks l JOIN pg_stat_activity a USING (pid) WHERE a.datname = current_database() AND a.pid <> pg_backend_pid()
			AND a.query LIKE '%pg_try_advisory_lock%' AND l.locktype = 'advisory' AND l.objsubid = 1 AND l.granted`)
		must(t, err)
		waiting, err = pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		return len(waiting) == 1
	}, run.Said)
	if n := leftOf(t, waiting[0]); n != 0 {
		t.Errorf("a run that waits for room has made %d databases and roles", n)
	}
	_, err = places.Exec(t.Context(), "SELECT pg_advisory_unlock($1::int, 1)", pgtest.PlaceClass)
	must(t, err)
	if err := run.Wait(); err != nil || strings.Count(run.Said(), made) != 2 {
		t.Errorf("with room for one test the run does not make both of its databases: %v\n%s", err, run.Said())
	}
}

func TestARunThatIsToBeKilled(t *testing.T) {
	if !testutil.ToBeKilled() {
		return
	}
	d := cloudtest.Migrated(t)
	cloudtest.Exec(t, d.Owner, "CREATE ROLE "+d.ServerRole+"_more", "GRANT "+d.HubRole+" TO "+d.ServerRole+"_more")
	testutil.Started(t, d.ServerRole)
}

func TestWhatAKilledRunLeftIsRemovedByTheNext(t *testing.T) {
	t.Parallel()
	run := runIn(t, testutil.Killed(t, onGiven(t, "TestARunThatIsToBeKilled"), syscall.SIGKILL))
	testutil.Until(t, 50*time.Millisecond, "the server has seen that the run is gone", func() bool {
		return count(t, "SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND lpad(to_hex(classid::bigint), 8, '0') || lpad(to_hex(objid::bigint), 8, '0') = $1", run) == 0
	}, nil)
	next, err := pgtest.Open(t.Context(), pgtest.Shared(t).Address)
	must(t, err)
	if n := leftOf(t, run); n != 0 {
		t.Errorf("%d databases and roles of the killed run are there when the next has started", n)
	}
	must(t, next.Close(t.Context()))
}

func TestADatabaseOfASatelleServerIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	refused := func(name, address, want string) {
		t.Helper()
		s, err := pgtest.Open(t.Context(), address)
		if err == nil {
			t.Errorf("%s is taken: %v", name, s.Close(t.Context()))
			return
		}
		if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), cloudtest.Password) || strings.Contains(err.Error(), address) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, d := range map[string]cloudtest.Database{"a database of now": cloudtest.Migrated(t), "a database of v2.3.4": cloudtest.Before(t)} {
		u, err := url.Parse(d.Server)
		must(t, err)
		q := u.Query()
		q.Set("options", "-c default_transaction_read_only=on")
		u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
		refused(name, u.String(), "holds the tables of a Satelle server: nothing was written")
	}
	refused("no URL", "postgres://ann:"+cloudtest.Password+"@127.0.0.1:none/none", pgtest.Env)
	refused("a URL with a wrong setting", "postgres://ann:"+cloudtest.Password+"@127.0.0.1/none?sslmode=none", pgtest.Env)
}
