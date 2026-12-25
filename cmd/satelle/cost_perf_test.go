//go:build linux && perf

package main

import (
	"fmt"
	"os"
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
