package main

import (
	"bytes"
	"database/sql"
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

func (w *world) worksOn(p *testutil.Program, file string) {
	w.t.Helper()
	pid := p.Cmd.Process.Pid
	path := w.path("runtime/" + file)
	w.until(file+" is open", func() bool {
		p.Alive()
		open, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", pid))
		return slices.ContainsFunc(open, func(fd string) bool {
			to, _ := os.Readlink(fd)
			return to == path
		})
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
	return p.Said()
}

func TestACommandThatIsToldToEndWhileItReadsTheLedgerEndsSoonAndRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("A story", "a text")
	before := w.entries("", "")
	w.losesItsState()
	w.onLedger("ALTER TABLE events RENAME TO kept; CREATE TABLE events (sequence INTEGER PRIMARY KEY, held TEXT, event TEXT AS (held)); " +
		"INSERT INTO events (sequence, held) SELECT sequence, event FROM kept; PRAGMA writable_schema = ON; " +
		"UPDATE sqlite_schema SET sql = replace(sql, 'AS (held)', 'AS (CASE WHEN " + strings.ReplaceAll(fmt.Sprintf(turns, "sequence"), "'", "''") + " THEN NULL ELSE held END)') WHERE name = 'events'")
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
					one.toldToEnd(one.command(args...), "ledger.db", told)
				})
			}
		}
	})
	w.onLedger("DROP TABLE events; ALTER TABLE kept RENAME TO events")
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
