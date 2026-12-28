//go:build perf

package web_test

import (
	"fmt"
	"maps"
	"math"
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
	l := largeOf(t, grown(t, manyEvents/36, 36, 900, time.Now()))
	best := func(path string, before func()) time.Duration {
		t.Helper()
		least := time.Hour
		for range 3 {
			before()
			began := time.Now()
			got := l.fetch(path, "")
			least = min(least, time.Since(began))
			if !itself(got) {
				t.Fatalf("AC1: %s answers %d:\n%s", path, got.status, got.body)
			}
		}
		return least
	}
	first := best("/f/north/", l.restart)
	t.Logf("AC1: after a start the first page takes %s", first)
	if first > 2*time.Second {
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
	book, err := engine.Open(&f.kept, "nut", time.Now)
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
	f := &factory{t: t, kept: lived(t, 0, 0, 3, everyPage)[:1]}
	var err error
	f.book, err = engine.Open(&f.kept, "nut", time.Now)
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
		id := fmt.Sprintf("sto_%08x", i)
		if i == items-1 {
			id = "sto_e0000001"
		}
		for _, e := range life[1:] {
			e.Subject = id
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

func (l *large) adds(id string, life []ledger.Event) {
	l.t.Helper()
	all := l.events[len(l.events)-1:]
	for _, e := range life[1:] {
		e.Subject = id
		all = ledger.Append(all, e)
	}
	cloudtest.Hold(l.t, l.Server, l.id, all[1:])
	l.events = all[len(all)-1:]
}

func (l *large) opens(when string) cost {
	l.t.Helper()
	began := time.Now()
	got := l.ask("/f/north/", routes["/f/north/"], "")
	l.t.Logf("%s the page takes %s and reads %d rows", when, time.Since(began), got.rows)
	if !itself(got) {
		l.t.Fatalf("%s the page answers %d:\n%s", when, got.status, got.body)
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
		l.Settle()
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
	const whole, items, most, more = 402 << 20, 400, 768 << 20, 100 << 20
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	const rounds = 25
	life := heavy(t, rounds, whole/items)
	l := largeOf(t, life[:1])
	l.lives(items, life)
	life = nil
	l.adds("sto_f0000001", lived(t, 10, 900, 2, everyPage))
	names := []string{"north", "south", "east", "west"}
	for i, ended := range []int{40, 20, 2} {
		l.beside(names[i+1], grown(t, ended, 36, 1300, time.Now()))
	}
	staffs(t, l.Owner)
	pages := map[string]map[string]visited{}
	for _, name := range names {
		pages[name] = l.every(name)
	}
	l.restart()
	debug.FreeOSMemory()
	if err := os.WriteFile("/proc/self/clear_refs", []byte("5"), 0); err != nil {
		t.Fatal(err)
	}
	before, opened := heap(), 0
	for _, name := range names {
		for _, at := range pages[name] {
			got := l.fetch(at.path, "")
			if !itself(got) {
				t.Errorf("%s answers %d:\n%s", at.path, got.status, got.body)
			}
			opened++
		}
	}
	used, held := peak(t), heap()-before
	t.Logf("%d pages took at most %d bytes of memory, and leave %d", opened, used, held)
	if used > most || held > more {
		t.Errorf("%d pages took at most %d bytes of memory and leave %d, and may take %d and leave %d", opened, used, held, most, more)
	}
}

func TestAPageTakesNoMoreMemoryWithALongerLedger(t *testing.T) {
	now, first := time.Now(), map[string]float64{}
	for _, ended := range []int{500, 5000} {
		l := largeOf(t, grown(t, ended, 10, 300, now))
		staffs(t, l.Owner)
		for path, at := range l.every("north") {
			looks := func(got cost) {
				t.Helper()
				if !itself(got) {
					t.Errorf("%s answers %d:\n%s", at.path, got.status, got.body)
				}
			}
			looks(l.fetch(at.path, ""))
			took := math.MaxFloat64
			for range 5 {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				got := l.fetch(at.path, "")
				runtime.ReadMemStats(&after)
				looks(got)
				took = min(took, float64(after.TotalAlloc-before.TotalAlloc))
			}
			was, found := first[path]
			if !found {
				first[path] = took
				continue
			}
			t.Logf("%s takes %.0f bytes, and with a tenth of the ledger %.0f", path, took, was)
			if took > 1.2*was {
				t.Errorf("%s takes %.0f bytes, and with a tenth of the ledger %.0f", path, took, was)
			}
		}
	}
}

func TestWorkingInIsTimed(t *testing.T) {
	const loads = 9
	times := func(what string, l *large) {
		t.Helper()
		staffs(t, l.Owner)
		l.Settle()
		cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
		for _, n := range []int{1, 500} {
			var all []time.Duration
			for range loads {
				l.repeats(n)
				began := time.Now()
				l.Settle()
				all = append(all, time.Since(began))
			}
			slices.Sort(all)
			t.Logf("%s, %d events are worked in within %s in the middle, and %s to %s", what, n, all[loads/2], all[0], all[loads-1])
		}
	}
	times("with 20000 stories of which 104 are open", largeOf(t, madeUp(t)))
	times("with 1040 open stories", newLarge(t, 20_800, 1_040))
}
