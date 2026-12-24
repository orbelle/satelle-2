package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	noteFlow = "name = \"note\"\nstart = \"first\"\n\n[steps.first]\npass = \"over\"\nperson = \"owner\"\n\n[steps.over]\nend = true\n\n[[route]]\nfrom = [\"*\"]\nto = \"over\"\n"
	noise    = 64 << 10
)

type grown struct {
	*world
	by     engine.Actor
	events []ledger.Event
}

func (g *grown) Read(after uint64) ([]ledger.Event, error) { return g.events[after:], nil }

func (g *grown) Append(events []ledger.Event) error {
	g.events = append(g.events, events...)
	return nil
}

func (w *world) grow(do func(g *grown, b *engine.Book)) {
	w.t.Helper()
	u, err := user.Current()
	w.must(err)
	store, err := host.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	g := &grown{world: w, by: engine.Actor{Name: u.Username, Kind: ledger.KindPerson}}
	g.events, err = store.Read(0)
	w.must(err)
	n := len(g.events)
	b, err := engine.Open(g, "host", time.Now)
	w.must(err)
	do(g, b)
	w.must(store.Append(g.events[n:]))
}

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
	cmd := exec.Command("sh", append([]string{"-c", `"$@" > /dev/null && cat /proc/$$/io`, "sh", w.program}, args...)...)
	cmd.Dir, cmd.Env = w.factory, w.env
	out, err := cmd.CombinedOutput()
	found := readBytes.FindSubmatch(out)
	if err != nil || found == nil {
		w.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	n, err := strconv.Atoi(string(found[1]))
	w.must(err)
	return n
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
	all := append(reads("sto_00000001"), []string{"log"})
	before := w.readsIn(all)
	const size = 6 << 20
	w.grow(func(g *grown, _ *engine.Book) {
		g.adds(size/8192, "host.checked", "", "", strings.Repeat("x", 4096))
		g.adds(size/8192, engine.OpTagged, "old_00000001", "over", strings.Repeat("y", 4096))
	})
	after := w.readsIn(all)
	for _, args := range reads("sto_00000001") {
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
