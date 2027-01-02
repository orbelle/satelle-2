//go:build linux && perf

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestEachReadOfALedgerOf35000EventsTakesAtMostAFifthOfASecondOfTheProcessor(t *testing.T) {
	w := newNoted(t)
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "old", 500, strings.Repeat("z", 8<<10), true)
		g.notes(b, "sto", 60, strings.Repeat("z", 8<<10), false)
		g.adds(35000-len(g.events), "host.checked", "", "", strings.Repeat("x", 2000))
	})
	for _, args := range reads("sto_00000001") {
		var took []time.Duration
		for range 6 {
			cmd := w.command(args...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			took = append(took, cmd.ProcessState.UserTime()+cmd.ProcessState.SystemTime())
		}
		first := took[0]
		slices.Sort(took[1:])
		t.Logf("%v: %s, and %s the first time", args, took[3], first)
		if took[3] > 200*time.Millisecond {
			t.Errorf("%v takes %s of the processor", args, took[3])
		}
	}
}

func (w *world) used(pid int) time.Duration {
	w.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	w.must(err)
	_, rest, _ := strings.Cut(string(data), ") ")
	var ticks time.Duration
	for _, field := range strings.Fields(rest)[11:13] {
		n, err := strconv.Atoi(field)
		w.must(err)
		ticks += time.Duration(n)
	}
	return ticks * 10 * time.Millisecond
}

func TestAnIdleStreamTakesNoProcessorTimeAndServeNoMoreForTenThanForOne(t *testing.T) {
	w := newNoted(t)
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "sto", 60, "said", false)
		g.adds(5000, "host.checked", "", "", strings.Repeat("x", 2000))
	})
	w.serve()
	parts := question(`"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"events":{"order":["-id"],"most":1}`)
	w.until("serve has asked all", func() bool { return len(w.entries("", "started")) == 60 })
	streams := []*stream{}
	starts := func(n int) {
		for range n {
			s := w.follows("--follow", parts)
			s.next("the answer")
			streams = append(streams, s)
		}
	}
	idle := func() (stream, serve time.Duration) {
		reader, server := w.used(streams[0].cmd.Process.Pid), w.used(w.serving.Process.Pid)
		time.Sleep(20 * time.Second)
		return w.used(streams[0].cmd.Process.Pid) - reader, w.used(w.serving.Process.Pid) - server
	}
	starts(1)
	time.Sleep(5 * time.Second)
	alone, one := idle()
	starts(9)
	among, ten := idle()
	t.Logf("in 20s a stream took %s alone and %s among ten, and serve %s with one and %s with ten", alone, among, one, ten)
	if most := 20 * time.Millisecond; alone > most || among > most {
		t.Errorf("an idle stream takes %s and %s", alone, among)
	}
	if ten > one+50*time.Millisecond {
		t.Errorf("serve takes %s with ten streams, and %s with one", ten, one)
	}
	w.stop()
}

func (w *world) costs(env []string, args ...string) (peak int, took time.Duration, out string) {
	w.t.Helper()
	var said bytes.Buffer
	peak, took = w.costsInto(&said, env, args...)
	return peak, took, strings.TrimSpace(said.String())
}

func (w *world) costsInto(out io.Writer, env []string, args ...string) (peak int, took time.Duration) {
	w.t.Helper()
	cmd := w.command(args...)
	cmd.Env = env
	var fault bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &fault
	w.must(cmd.Start())
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for file := fmt.Sprintf("/proc/%d/status", cmd.Process.Pid); ; time.Sleep(200 * time.Microsecond) {
		select {
		case err := <-ended:
			if err != nil || peak == 0 {
				w.t.Fatalf("%v: %v, with a peak of %d kB\n%s", args, err, peak, fault.String())
			}
			return peak, cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
		default:
		}
		data, _ := os.ReadFile(file)
		if !strings.HasPrefix(string(data), "Name:\tsatelle\n") {
			continue
		}
		if found := peakMemory.FindSubmatch(data); found != nil {
			n, err := strconv.Atoi(string(found[1]))
			w.must(err)
			peak = max(peak, n)
		}
	}
}

var peakMemory = regexp.MustCompile(`(?m)^VmHWM:\s+(\d+) kB$`)

type counter int

func (c *counter) Write(data []byte) (int, error) {
	*c += counter(len(data))
	return len(data), nil
}

func TestTheWholeLogAsJSONTakesLessThan100MBForALedgerOf174000Events(t *testing.T) {
	const events, size, most = 174_000, 514 << 20, 100_000_000 / 1024
	w := newNoted(t)
	w.grow(func(g *grown, _ *engine.Book) {
		g.adds(events-len(g.events), "host.checked", "", "", strings.Repeat("x", 3000))
	})
	w.ok("status")
	var printed counter
	peak, took := w.costsInto(&printed, w.env, "log", "--json")
	t.Logf("log --json printed %d bytes with a peak of %d kB in %s of the processor", printed, peak, took)
	if printed < size {
		t.Errorf("log --json printed only %d bytes", printed)
	}
	if peak >= most {
		t.Errorf("log --json takes %d kB of memory", peak)
	}
}

func TestTheWholeLogForPeopleTakesLessThan200MBForALedgerOf200000Events(t *testing.T) {
	const events, size, most = 200_000, 590 << 20, 200_000_000 / 1024
	w := newNoted(t)
	w.grow(func(g *grown, _ *engine.Book) {
		var each []string
		for _, name := range []string{"nut (host 1)", "mac (host 2)", "nut (host 4)"} {
			each = append(each, fmt.Sprintf(`{"Host":%q,"Agent":"coder","State":"working","Reason":%q}`, name, strings.Repeat("x", 3000)))
		}
		at := time.Now().UTC().Format(time.RFC3339Nano)
		for i := len(g.events); i < events; i++ {
			g.events = ledger.Append(g.events, ledger.Event{At: at, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: each[i%len(each)]})
		}
	})
	info, err := os.Stat(w.path("runtime/ledger.db"))
	w.must(err)
	if info.Size() < size {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	w.ok("status")
	var printed counter
	peak, took := w.costsInto(&printed, w.env, "log")
	t.Logf("log printed %d bytes of a ledger of %d with a peak of %d kB in %s of the processor", printed, info.Size(), peak, took)
	if printed < size {
		t.Errorf("log printed only %d bytes", printed)
	}
	if peak >= most {
		t.Errorf("log takes %d kB of memory", peak)
	}
}

func TestEachChangeOfALedgerOf80000EventsCostsAboutAsMuchAsStatus(t *testing.T) {
	const events, size = 80_000, 230 << 20
	c := newChanged(t)
	c.grow(func(g *grown, _ *engine.Book) {
		g.adds(events/2, "host.checked", "", "", strings.Repeat("x", 2700))
		g.adds(events/2, engine.OpTagged, longEnded, "over", strings.Repeat("y", 2700))
	})
	info, err := os.Stat(c.path("runtime/ledger.db"))
	c.must(err)
	if info.Size() < size {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	c.ok("status")
	var peaks []int
	var times []time.Duration
	status := func() {
		peak, took, _ := c.costs(c.env, "status")
		peaks, times = append(peaks, peak), append(times, took)
	}
	type cost struct {
		name string
		peak int
		took time.Duration
	}
	var all []cost
	does := func(env []string, args ...string) string {
		t.Helper()
		status()
		peak, took, out := c.costs(env, args...)
		all = append(all, cost{called(args), peak, took})
		return out
	}
	does(c.env, "hold", penOne, "--after", penTwo, "it needs the other")
	does(c.env, "unhold", penOne)
	does(c.env, "move", penTwo, "over", "it is said")
	does(c.env, "reply", fmt.Sprint(c.open), "yes", "it writes")
	does(append(slices.Clone(c.env), "CLAUDECODE=1"), "begin", does(c.env, "message", "tell", penOne, "Hurry"))
	does(c.env, "request", "a bell")
	does(c.env, "setting", "max_stories=2", "it is hot")
	does(c.env, "story", "tag", penOne, "--add", "blue")
	slices.Sort(peaks)
	slices.Sort(times)
	peak, took := peaks[len(peaks)/2], times[len(times)/2]
	t.Logf("%-14s %6d kB %6s, on a ledger of %d bytes", "status", peak, took.Round(time.Millisecond), info.Size())
	for _, of := range all {
		t.Logf("%-14s %6d kB %6s", of.name, of.peak, of.took.Round(time.Millisecond))
		if of.peak*2 > peak*3 {
			t.Errorf("%s takes %d kB of memory, and status %d kB", of.name, of.peak, peak)
		}
		if of.took > took+300*time.Millisecond {
			t.Errorf("%s takes %s of the processor, and status %s", of.name, of.took, took)
		}
	}
}

func TestAQuestionThatNeedsNoStateTakesLessThan200MBForALedgerOf100000EventsWithoutAKeptState(t *testing.T) {
	const events, size, most, rows = 100_000, 285 << 20, 200_000_000 / 1024, 100
	w := newNoted(t)
	w.grow(func(g *grown, _ *engine.Book) {
		g.adds(events-len(g.events), "host.checked", "", "", strings.Repeat("x", 3000))
	})
	info, err := os.Stat(w.path("runtime/ledger.db"))
	w.must(err)
	if info.Size() < size {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	asks := func(t *testing.T, form string) {
		for _, env := range [][]string{w.env, w.asSession().env} {
			peak, took, out := w.costs(env, "query", fromEvent(events-rows+1))
			t.Logf("a peak of %d kB in %s of the processor, on a ledger of %d bytes", peak, took, info.Size())
			if got := w.answered(out); len(got.Parts["events"].Rows) != rows || got.event(t) != events {
				t.Errorf("it gets %d rows as of event %d", len(got.Parts["events"].Rows), got.event(t))
			}
			if peak >= most {
				t.Errorf("it takes %d kB of memory", peak)
			}
		}
		if now := w.keptForm(); now != form {
			t.Errorf("the state is made again, by %q", now)
		}
	}
	t.Run("state.db is missing", func(t *testing.T) {
		w.losesItsState()
		db, err := sql.Open("sqlite", "file:"+w.path("runtime/ledger.db"))
		w.must(err)
		_, err = db.Exec("DROP INDEX IF EXISTS events_operation")
		w.must(errors.Join(err, db.Close()))
		asks(t, "")
	})
	t.Run("state.db has another form", func(t *testing.T) {
		w.keepsAnotherForm()
		asks(t, "another")
	})
}

func TestThreeCommandsThatWaitTakeLessThan200MBTogetherForALedgerOf100000Events(t *testing.T) {
	const events, size, most = 100_000, 285 << 20, 200_000_000 / 1024
	w := newNoted(t)
	w.grow(func(g *grown, _ *engine.Book) {
		g.adds(events-len(g.events), "host.checked", "", "", strings.Repeat("x", 3000))
	})
	info, err := os.Stat(w.path("runtime/ledger.db"))
	w.must(err)
	if info.Size() < size {
		t.Fatalf("the ledger has only %d bytes", info.Size())
	}
	w.losesItsState()
	w.must(os.RemoveAll(w.path("runtime/remade")))
	first := w.reading("status")
	waiting := []*testutil.Program{w.starts("story", "ls"), w.starts("status"), w.starts("query", question(`"stories":{}`))}
	peaks := make([]int, len(waiting))
	w.until("all have ended", func() bool {
		over := first.Ended()
		for i, p := range waiting {
			data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.Cmd.Process.Pid))
			if found := peakMemory.FindSubmatch(data); found != nil {
				n, err := strconv.Atoi(string(found[1]))
				w.must(err)
				peaks[i] = max(peaks[i], n)
			}
			over = over && p.Ended()
		}
		return over
	})
	w.succeed(append(waiting, first)...)
	w.madeOnce()
	t.Logf("those that waited had peaks of %d kB", peaks)
	if slices.Min(peaks) == 0 || peaks[0]+peaks[1]+peaks[2] >= most {
		t.Errorf("those that waited take %d kB of memory", peaks)
	}
}

const (
	longest                     = "sto_00000000"
	itemsEnded, itemsOpen       = 4400, 400
	batches, batch              = 154, 1000
	ofFinished, ofOther, ofText = 14_000, 6_800, 15 << 10
)

func newOfRealSize(t *testing.T) (w *world, finished int) {
	t.Helper()
	w = newNoted(t)
	t.Cleanup(func() { w.must(os.RemoveAll(w.path("runtime"))) })
	w.grow(func(g *grown, b *engine.Book) {
		g.notes(b, "old", itemsEnded, strings.Repeat("z", ofText), true)
		g.notes(b, "sto", itemsOpen, strings.Repeat("z", ofText), false)
	})
	w.inLedger(func(store *host.Store) {
		last, err := store.Read(0)
		w.must(err)
		head, began := last[len(last)-1], time.Now().Add(-24*time.Hour).UTC()
		for i := range batches {
			more := []ledger.Event{head}
			for n := range batch {
				at := began.Add(time.Duration((i*batch+n)*7919%(batches*batch)) * time.Millisecond * 500)
				e := ledger.Event{At: at.Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked"}
				text := ofOther
				switch {
				case n%3 == 0:
					e.Operation, e.Subject, text = engine.OpFinished, fmt.Sprintf("old_%08d", (i*batch+n)%itemsEnded), ofFinished
					finished++
				case n%100 == 1:
					e.Operation, e.Subject, e.Station = engine.OpTagged, longest, "first"
				}
				e.Evidence = fmt.Sprintf(`{"Reason":"%d %s"}`, n, strings.Repeat("x", text))
				more = ledger.Append(more, e)
			}
			w.must(store.Append(more[1:]))
			head = more[batch]
		}
	})
	return w, finished
}

func TestQueryLogAndStoryLsEachTakeLessThan200MBForALedgerOf1400MB(t *testing.T) {
	const size, most, ofLongest, ofList = 1_400_000_000, 200_000_000, batches * 7 * ofOther, (itemsEnded + itemsOpen) * len(longest)
	w, finished := newOfRealSize(t)
	if finished < 50_000 {
		t.Fatalf("the ledger has only %d events finished", finished)
	}
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		w.program = other
	}
	w.losesItsState()
	w.ok("status")
	all := func(order string) []string {
		return []string{"query", question(`"events":{"give":["at","actor","did","item","evidence"],"order":["` + order + `"]}`)}
	}
	turn := make(chan struct{}, 4)
	for _, c := range []struct {
		name  string
		args  []string
		least int
	}{
		{"query finished", []string{"query", question(`"events":{"where":{"did":"finished"},"give":["at","item","evidence"]}`)}, finished * ofFinished},
		{"query by id", all("id"), size},
		{"query by id, latest first", all("-id"), size},
		{"query by at", all("at"), size},
		{"log", []string{"log"}, size},
		{"log --json", []string{"log", "--json"}, size},
		{"log ID", []string{"log", longest}, ofLongest},
		{"log ID --json", []string{"log", longest, "--json"}, ofLongest},
		{"story ls", []string{"story", "ls"}, ofList},
		{"story ls --json", []string{"story", "ls", "--json"}, ofList},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			turn <- struct{}{}
			defer func() { <-turn }()
			one := *w
			one.t = t
			var printed counter
			peak, took := one.costsInto(&printed, one.env, c.args...)
			t.Logf("%-26s %11d bytes, a peak of %7d kB in %6s of the processor", c.name, printed, peak, took.Round(time.Second/10))
			if int(printed) < c.least {
				t.Errorf("it prints only %d bytes, and not %d", printed, c.least)
			}
			if peak*1024 >= most {
				t.Errorf("it takes %d kB of memory", peak)
			}
		})
	}
}

func (w *world) peakOf(pid int) int {
	w.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	w.must(err)
	found := peakMemory.FindSubmatch(data)
	if found == nil {
		w.t.Fatalf("process %d says no peak of its memory", pid)
	}
	n, err := strconv.Atoi(string(found[1]))
	w.must(err)
	return n
}

func (w *world) under(t *testing.T) *world {
	one := *w
	one.t = t
	return &one
}

func TestACommandThatMakesTheStateTakesLessThan200MBForALedgerOf1400MB(t *testing.T) {
	const least, most, back, ofList = 1_400_000_000, 200_000_000, 50_000, (itemsEnded + itemsOpen) * len(longest)
	w, finished := newOfRealSize(t)
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		w.program = other
	}
	var size, last int
	w.inLedger(func(store *host.Store) {
		w.must(store.Each(0, func(e ledger.Event) error {
			size, last = size+len(e.Evidence), int(e.Sequence)
			return nil
		}))
	})
	if size < least || finished < 50_000 {
		t.Fatalf("the ledger has only %d bytes and %d events finished", size, finished)
	}
	within := func(t *testing.T, peak int) {
		t.Helper()
		if peak*1024 >= most {
			t.Errorf("it takes %d kB of memory", peak)
		}
	}
	for _, c := range []struct {
		name  string
		args  []string
		least int
		times int
	}{
		{"story ls", []string{"story", "ls"}, ofList, 3},
		{"query finished", []string{"query", question(`"events":{"where":{"did":"finished"},"give":["at","item","evidence"]}`)}, finished * ofFinished, 1},
		{"log", []string{"log"}, least, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := w.under(t)
			for range c.times {
				w.losesItsState()
				var printed counter
				began := time.Now()
				peak, took := w.costsInto(&printed, w.env, c.args...)
				t.Logf("%-14s %11d bytes, a peak of %7d kB in %6s of the processor and %6s", c.name, printed, peak, took.Round(time.Second/10), time.Since(began).Round(time.Second/10))
				if int(printed) < c.least {
					t.Errorf("it prints only %d bytes, and not %d", printed, c.least)
				}
				within(t, peak)
			}
		})
	}
	after := func(event int) string {
		return fmt.Sprintf(`{"version":1,"after":{"event":%d},"parts":{"events":{"where":{"did":"finished"},"give":["at"]}}}`, event)
	}
	came := 0
	w.inLedger(func(store *host.Store) {
		w.must(store.Each(uint64(last-back-1), func(e ledger.Event) error {
			if e.Operation == engine.OpFinished {
				came++
			}
			return nil
		}))
	})
	for name, args := range map[string][]string{"query after": {"query", after(last - back - 1)}, "query after --wait": {"query", "--wait", "1s", after(last - back - 1)}} {
		t.Run(name, func(t *testing.T) {
			w := w.under(t)
			w.losesItsState()
			peak, took, out := w.costs(w.env, args...)
			rows := 0
			for line := range strings.Lines(out) {
				rows += len(w.answered(strings.TrimSpace(line)).Parts["events"].Rows)
			}
			t.Logf("%s: %d rows, a peak of %d kB in %s of the processor", name, rows, peak, took.Round(time.Second/10))
			if rows != came {
				t.Errorf("it gives %d events, and %d came", rows, came)
			}
			within(t, peak)
		})
	}
	t.Run("query --follow", func(t *testing.T) {
		w := w.under(t)
		w.losesItsState()
		const open = "sto_00000001"
		s := w.follows("--follow", question(`"stories":{"give":["title","tags"]}`))
		if first := <-s.lines; len(w.answered(first).Parts["stories"].Rows) != itemsEnded+itemsOpen {
			t.Fatalf("the first line is\n%.500s", first)
		}
		w.ok("story", "tag", open, "--add", "blue")
		if a := s.next("the change"); a.row("stories", "id", open) == nil {
			t.Errorf("the line after the change is %+v", a)
		}
		peak := w.peakOf(s.cmd.Process.Pid)
		t.Logf("query --follow: a peak of %d kB", peak)
		within(t, peak)
	})
}
