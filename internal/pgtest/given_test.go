package pgtest_test

import (
	"bytes"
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
	case "leaves":
		d := cloudtest.Migrated(t)
		cloudtest.Exec(t, d.Owner, "CREATE ROLE "+d.ServerRole+"_more", "GRANT "+d.HubRole+" TO "+d.ServerRole+"_more")
		s := pgtest.Shared(t)
		name, err := s.Name()
		must(t, err)
		must(t, s.Make(t.Context(), "CREATE DATABASE "+name, "CREATE ROLE "+name+"_server"))
		fmt.Println(made + name)
	case "waits":
		cloudtest.Empty(t)
		t.Run("another", func(t *testing.T) { cloudtest.Empty(t) })
		fmt.Println(made + "both")
	}
}

func TestATestWaitsUntilTheServerHasRoomForItsDatabase(t *testing.T) {
	t.Parallel()
	d := cloudtest.Empty(t)
	name := strings.TrimSuffix(d.ServerRole, "_server")
	others := cloudtest.Connect(t, d.Owner)
	defer others.Close(context.Background())
	_, err := others.Exec(t.Context(), "SELECT pg_advisory_lock($1::int, n) FROM generate_series(1, current_setting('max_connections')::int) n", pgtest.Places)
	must(t, err)

	run := onGiven(t, "TestAPackageOnAGivenServer", apart+"=waits", pgtest.Env+"="+d.Owner)
	var out bytes.Buffer
	run.Stdout, run.Stderr = &out, &out
	must(t, run.Start())
	ended := make(chan error, 1)
	go func() { ended <- run.Wait() }()
	defer run.Process.Kill()
	testutil.Until(t, 50*time.Millisecond, "the run looks for a place", func() bool {
		select {
		case err := <-ended:
			t.Fatalf("the run did not wait: %v\n%s", err, out.String())
		default:
		}
		return count(t, "SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND query LIKE '%pg_try_advisory_lock%'", name) > 0
	}, nil)
	if n := count(t, `SELECT count(*) FROM pg_locks l JOIN pg_database own ON own.oid = l.database AND own.datname = $1
		JOIN pg_database d ON strpos(d.datname, lpad(to_hex(l.classid::bigint), 8, '0') || lpad(to_hex(l.objid::bigint), 8, '0')) > 0
		WHERE l.locktype = 'advisory' AND l.objsubid = 1`, name); n != 0 {
		t.Errorf("the run that waits has %d databases", n)
	}

	_, err = others.Exec(t.Context(), "SELECT pg_advisory_unlock($1::int, 1)", pgtest.Places)
	must(t, err)
	if err := <-ended; err != nil || !strings.Contains(out.String(), made+"both") {
		t.Errorf("the run with one free place failed: %v\n%s", err, out.String())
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
