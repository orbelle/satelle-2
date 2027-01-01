package main

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	noteFlow = "name = \"note\"\nstart = \"first\"\n\n[steps.first]\npass = \"over\"\nperson = \"owner\"\n\n[steps.over]\nend = true\n\n[[route]]\nfrom = [\"*\"]\nto = \"over\"\n"
	noise    = 64 << 10
)

func (g *grown) notes(b *engine.Book, prefix string, n int, text string, end bool) {
	g.t.Helper()
	for i := range n {
		id := fmt.Sprintf("%s_%08d", prefix, i)
		g.must(b.Create(id, engine.Created{Title: "note " + id, Text: text, Category: "note", Repository: "child"}, g.by))
		if end {
			g.must(b.Move(id, "over", "", "it is said", g.by))
		}
	}
}

func (g *grown) adds(n int, operation, subject, station, reason string) {
	g.t.Helper()
	evidence, err := json.Marshal(struct{ Reason string }{reason})
	g.must(err)
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for range n {
		g.events = ledger.Append(g.events, ledger.Event{At: at, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: operation, Subject: subject, Station: station, Evidence: string(evidence)})
	}
}

func newNoted(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.write(w.path("workflows/note.toml"), noteFlow)
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"note\"\nworkflow = \"note\"\n\n[depends]")
	w.commit(w.factory, "Notes")
	w.ok("apply")
	return w
}

var readBytes = regexp.MustCompile(`(?m)^rchar: (\d+)$`)

func (w *world) bytesOf(args ...string) int {
	w.t.Helper()
	read, out, err := w.counted(w.env, args...)
	if err != nil {
		w.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return read
}

func (w *world) counted(env []string, args ...string) (read int, out string, err error) {
	w.t.Helper()
	counts, err := os.CreateTemp(w.t.TempDir(), "io")
	w.must(err)
	defer counts.Close()
	cmd := exec.Command("sh", append([]string{"-c", `"$@"; code=$?; cat /proc/$$/io >&3; exit $code`, "sh", w.program}, args...)...)
	cmd.Dir, cmd.Env, cmd.ExtraFiles = w.factory, env, []*os.File{counts}
	var said, fault bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &fault
	ended := cmd.Run()
	data, err := os.ReadFile(counts.Name())
	w.must(err)
	found := readBytes.FindSubmatch(data)
	if found == nil {
		w.t.Fatalf("%v: %v\n%s%s", args, ended, said.String(), fault.String())
	}
	read, err = strconv.Atoi(string(found[1]))
	w.must(err)
	if ended != nil {
		return read, fault.String(), ended
	}
	return read, said.String(), nil
}

func (w *world) readsIn(of [][]string) map[string]int {
	w.t.Helper()
	for _, args := range of {
		w.bytesOf(args...)
	}
	read := map[string]int{}
	for _, args := range of {
		read[strings.Join(args, " ")] = w.bytesOf(args...)
	}
	return read
}

func reads(id string) [][]string {
	return [][]string{{"story", "ls"}, {"story", "show", id}, {"status"}, {"log", id}}
}

func TestReadingAListAStatusOrTheLogOfOneStoryReadsNoMoreOfALongerLedger(t *testing.T) {
	t.Parallel()
	w := newNoted(t)
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "sto", 5, "said", false)
		g.notes(b, "old", 5, "said", true)
	})
	const parts = `"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"machines":{},"events":{"where":{"item":"sto_00000001"}}`
	one := append(reads("sto_00000001"), []string{"query", question(parts)})
	all := append(slices.Clone(one), []string{"log"})
	waits := func() int { return w.bytesOf("query", "--wait", "0s", since(w.query(question(parts)), parts)) }
	before, waited := w.readsIn(all), waits()
	const size = 6 << 20
	w.grow(func(g *grown, _ *engine.Book) {
		g.adds(size/8192, "host.checked", "", "", strings.Repeat("x", 4096))
		g.adds(size/8192, engine.OpTagged, "old_00000001", "over", strings.Repeat("y", 4096))
	})
	after := w.readsIn(all)
	if more := waits() - waited; more > noise {
		t.Errorf("a wait from the last event read %d bytes, and %d more of a ledger that is %d bytes longer", waited, more, size)
	}
	for _, args := range one {
		name := strings.Join(args, " ")
		if more := after[name] - before[name]; more > noise {
			t.Errorf("%s read %d bytes, and %d of a ledger that is %d bytes longer", name, before[name], after[name], size)
		}
	}
	if more := after["log"] - before["log"]; more < size {
		t.Errorf("the log of everything read only %d bytes more, so the reads are not counted", more)
	}
}

func TestTheLogOfOneStoryReadsNothingOfOtherStoriesAndAListOnlyASmallRowOfAnEndedOne(t *testing.T) {
	t.Parallel()
	w := newNoted(t)
	w.grow(func(g *grown, b *engine.Book) { g.notes(b, "sto", 5, "said", false) })
	before := w.readsIn(reads("sto_00000001"))
	const stories = 300
	w.grow(func(g *grown, b *engine.Book) { g.notes(b, "old", stories, strings.Repeat("z", 20<<10), true) })
	after := w.readsIn(reads("sto_00000001"))
	for name, most := range map[string]int{"log sto_00000001": noise, "story ls": stories * 2 << 10, "status": stories * 2 << 10, "story show sto_00000001": stories * 2 << 10} {
		if more := after[name] - before[name]; more > most {
			t.Errorf("%s read %d bytes, and %d with %d ended stories more", name, before[name], after[name], stories)
		}
	}
}

func crowd(t *testing.T) {
	t.Helper()
	cmd := exec.Command("sh", "-c", `i=0; while [ $i -lt 1000 ]; do sleep 3600 >/dev/null 2>&1 & i=$((i+1)); done; echo started; wait`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
	})
	if said, err := bufio.NewReader(out).ReadString('\n'); said != "started\n" {
		t.Fatalf("the idle processes are not started: %q, %v", said, err)
	}
}

func TestAChangeReadsNoMoreOfALongerLedger(t *testing.T) {
	t.Parallel()
	type ran struct {
		name string
		read int
	}
	const allowed = 512 << 10
	tried := map[string]bool{}
	reads := func(times int) (all []ran, log int) {
		c := newChanged(t)
		c.grow(func(g *grown, _ *engine.Book) {
			g.adds(200*times, "host.checked", "", "", strings.Repeat("x", 2500))
			g.adds(200*times, engine.OpTagged, longEnded, "over", strings.Repeat("y", 2500))
			for i := range 200 * times {
				g.events = ledger.Append(g.events, ledger.Event{At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked",
					Session: fmt.Sprintf("act %d", i), Evidence: `{"Reason":"` + strings.Repeat("z", 2500) + `"}`})
			}
		})
		c.ok("status")
		log = c.bytesOf("log")
		c.everyChange(func(refused string, env []string, args ...string) string {
			t.Helper()
			read, out, err := c.counted(env, args...)
			if (refused == "") != (err == nil) || !strings.Contains(out, refused) {
				t.Fatalf("%v: %v, and not %q:\n%s", args, err, refused, out)
			}
			tried[called(args)] = true
			all = append(all, ran{called(args), read})
			return strings.TrimSpace(out)
		})
		if missing := c.notRun(tried); len(missing) != 0 {
			t.Errorf("what these commands read is not counted: %q", missing)
		}
		return all, log
	}
	short, before := reads(1)
	crowd(t)
	long, after := reads(10)
	if more := after - before; more < 12<<20 {
		t.Errorf("the log of the longer ledger read only %d bytes more, so the reads are not counted", more)
	}
	if len(short) != len(long) {
		t.Fatalf("%d commands ran on the one ledger, and %d on the other", len(short), len(long))
	}
	for i, c := range short {
		if more := long[i].read - c.read; more > allowed {
			t.Errorf("run %d, %s, read %d bytes, and %d of a ledger with ten times the events", i, c.name, c.read, long[i].read)
		}
	}
}

func (w *world) losesItsState() {
	w.t.Helper()
	for _, end := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(w.path("runtime/state.db" + end)); err != nil && !errors.Is(err, os.ErrNotExist) {
			w.t.Fatal(err)
		}
	}
}

func (w *world) onState(do func(db *sql.DB) error) {
	w.t.Helper()
	db, err := sql.Open("sqlite", "file:"+w.path("runtime/state.db")+"?mode=rw")
	w.must(err)
	defer db.Close()
	w.must(do(db))
}

func (w *world) keepsAnotherForm() {
	w.t.Helper()
	w.ok("status")
	w.onState(func(db *sql.DB) error {
		_, err := db.Exec("UPDATE head SET form = 'another'")
		return err
	})
}

func (w *world) keptForm() (form string) {
	w.t.Helper()
	if _, err := os.Stat(w.path("runtime/state.db")); errors.Is(err, os.ErrNotExist) {
		return ""
	}
	w.onState(func(db *sql.DB) error { return db.QueryRow("SELECT form FROM head").Scan(&form) })
	return form
}

func fromEvent(id int) string {
	return question(fmt.Sprintf(`"events":{"where":{"id":{"min":%d}},"give":["at","did","item","reason"]}`, id))
}

func TestAQuestionThatNeedsNoStateReadsNoMoreOfALongerLedgerWhenTheKeptStateCannotBeUsed(t *testing.T) {
	t.Parallel()
	const size, rows = 6 << 20, 3
	for _, c := range []struct {
		name, form string
		spoils     func(*world)
	}{
		{"state.db is missing", "", (*world).losesItsState},
		{"state.db has another form", "another", (*world).keepsAnotherForm},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newNoted(t)
			w.grow(func(g *grown, b *engine.Book) { g.notes(b, "sto", 5, "said", false) })
			reads := func() (read []int) {
				t.Helper()
				c.spoils(w)
				last := w.query(question(`"events":{"where":{"id":{"min":1}},"give":[],"order":["-id"],"most":1}`)).event(t)
				for _, env := range [][]string{w.env, w.asSession().env} {
					n, out, err := w.counted(env, "query", fromEvent(int(last)-rows+1))
					w.must(err)
					if got := w.answered(strings.TrimSpace(out)); len(got.Parts["events"].Rows) != rows || got.event(t) != last {
						t.Fatalf("it gets %s", out)
					}
					read = append(read, n)
				}
				if form := w.keptForm(); form != c.form {
					t.Errorf("the state is made again, by %q", form)
				}
				return read
			}
			before := reads()
			w.grow(func(g *grown, b *engine.Book) {
				g.adds(size/4096, "host.checked", "", "", strings.Repeat("x", 4096))
				g.adds(rows, "host.checked", "", "", "short")
			})
			for i, after := range reads() {
				if more := after - before[i]; more > noise {
					t.Errorf("caller %d read %d bytes, and %d of a ledger that is %d bytes longer", i, before[i], after, size)
				}
			}
		})
	}
}

func (w *world) readsUntil(done func(), args ...string) (read int) {
	w.t.Helper()
	counts, err := os.CreateTemp(w.t.TempDir(), "io")
	w.must(err)
	defer counts.Close()
	cmd := exec.Command("sh", append([]string{"-c", `trap 'kill -TERM $of' TERM; "$@" & of=$!; wait $of; wait $of; cat /proc/$$/io >&3`, "sh", w.program}, args...)...)
	var said bytes.Buffer
	cmd.Dir, cmd.Env, cmd.ExtraFiles, cmd.Stdout, cmd.Stderr = w.factory, w.env, []*os.File{counts}, &said, &said
	w.must(cmd.Start())
	end := sync.OnceFunc(func() {
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
	})
	w.t.Cleanup(end)
	done()
	end()
	data, err := os.ReadFile(counts.Name())
	w.must(err)
	found := readBytes.FindSubmatch(data)
	if found == nil {
		w.t.Fatalf("%v: what it read is not counted:\n%s", args, said.String())
	}
	read, err = strconv.Atoi(string(found[1]))
	w.must(err)
	return read
}

func TestAStartOfServeOrOfTheServiceReadsNoMoreOfALongerLedger(t *testing.T) {
	t.Parallel()
	const events, size = 300, 12 << 20
	for _, name := range []string{"serve", "service run"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reads := func(each int) int {
				t.Helper()
				w := newWorld(t).small("one", oneCommand)
				w.ok("apply")
				if name != "serve" {
					w.ok("service", "add")
				}
				w.grow(func(g *grown, _ *engine.Book) { g.adds(events, "host.checked", "", "", strings.Repeat("x", each)) })
				w.ok("status")
				id := w.story("A story", "a text", "")
				return w.readsUntil(func() { w.end(id) }, strings.Fields(name)...)
			}
			short, long := reads(10), reads(size/events)
			t.Logf("%d bytes, and %d of the longer ledger", short, long)
			if more := long - short; more > size/2 {
				t.Errorf("until its first step has ended it read %d bytes, and %d more of a ledger that is %d bytes longer", short, more, size)
			}
		})
	}
}
