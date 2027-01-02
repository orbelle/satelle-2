package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	soon  = 5 * time.Second
	turns = "instr(hex(zeroblob(140000 + %[1]s %% 2)), hex(zeroblob(70000)) || '1')"
)

var toldToEnd = map[string]syscall.Signal{"TERM": syscall.SIGTERM, "INT": syscall.SIGINT}

func (w *world) onLedger(text string) {
	w.t.Helper()
	db, err := sql.Open("sqlite", "file:"+w.path("runtime/ledger.db")+"?mode=rw")
	w.must(err)
	defer db.Close()
	_, err = db.Exec(text)
	w.must(err)
}

func (w *world) usedBy(pid int) (used time.Duration) {
	w.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	w.must(err)
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	for _, field := range fields[11:13] {
		ticks, err := strconv.Atoi(field)
		w.must(err)
		used += time.Duration(ticks) * time.Second / 100
	}
	return used
}

type use struct {
	user, system, ran      time.Duration
	minor, major           int
	voluntary, involuntary int
}

func (u use) String() string {
	return fmt.Sprintf("%s user, %s system, ran for %s, %d minor and %d major page faults, %d voluntary and %d involuntary context switches",
		u.user, u.system, u.ran, u.minor, u.major, u.voluntary, u.involuntary)
}

func (w *world) useOf(pid int) (u use) {
	w.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	w.must(err)
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	number := func(text string) int {
		n, err := strconv.Atoi(text)
		w.must(err)
		return n
	}
	ticks := func(at int) time.Duration { return time.Duration(number(fields[at])) * time.Second / 100 }
	var now unix.Timespec
	w.must(unix.ClockGettime(unix.CLOCK_BOOTTIME, &now))
	u = use{user: ticks(11), system: ticks(12), minor: number(fields[7]), major: number(fields[9])}
	u.ran = (time.Duration(now.Nano()) - ticks(19)).Round(10 * time.Millisecond)
	threads, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/status", pid))
	w.must(err)
	for _, thread := range threads {
		status, err := os.ReadFile(thread)
		if err != nil {
			continue
		}
		for line := range strings.Lines(string(status)) {
			switch name, value, _ := strings.Cut(line, ":"); name {
			case "voluntary_ctxt_switches":
				u.voluntary += number(strings.TrimSpace(value))
			case "nonvoluntary_ctxt_switches":
				u.involuntary += number(strings.TrimSpace(value))
			}
		}
	}
	return u
}

func (w *world) hasOpen(p *testutil.Program, path string) bool {
	open, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", p.Cmd.Process.Pid))
	return slices.ContainsFunc(open, func(fd string) bool {
		to, _ := os.Readlink(fd)
		return to == path
	})
}

func (w *world) worksOn(p *testutil.Program, file string) {
	w.t.Helper()
	pid := p.Cmd.Process.Pid
	path := w.path("runtime/" + file)
	w.until(file+" is open", func() bool {
		p.Alive()
		return w.hasOpen(p, path)
	})
	before := w.usedBy(pid)
	w.until("the command works on "+file, func() bool {
		p.Alive()
		return w.usedBy(pid)-before > time.Second/2
	})
}

func (w *world) toldToEnd(cmd *exec.Cmd, file string, told syscall.Signal) (said string) {
	w.t.Helper()
	p := testutil.Start(w.t, cmd)
	w.worksOn(p, file)
	w.endsWhenTold(p, told)
	return p.Said()
}

func (w *world) endsWhenTold(p *testutil.Program, told syscall.Signal) {
	w.t.Helper()
	cmd := p.Cmd
	w.must(cmd.Process.Signal(told))
	late := time.AfterFunc(soon, func() { cmd.Process.Kill() })
	defer late.Stop()
	p.Wait()
	switch s := cmd.ProcessState; {
	case !s.Exited():
		w.t.Errorf("%q had not ended %s after %s: %v", cmd.Args[1:], soon, told, s)
	case s.ExitCode() == 0:
		w.t.Errorf("%q was ended by %s and exits with 0", cmd.Args[1:], told)
	}
}

func (w *world) readsForever(which string) {
	w.t.Helper()
	w.t.Cleanup(func() {
		if w.t.Failed() {
			w.readsAsBefore()
		}
	})
	w.onLedger("ALTER TABLE events RENAME TO kept; CREATE TABLE events (sequence INTEGER PRIMARY KEY, held TEXT, event TEXT AS (held)); " +
		"INSERT INTO events (sequence, held) SELECT sequence, event FROM kept; DROP INDEX IF EXISTS events_subject; DROP INDEX IF EXISTS events_operation; " +
		"CREATE INDEX events_subject ON events(json_extract(event, '$.Subject')); CREATE INDEX events_operation ON events(json_extract(event, '$.Operation')); PRAGMA writable_schema = ON; " +
		"UPDATE sqlite_schema SET sql = replace(sql, 'AS (held)', 'AS (CASE WHEN " + which + " AND " + strings.ReplaceAll(fmt.Sprintf(turns, "sequence"), "'", "''") + " THEN NULL ELSE held END)') WHERE name = 'events'")
}

func (w *world) readsAsBefore() {
	w.t.Helper()
	w.onLedger("CREATE TABLE IF NOT EXISTS kept AS SELECT * FROM events; DROP TABLE events; ALTER TABLE kept RENAME TO events")
}

func TestACommandThatIsToldToEndWhileItReadsTheLedgerEndsSoonAndRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("A story", "a text")
	before := w.entries("", "")
	w.losesItsState()
	w.readsForever("1")
	stories := question(`"stories":{}`)
	t.Run("while it reads", func(t *testing.T) {
		for name, told := range toldToEnd {
			for _, args := range [][]string{
				{"story", "ls"}, {"story", "show", id}, {"status"}, {"log"}, {"brief"}, {"doctor"},
				{"query", stories}, {"query", fromEvent(1)}, {"query", "--follow", stories}, {"query", "--wait", "1h", stories},
				{"hold", id, "wait"}, {"join", nowhere, "--as", "lead", "--no-service"},
			} {
				t.Run(name+" "+strings.Join(args, " "), func(t *testing.T) {
					t.Parallel()
					one := *w
					one.t = t
					one.env = append(slices.Clone(w.env), "XDG_CONFIG_HOME="+t.TempDir())
					one.toldToEnd(one.command(args...), "ledger.db", told)
				})
			}
		}
	})
	w.readsAsBefore()
	if after := w.entries("", ""); !reflect.DeepEqual(after, before) {
		t.Errorf("the ledger held\n%+v\nand holds\n%+v", before, after)
	}
	w.ok("hold", id, "wait")
	if n := len(w.entries("", "")); n != len(before)+1 {
		t.Errorf("a hold after them leaves %d events, and there were %d", n, len(before))
	}
}

func TestACommandThatIsToldToEndWhileItWritesTheStateLeavesARightOne(t *testing.T) {
	t.Parallel()
	w := newNoted(t)
	w.ok("status")
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "sto", 3, "said", false)
		g.adds(300, "host.checked", "", "", "it is so")
	})
	for name, told := range toldToEnd {
		w.onState(func(db *sql.DB) error {
			_, err := db.Exec("CREATE TRIGGER slow AFTER INSERT ON head BEGIN SELECT " + fmt.Sprintf(turns, "NEW.sequence") + "; END")
			return err
		})
		said := w.toldToEnd(w.command("status"), "state.db", told)
		if !strings.Contains(said, "sto_00000002") {
			t.Errorf("status was ended by %s before it wrote the state, so this shows nothing:\n%s", name, said)
		}
		w.onState(func(db *sql.DB) error {
			_, err := db.Exec("DROP TRIGGER slow")
			return err
		})
	}
	reads := [][]string{{"story", "ls"}, {"status"}}
	var kept []any
	for _, args := range reads {
		kept = append(kept, w.shows(args))
	}
	w.losesItsState()
	for i, args := range reads {
		if anew := w.shows(args); !reflect.DeepEqual(kept[i], anew) {
			t.Errorf("after the write was ended %v shows\n%v\nand of the whole ledger\n%v", args, kept[i], anew)
		}
	}
}

func TestACommandThatCannotReadTheLedgerToItsEndFailsAndPrintsNoWholeJSON(t *testing.T) {
	t.Parallel()
	w := newNoted(t)
	const id, tagged = "sto_00000000", 12
	broken := 0
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "sto", 1, "said", false)
		g.adds(tagged, engine.OpTagged, id, "first", strings.Repeat("x", 20<<10))
		broken = len(g.events)
		g.adds(1, "host.checked", "", "", "it is so")
	})
	w.losesItsState()
	w.ok("status")
	w.onLedger(fmt.Sprintf("DROP TRIGGER events_fixed; UPDATE events SET event = json_set(event, '$.At', 7) WHERE sequence = %d", broken))
	for _, args := range [][]string{{"query", question(`"stories":{},"events":{"give":["evidence"]}`)}, {"log", id, "--json"}} {
		out, err := w.command(args...).Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || len(exit.Stderr) == 0 {
			t.Errorf("%q ends with %v", args, err)
		}
		if len(out) == 0 || json.Valid(out) {
			t.Errorf("%q prints %d bytes, and whether they are whole JSON is %t", args, len(out), json.Valid(out))
		}
	}
}
