//go:build linux && perf

package main

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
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
	cmd := w.command(args...)
	cmd.Env = env
	var said, fault bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &fault
	w.must(cmd.Start())
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for file := fmt.Sprintf("/proc/%d/status", cmd.Process.Pid); ; time.Sleep(200 * time.Microsecond) {
		select {
		case err := <-ended:
			if err != nil || peak == 0 {
				w.t.Fatalf("%v: %v, with a peak of %d kB\n%s%s", args, err, peak, said.String(), fault.String())
			}
			return peak, cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime(), strings.TrimSpace(said.String())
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
