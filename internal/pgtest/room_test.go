package pgtest

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

const filling = "GO_TEST_FILLS_ITS_DATABASE"

func TestAPackageThatFillsItsDatabase(t *testing.T) {
	how := os.Getenv(filling)
	if how == "" {
		return
	}
	address := Shared(t).Address
	switch how {
	case "statement", "passes":
		err := Fill(t.Context(), address, false)
		if err == nil || !strings.Contains(err.Error(), "No space left on device") {
			t.Fatalf("the database was not filled: %v", err)
		}
		if how == "statement" {
			t.Fatal(err)
		}
	case "ends":
		conn, err := pgx.Connect(t.Context(), address)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(t.Context())
		if err := Fill(t.Context(), address, true); err != nil {
			t.Fatal(err)
		}
		if err := conn.Ping(t.Context()); err != nil {
			t.Fatalf("lost: %v", err)
		}
	case "room":
		t.Fatal("a fault of the test")
	}
}

func TestAPackageThatFailsForLackOfRoomSaysSoInOneLine(t *testing.T) {
	NeedsContainer(t)
	const begins = "no room for the database of the tests: "
	for how, want := range map[string]struct {
		code, lines int
		holds, not  string
	}{
		"statement": {1, 1, "No space left on device", ""},
		"ends":      {1, 1, "lost: ", "No space left"},
		"room":      {1, 0, "a fault of the test", ""},
		"passes":    {0, 0, "PASS", ""},
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			run := exec.Command(os.Args[0], "-test.run=^TestAPackageThatFillsItsDatabase$", "-test.count=1", "-test.timeout=5m")
			run.Env = append(os.Environ(), Env+"=", Container+"=", filling+"="+how)
			b, err := run.CombinedOutput()
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatal(err)
			}
			out, lines := string(b), 0
			for line := range strings.Lines(out) {
				if strings.HasPrefix(line, begins) && strings.Contains(line, " 128 MB") {
					lines++
				}
			}
			if code := run.ProcessState.ExitCode(); code != want.code || lines != want.lines || strings.Count(out, begins) != want.lines {
				t.Errorf("it ended with %d and %d lines, not with %d and %d:\n%s", code, lines, want.code, want.lines, out)
			}
			if !strings.Contains(out, want.holds) || want.not != "" && strings.Contains(out, want.not) {
				t.Errorf("the test did not fail as it should:\n%s", out)
			}
		})
	}
}

func TestOnlyAFullDataFolderCountsAsLackOfRoom(t *testing.T) {
	const at = "2026-12-30 10:11:12.345 UTC [75] "
	for name, c := range map[string]struct {
		log  string
		want bool
	}{
		"a statement":          {at + "ERROR:  could not extend file \"base/5/16384\": No space left on device\n" + at + "HINT:  Check free disk space.\n", true},
		"a write cut short":    {at + "ERROR:  could not extend file \"base/5/16384\": wrote only 4096 of 8192 bytes at block 7\n", true},
		"the end of Postgres":  {at + "PANIC:  could not write to file \"pg_wal/xlogtemp.83\": No space left on device\n", true},
		"a failed recovery":    {at + "LOG:  redo starts at 0/1\n" + at + "FATAL:  could not write to file \"pg_wal/xlogtemp.90\": No space left on device\n", true},
		"nothing":              {"", false},
		"a normal start":       {at + "LOG:  database system is ready to accept connections\n", false},
		"shared memory":        {at + "ERROR:  could not resize shared memory segment \"/PostgreSQL.1\" to 8388608 bytes: No space left on device\n", false},
		"a quoted statement":   {at + "ERROR:  syntax error\n" + at + "STATEMENT:  SELECT ': No space left on device\n", false},
		"its following lines":  {at + "STATEMENT:  SELECT\n\tERROR:  could not extend file \"a\": No space left on device\n", false},
		"words inside a value": {at + "ERROR:  relation \"x: No space left on device\" does not exist\n", false},
	} {
		if got := outOfRoom(c.log); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
