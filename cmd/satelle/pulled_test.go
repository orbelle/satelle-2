package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
)

func (w *world) isSentTo(s *cloudStandIn) {
	w.t.Helper()
	f, err := host.Open(w.factory)
	w.must(err)
	defer f.Close()
	events, err := f.Log("")
	w.must(err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events["trial"] = events
}

func (w *world) losesTheLedger() {
	w.t.Helper()
	files, err := filepath.Glob(w.path("runtime/*.db*"))
	w.must(err)
	if len(files) == 0 {
		w.t.Fatal("there is no ledger to lose")
	}
	for _, file := range files {
		w.must(os.Remove(file))
	}
}

func (w *world) holdsNoLedger() {
	w.t.Helper()
	if _, err := os.Stat(w.path("runtime/ledger.db")); err == nil {
		w.t.Error("a ledger was made")
	}
}

func (s *cloudStandIn) counts() (questions int, orders []cloud.Order) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.questions, slices.Clone(s.orders)
}

func TestEachCommandForThePrimeGoesOutTheSameWithoutTheLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[depends]")
	w.ownsPress()
	id := w.story("Part one", "a text")
	server := standsBy(t, w)
	w.isSentTo(server)
	code := 1
	server.carries = func(cloud.Command) cloud.Answer {
		return cloud.Answer{Out: []byte("carried\n"), Err: []byte("not done\n"), Exit: &code}
	}
	file := filepath.Join(w.stage, "story.toml")
	about, none := argsOfPrime(id)
	acts := map[string][]string{"story new": {file}, "request": {"The lamp flickers."}}
	for act, args := range about {
		acts[act] = nil
		for _, a := range args {
			acts[act] = append(acts[act], strings.ReplaceAll(strings.Replace(a, "ID", id, 1), "one.toml", file))
		}
	}
	for act, args := range none {
		acts[act] = args
	}
	type gone struct {
		ending
		sent []cloud.Command
	}
	gives := func(act string) (g gone) {
		before := len(server.sent())
		g.ending = w.prints("", append(strings.Fields(act), acts[act]...)...)
		for _, c := range server.sent()[before:] {
			c.ID = ""
			g.sent = append(g.sent, c)
		}
		return g
	}
	inside := *w
	inside.env = append(slices.Clone(w.env), "SATELLE_SESSION=s", "SATELLE_AGENT=reviewer", "SATELLE_ITEM="+id)
	finds := func(text string) (ending, cloud.Order) {
		p := inside.prints("", "finding", "new", "unchecked", text)
		_, orders := server.counts()
		if len(orders) == 0 {
			t.Fatalf("a finding goes nowhere: %+v", p)
		}
		return p, orders[len(orders)-1]
	}
	found, order := finds("a blot")
	want := map[string]gone{}
	for _, act := range ofPrime {
		if want[act] = gives(act); len(want[act].sent) != 1 || want[act].code != 1 {
			t.Errorf("%s with the ledger ends with %+v", act, want[act])
		}
	}
	w.losesTheLedger()
	for _, act := range ofPrime {
		if got := gives(act); !reflect.DeepEqual(got, want[act]) {
			t.Errorf("%s ends with %+v, and without the ledger with %+v", act, want[act], got)
		}
	}
	if again, same := finds("a blot"); again != found || !reflect.DeepEqual(same, order) || found.out != "12\n" {
		t.Errorf("a finding ends with %+v as %+v, and without the ledger with %+v as %+v", found, order, again, same)
	}
	w.holdsNoLedger()
}

func TestACommandThatNeedsTheWholeLedgerIsRefusedWithoutIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text")
	server := standsBy(t, w)
	w.isSentTo(server)
	w.losesTheLedger()
	const question = `{"version":1,"parts":{"stories":{}}}`
	for _, args := range [][]string{
		{"query", question, "--follow"}, {"query", question, "--wait", "1s"}, {"query", `{"version":1,"parts":{"stories":{}},"after":{"event":1}}`},
		{"brief"}, {"attachment", "1", "a", filepath.Join(w.stage, "a")}, {"begin"}, {"setting"},
		{"process", "ls"}, {"machine", "check", id}, {"machine", "tools"}, {"hand-back"}, {"fetch"}, {"github"}, {"role", "--machine"},
	} {
		p := w.prints("", args...)
		if p.code != 1 || p.out != "" || !strings.Contains(p.err, "needs the whole ledger of the factory trial, which this machine does not hold, and nothing was changed") || !strings.Contains(p.err, "satelle join --as lead fetches it") {
			t.Errorf("%q ends with %+v", args, p)
		}
		w.holdsNoLedger()
	}
	if n := len(server.sent()); n != 0 {
		t.Errorf("%d commands were sent", n)
	}
}

func TestWithoutTheServerACommandNamesWhatItCouldNotGet(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text")
	server := standsBy(t, w)
	w.isSentTo(server)
	w.losesTheLedger()
	server.Close()
	for _, args := range [][]string{{"story", "show", id}, {"log"}, {"status"}, {"query", `{"version":1,"parts":{"stories":{}}}`}, {"hold", id, "why"}, {"finding", "new", "unchecked", "a blot"}} {
		if p := w.prints("", args...); p.code != 1 || p.out != "" || !strings.Contains(p.err, "this machine does not hold what is applied in trial, and did not get it from "+server.URL) {
			t.Errorf("%q ends with %+v", args, p)
		}
	}
	w.holdsNoLedger()
}

func TestAMachineWithTheLedgerAsksNoQuestionOfTheServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text")
	server := standsBy(t, w)
	code := 0
	server.carries = func(cloud.Command) cloud.Answer { return cloud.Answer{Exit: &code} }
	reads := [][]string{{"story", "show", id}, {"story", "ls"}, {"log"}, {"log", id}, {"status"}, {"query", `{"version":1,"parts":{"stories":{},"events":{}}}`}}
	for _, args := range append(reads, []string{"hold", id, "why"}) {
		w.ok(args...)
	}
	if n, _ := server.counts(); n != 0 {
		t.Errorf("the server was asked %d questions", n)
	}
	server.Close()
	for _, args := range reads {
		w.ok(args...)
	}
	var shown struct{ Title string }
	w.must(json.Unmarshal([]byte(w.ok("story", "show", id, "--json")), &shown))
	if shown.Title != "Part one" {
		t.Errorf("without a network the story is %+v", shown)
	}
}

func TestStatusSaysWhetherTheMachineHoldsTheWholeLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.story("Part one", "a text")
	w.isSentTo(standsBy(t, w))
	const holds, lacks = "this machine: it holds the whole ledger\n", "this machine: it does not hold the whole ledger, and asks the server for what its work needs; satelle join --as lead fetches the whole ledger\n"
	if said := w.ok("status"); !strings.Contains(said, holds) || strings.Contains(said, lacks) {
		t.Errorf("with the ledger it says\n%s", said)
	}
	w.losesTheLedger()
	if said := w.ok("status"); !strings.Contains(said, lacks) || strings.Contains(said, holds) {
		t.Errorf("without the ledger it says\n%s", said)
	}
	said, _ := w.run("doctor")
	if !strings.Contains(said, "ok     ledger: this machine does not hold the whole ledger") || strings.Contains(said, "nothing is applied") {
		t.Errorf("without the ledger doctor says\n%s", said)
	}
	w.holdsNoLedger()
}
