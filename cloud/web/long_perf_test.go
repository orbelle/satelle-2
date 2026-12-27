//go:build perf

package web_test

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestThePagesOfALargeFactoryAnswerInTimeAC1(t *testing.T) {
	l := newLarge(t, manyEvents, manyStories)
	best := func(path string, before func()) time.Duration {
		t.Helper()
		least := time.Hour
		for range 3 {
			before()
			began := time.Now()
			got := l.fetch(path, "")
			least = min(least, time.Since(began))
			if got.status != http.StatusOK {
				t.Fatalf("AC1: %s answers %d", path, got.status)
			}
		}
		return least
	}
	first := best("/f/north/", l.restart)
	t.Logf("AC1: after a start the first page takes %s", first)
	if first > 10*time.Second {
		t.Errorf("AC1: after a start the first page takes %s", first)
	}
	var slowest time.Duration
	for _, path := range slices.Sorted(maps.Keys(routes)) {
		took := best(path, func() {})
		slowest = max(slowest, took)
		if took > 100*time.Millisecond {
			t.Errorf("AC1: %s takes %s", path, took)
		}
	}
	t.Logf("AC1: the slowest page after the first takes %s", slowest)
}

func TestPerformanceOfALargeFactoryAnswersWithinASecond(t *testing.T) {
	l := newLarge(t, 2*manyEvents, manyStories)
	f := &factory{t: t, kept: l.events}
	book, err := engine.Open(&f.kept, "nuc", time.Now)
	f.must(err)
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	set.Depends = engine.Depends{Tag: "after", MetBy: []string{"binned", "printed"}}
	set.Rules.Faults = []string{"verse"}
	set.Rules.Help = []string{"limbo"}
	_, err = book.Apply(set, patron)
	f.must(err)
	for i := range 100 {
		f.must(book.Move(fmt.Sprintf("sto_%08x", 4*i+1), "binned", "", "no", patron))
	}
	cloudtest.Hold(t, l.Server, l.id, f.kept[len(l.events):])
	if got := l.fetch("/f/north/", ""); got.status != http.StatusOK {
		t.Fatalf("the first page answers %d", got.status)
	}
	const path = "/f/north/performance/repository-north?days=28"
	ask := func(when string) {
		t.Helper()
		began := time.Now()
		got := l.fetch(path, "")
		took := time.Since(began)
		t.Logf("%s, with %d events, the page takes %s", when, len(f.kept), took)
		if got.status != http.StatusOK || took > time.Second || !strings.Contains(got.body, "<span>100</span>") {
			t.Errorf("%s the page answers %d after %s:\n%s", when, got.status, took, got.body)
		}
	}
	ask("asked for the first time")
	ask("asked again")
	head := len(f.kept)
	f.must(book.Describe("sto_00000000", "verse", nil, patron))
	cloudtest.Hold(t, l.Server, l.id, f.kept[head:])
	ask("after a new event")
}

func heap() int64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func binned(t *testing.T, rounds int, said string) []ledger.Event {
	t.Helper()
	f := &factory{t: t, kept: lived(t, 0, 0, 3)[:1]}
	var err error
	f.book, err = engine.Open(&f.kept, "nuc", time.Now)
	f.must(err)
	f.must(f.book.Create("sto_1", engine.Created{Title: "The title of a story", Text: strings.Repeat("The text of a story. ", 70), Revision: engine.Revision{ID: "rev"}}, patron))
	f.answer(engine.Passed, "", machine)
	f.next()
	for round := range rounds {
		if round == rounds-1 {
			said = "it does not scan"
		}
		f.answer(engine.Passed, "", machine)
		f.answer(engine.Failed, said, machine)
		f.next()
		f.must(f.book.Move("sto_1", "inking", "", "once more", patron))
	}
	f.must(f.book.Move("sto_1", "binned", "", "it is over", patron))
	return f.kept
}

func evidenceOf(life []ledger.Event) (size int) {
	for _, e := range life[1:] {
		size += len(e.Evidence)
	}
	return size
}

func heavy(t *testing.T, rounds, size int) []ledger.Event {
	t.Helper()
	const said = "What a gate said. "
	least := evidenceOf(binned(t, rounds, ""))
	each := (evidenceOf(binned(t, rounds, strings.Repeat(said, 100))) - least) / 100
	return binned(t, rounds, strings.Repeat(said, (size-least)/each+1))
}

func (l *large) lives(items int, life []ledger.Event) {
	l.t.Helper()
	var part []ledger.Event
	size, last := 0, l.events[len(l.events)-1]
	hold := func() {
		cloudtest.Hold(l.t, l.Server, l.id, part)
		part, size = nil, 0
	}
	for i := range items {
		for _, e := range life[1:] {
			e.Subject = fmt.Sprintf("sto_%08x", i)
			last = ledger.Append([]ledger.Event{last}, e)[1]
			part, size = append(part, last), size+len(e.Evidence)
			if len(part) == 1000 || size > 8<<20 {
				hold()
			}
		}
	}
	hold()
	l.events = []ledger.Event{last}
}

func (l *large) opens(when string) cost {
	l.t.Helper()
	began := time.Now()
	got := l.ask("/f/north/", routes["/f/north/"], "")
	l.t.Logf("%s the page takes %s and reads %d rows", when, time.Since(began), got.rows)
	if got.status != http.StatusOK {
		l.t.Fatalf("%s the page answers %d", when, got.status)
	}
	return got
}

func TestTheEvidenceOfEndedItemsTakesNoMemory(t *testing.T) {
	const items, events = 50, 20_000
	small := binned(t, 2, "")
	perRound := len(binned(t, 3, "")) - len(small)
	rounds := (events/items-len(small))/perRound + 2
	light := binned(t, rounds, "")
	const more = 300 << 20
	var held []int64
	for _, life := range [][]ledger.Event{light, heavy(t, rounds, evidenceOf(light)+more/items)} {
		l := largeOf(t, life[:1])
		l.lives(items, life)
		before := heap()
		l.opens("after a start")
		held = append(held, heap()-before)
		t.Logf("%d items with %d events and %d bytes of evidence take %d bytes", items, items*(len(life)-1), items*evidenceOf(life), held[len(held)-1])
	}
	if held[1]-held[0] > 10<<20 {
		t.Errorf("%d bytes more of evidence take %d bytes more of memory", more, held[1]-held[0])
	}
}

func peak(t *testing.T) int {
	t.Helper()
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	var kb int
	if _, err := fmt.Sscanf(string(regexp.MustCompile(`VmHWM:.*`).Find(status)), "VmHWM: %d kB", &kb); err != nil {
		t.Fatal(err)
	}
	return kb << 10
}

func TestALargeLedgerIsShownWithinTheMemoryOfTheServer(t *testing.T) {
	const whole, items, most = 402 << 20, 400, 768 << 20
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	const rounds = 25
	life := heavy(t, rounds, whole/items)
	l := largeOf(t, life[:1])
	l.lives(items, life)
	size := int(l.events[0].Sequence)
	life = nil
	debug.FreeOSMemory()
	if err := os.WriteFile("/proc/self/clear_refs", []byte("5"), 0); err != nil {
		t.Fatal(err)
	}
	before := heap()
	if got := l.opens("after a start"); got.rows < size {
		t.Errorf("the first page read %d rows of a ledger of %d", got.rows, size)
	}
	if used := peak(t); used > most {
		t.Errorf("the first page took %d bytes of memory, and may take %d", used, most)
	} else {
		t.Logf("the first page took %d bytes of memory", used)
	}
	held := heap() - before
	quiet := l.opens("with nothing new")
	for range 3 {
		l.events = ledger.Append(l.events, l.events[len(l.events)-1])
	}
	cloudtest.Hold(t, l.Server, l.id, l.events[1:])
	if got := l.opens("after three events"); got.rows > quiet.rows+3 {
		t.Errorf("after three events the page read %d rows, and with nothing new %d", got.rows, quiet.rows)
	}
	t.Logf("the factory takes %d bytes", held)
	for limit, again := range map[int64]bool{held * 3 / 2: false, held / 2: true} {
		l.Kept = limit
		l.restart()
		l.opens("after a start")
		if got := l.opens(fmt.Sprintf("with a limit of %d", limit)); got.rows >= size != again {
			t.Errorf("with a limit of %d bytes for the %d that are held, the second page read %d rows", limit, held, got.rows)
		}
	}
}
