package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type tape struct {
	events []ledger.Event
	told   int
}

func (s *tape) Read(after uint64) ([]ledger.Event, error) { return s.events[after:s.told], nil }

func (s *tape) Append([]ledger.Event) error { return fmt.Errorf("a tape is only read") }

func follow(t *testing.T, events []ledger.Event, see func(at time.Time, applied engine.Applied, state engine.State)) {
	t.Helper()
	s := &tape{events: events}
	book, err := engine.Open(s, "tape", time.Now)
	must(t, err)
	for _, e := range events {
		s.told++
		must(t, book.Follow())
		at, err := time.Parse(time.RFC3339Nano, e.At)
		must(t, err)
		book.View(func(applied engine.Applied, state engine.State) { see(at, applied, state) })
	}
}

func mostAtWork(t *testing.T, events []ledger.Event) (most int) {
	t.Helper()
	follow(t, events, func(_ time.Time, _ engine.Applied, state engine.State) {
		n := 0
		for _, it := range state.Items {
			if it.Place != "" || it.AtWork() {
				n++
			}
		}
		most = max(most, n)
	})
	return most
}

func (w *trial) paces() (found []engine.Pace) {
	w.t.Helper()
	events, err := w.Log("")
	must(w.t, err)
	for _, e := range events {
		if e.Operation == engine.OpParallel {
			var p engine.Pace
			must(w.t, json.Unmarshal([]byte(e.Evidence), &p))
			found = append(found, p)
		}
	}
	return found
}

func TestTheFactoryNeverPassesItsHardLimit(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "[parallel]\nlimit = 2\n", map[string]string{"small.toml": twoSteps, "rules.toml": seen}, map[string]string{"hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	fl.bothWork()
	a, b := fl.hosts[0], fl.hosts[1]
	a.raise("sto_3")
	a.raise("sto_4")

	of := a.clone()
	git(t, of.child, "remote", "set-url", "origin", fl.bare)
	c := s.member(of, false)
	_, err := c.Join(t.Context(), c.server, "")
	must(t, err)
	c.serve()
	fl.hosts = append(fl.hosts, c)
	fl.ready()
	a.lists("sto_3", func(s Status) []Line { return s.Places }, "the factory works on 2 of 2 items")
	a.until("all is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })

	a.stop()
	var prime *member
	b.until("another is prime", func() bool {
		for _, m := range []*member{b, c} {
			if term, may := m.role.may(); may && term != 0 {
				prime = m
			}
		}
		return prime != nil
	})
	ids := []string{"sto_1", "sto_2", "sto_3", "sto_4"}
	working := func() (n int) {
		for _, id := range ids {
			if prime.runs(id) != "" {
				n++
			}
		}
		return n
	}
	prime.until("the next prime fills the place", func() bool { return working() == 2 })
	a.serve()
	a.until("the first comes back", func() bool {
		return slices.ContainsFunc(b.role.known(), func(h cloud.Host) bool { return h.ID == 1 && h.Serves })
	})
	time.Sleep(brisk)
	for _, id := range ids {
		write(t, filepath.Join(fl.stage, "open-"+id), "")
	}
	for _, id := range ids {
		b.until(id+" ends", func() bool { return b.ended(id) })
	}
	if most := mostAtWork(t, b.events0()); most != 2 {
		t.Errorf("AC1: %d were at work at once", most)
	}
}

func TestWithoutTheSettingNothingChanges(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.held()
	fl.bothWork()
	a := fl.hosts[0]
	now, err := a.Status(t.Context())
	must(t, err)
	if now.Parallel != nil || len(a.paces()) != 0 {
		t.Errorf("AC1: %+v %+v", now.Parallel, a.paces())
	}
	fl.open("sto_1", "sto_2")
}

func (w *trial) parallel(from, to string) {
	w.t.Helper()
	w.edit(configFile, from, to)
	git(w.t, w.Root, "commit", "--quiet", "--all", "-m", "Set the hard limit")
	w.apply()
}

func (w *trial) pace() (p engine.Pace) {
	w.t.Helper()
	must(w.t, w.notePace(w.t.Context()))
	w.Book.View(func(_ engine.Applied, state engine.State) { p = state.Pace })
	return p
}

func TestTheNumberOfEachMachineComesFromItsLoad(t *testing.T) {
	w := newSmall(t)
	proc(t)
	w.parallel("items = 2\n", "[parallel]\nlimit = 4\n")
	start := time.Now()
	measures := func(n int) {
		for i := range n {
			start = start.Add(measuring)
			must(t, w.measure(t.Context(), start))
			if exists(filepath.Join(procDir, "stat")) {
				stat(t, 100*(i+1), 0)
			}
		}
	}
	measures(8)
	if p := w.pace(); p.Number != 4 || p.By != engine.ByLimit {
		t.Errorf("AC2: what cannot be read lowers the number: %+v", p)
	}
	stat(t, 0, 0)
	measures(7)
	if p := w.pace(); p.Number != 3 || p.By != engine.ByLoad || !strings.Contains(p.Reason, "this machine takes 3 of at most 4, cpu use is 100% and the most is 85%") {
		t.Errorf("AC2: under load it is %+v", p)
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		a := engine.Action{Item: id, Kind: engine.KindCommand, Step: "first"}
		who, why, full := w.assign(t.Context(), a)
		if id == "sto_4" {
			if who != "" || why != "the factory works on 3 of 3 items" || !slices.Contains(full, worker) {
				t.Errorf("AC2: the fourth is given to %q: %s", who, why)
			}
			break
		}
		if who != worker {
			t.Fatalf("AC2: %s is not given out: %s", id, why)
		}
		w.begin(id, worker)
	}

	other := func(takes int) json.RawMessage {
		text, err := json.Marshal(offer{Items: takes, Load: &cloud.Load{Number: takes, Most: 4, Why: "it is hot"}})
		must(t, err)
		return text
	}
	hosts := []cloud.Host{{ID: 1, Machine: "nuc", Prime: true, This: true, Serves: true}, {ID: 2, Machine: "attic", Serves: true, Offer: other(1)}}
	w.role.know(hosts)
	if p := w.pace(); p.Number != 4 || p.By != engine.ByLimit {
		t.Errorf("AC2: two machines that take 3 and 1 make %+v", p)
	}
	hosts[1].Serves = false
	if p := w.pace(); p.Number != 3 || p.By != engine.ByLoad || !strings.Contains(p.Reason, "nuc takes 3 of at most 4") {
		t.Errorf("AC2: a machine that does not serve counts: %+v", p)
	}
}

func TestAStoryIsParkedAtTheEndOfItsStep(t *testing.T) {
	proc(t)
	stage := t.TempDir()
	m := alone(t, map[string]string{"workflows/small.toml": twoSteps, "workflows/rules.toml": seen,
		"scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hold, "scripts/look": "#!/bin/sh\ntest -e made-$SATELLE_ITEM\n"})
	m.parallel("items = 2\n", "items = 2\n[parallel]\nlimit = 2\n")
	m.edit("workflows/small.toml", "command = \"hold\"", "command = \"hold\"\ngates = [\"seen\"]")
	m.put(nil)
	m.serve()
	for _, id := range []string{"sto_1", "sto_2"} {
		m.raise(id)
		m.until(id+" is begun", func() bool { return exists(filepath.Join(stage, id)) })
	}
	m.raise("sto_3")
	m.parallel("limit = 2", "limit = 1")
	m.until("the number is 1", func() bool {
		all := m.paces()
		return len(all) != 0 && all[len(all)-1].Number == 1
	})
	write(t, filepath.Join(stage, "open-sto_1"), "")
	m.lists("sto_1", func(s Status) []Line { return s.Places }, "the factory works on 1 of 1 items")
	if it, err := m.item("sto_1"); err != nil || it.Step != "second" || len(m.did("sto_2", engine.OpLapsed)) != 0 {
		t.Errorf("AC4: the first is parked at %s, %v", it.Step, err)
	}
	now, err := m.Status(t.Context())
	must(t, err)
	if p := now.Parallel; p == nil || p.Runs != 1 || p.Parked != 1 || p.Number != 1 || p.Limit != 1 {
		t.Errorf("AC5: %+v", p)
	}
	for _, id := range []string{"sto_2", "sto_3"} {
		write(t, filepath.Join(stage, "open-"+id), "")
	}
	m.until("all end", func() bool { return m.ended("sto_1") && m.ended("sto_2") && m.ended("sto_3") })
	var went []string
	for _, e := range m.events0() {
		if e.Operation == engine.OpStarted {
			var a engine.Action
			must(t, json.Unmarshal([]byte(e.Evidence), &a))
			went = append(went, strings.TrimSpace(e.Subject+" "+e.Station+" "+a.Gate))
		}
	}
	want := []string{"sto_1 first", "sto_2 first", "sto_1 first seen", "sto_2 first seen"}
	if !slices.Equal(went[:4], want) || slices.Index(went, "sto_3 first") < slices.Index(went, "sto_1 second") || slices.Index(went, "sto_3 first") < slices.Index(went, "sto_2 second") {
		t.Errorf("AC4: the order is %q", went)
	}
}

func TestFewerNewStoriesStartWhileManyWait(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"asked\"\n[steps.asked]\nperson = \"owner\"\npass = \"third\"\n[steps.third]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"})
	w.parallel("items = 2\n", "room_after = \"15m\"\n[parallel]\nlimit = 3\nwaiting = 1\n")
	refused := func(id string) string {
		_, why, full := w.assign(t.Context(), engine.Action{Item: id, Kind: engine.KindCommand})
		if (why != "") != (len(full) != 0) {
			t.Errorf("AC4: %s is refused with %q and %v", id, why, full)
		}
		return why
	}
	create := func(id string) { must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann)) }
	for _, id := range []string{"sto_7", "sto_8"} {
		create(id)
	}
	for i, id := range []string{"sto_1", "sto_2", "sto_3"} {
		create(id)
		w.carry(id, engine.KindCommand, engine.KindMove, engine.KindPerson)
		if i == 0 {
			w.begin("sto_7", worker)
			if why := refused("sto_8"); why != "" {
				t.Errorf("AC4: one waits, and a new one is refused: %s", why)
			}
			must(t, w.Book.Lapse("sto_7", worker, "it is over", satelle))
		}
	}
	if why := refused("sto_7"); why != "" {
		t.Errorf("AC4: nothing runs, and a new one is refused: %s", why)
	}
	w.begin("sto_7", worker)
	if why := refused("sto_8"); why != "the factory works on 1 items, and starts a new one below 1 while 3 begun ones wait" {
		t.Errorf("AC4: three wait, and of a new one it says %q", why)
	}
	if w.waitsForPlace(t.Context(), engine.Action{Item: "sto_8", Kind: engine.KindCommand}, "", []string{worker}, time.Now()); len(w.crowd.waits) != 0 {
		t.Errorf("a new one that begun ones hold back waits for a place: %+v", w.crowd.waits)
	}
	it, err := w.item("sto_1")
	must(t, err)
	must(t, w.Book.Finish(it.Open[""].Answer(engine.Passed, "yes"), ann))
	w.carry("sto_1", engine.KindMove)
	if why := refused("sto_1"); why != "" {
		t.Errorf("AC4: one that waited is held up as if it were new: %s", why)
	}
}

func TestOnlyAChangeOfTheNumberIsRecorded(t *testing.T) {
	w := newSmall(t)
	w.parallel("items = 2\n", "[parallel]\nlimit = 4\n")
	reads := func(number, cpu int) {
		w.gauge.last = &cloud.Load{Number: number, Most: 4, Why: fmt.Sprintf("cpu use is %d%%", cpu)}
		w.pace()
	}
	for cpu := range 20 {
		reads(4, cpu)
	}
	if got := w.paces(); len(got) != 1 || got[0].Number != 4 {
		t.Fatalf("AC6: twenty measurements are recorded as %+v", got)
	}
	for cpu := range 20 {
		reads(2, 80+cpu)
	}
	got := w.paces()
	if want := (engine.Pace{Number: 2, Limit: 4, History: 4, By: engine.ByLoad, Reason: "this machine takes 2 of at most 4, cpu use is 80%"}); len(got) != 2 || got[1] != want {
		t.Fatalf("AC6: %+v", got)
	}
	next, err := Open(w.Root)
	must(t, err)
	defer next.Close()
	next.gauge.last = w.gauge.last
	must(t, next.notePace(t.Context()))
	if n := len(w.paces()); n != 2 {
		t.Errorf("AC6: the next prime records the same number again: %d", n)
	}
	w.parallel("[parallel]\nlimit = 4\n", "items = 2\n")
	w.pace()
	w.pace()
	if got := w.paces(); len(got) != 3 || got[2].Limit != 0 {
		t.Errorf("AC6: without the setting %+v", got)
	}
}

func replay(t *testing.T, events []ledger.Event, p engine.Parallel, since time.Time, load func(time.Time) (int, string)) (lines []string) {
	t.Helper()
	var last engine.Pace
	follow(t, events, func(at time.Time, applied engine.Applied, state engine.State) {
		state.Pace = last
		number, why := load(at)
		pace, changed := applied.Pace(state, at, p, number, why)
		if last = pace; changed && !at.Before(since) {
			lines = append(lines, fmt.Sprintf("%s %d by %s: %s", at.UTC().Format("02 15:04"), pace.Number, pace.By, pace.Reason))
		}
	})
	return lines
}

func TestARecordedLedgerIsReplayedAgainstMadeUpLoads(t *testing.T) {
	data, err := os.ReadFile("testdata/parallel.jsonl")
	must(t, err)
	var events []ledger.Event
	for lines := json.NewDecoder(bytes.NewReader(data)); lines.More(); {
		var e ledger.Event
		must(t, lines.Decode(&e))
		events = append(events, e)
	}
	p := engine.Parallel{Limit: 3, History: engine.Duration(24 * time.Hour), Least: 3, Raise: engine.Duration(6 * time.Hour), Waiting: 3}
	got := replay(t, events, p, time.Time{}, func(at time.Time) (int, string) {
		if at.Hour() == 1 && at.Day() == 1 {
			return 1, "the machine is hot"
		}
		return 6, ""
	})
	want := []string{
		"01 00:00 3 by limit: neither the load nor the history asks for fewer",
		"01 01:00 1 by load: the machine is hot",
		"01 02:00 3 by limit: neither the load nor the history asks for fewer",
		"01 05:00 2 by history: of workflow small, 3 stories with 3 or more at once finish 1.00 an hour and 4 with fewer finish 2.00",
		"01 12:00 3 by limit: neither the load nor the history asks for fewer",
	}
	if !slices.Equal(got, want) {
		t.Errorf("AC8: the numbers are\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	path := os.Getenv("SATELLE_REPLAY")
	if path == "" {
		return
	}
	store, err := openStore(path, "ro")
	must(t, err)
	defer store.Close()
	events, err = store.Read(0)
	must(t, err)
	end, err := time.Parse(time.RFC3339Nano, events[len(events)-1].At)
	must(t, err)
	p = engine.Parallel{Limit: 6}
	assume(&p)
	t.Logf("the last 24 hours of %s:\n%s", path, strings.Join(replay(t, events, p, end.Add(-24*time.Hour), func(time.Time) (int, string) { return p.Limit, "" }), "\n"))
}

func TestAnItemThatLostItsPlaceTakesNoOtherOnTop(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": strings.Replace(twoSteps, "command = \"hold\"", "command = \"small\"\ngates = [\"seen\"]", 1), "workflows/rules.toml": seen, "scripts/look": "#!/bin/sh\n"})
	w.parallel("items = 2\n", "[parallel]\nlimit = 1\n")
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		must(t, w.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	}
	c, err := w.Config(t.Context())
	must(t, err)
	asks := func(f *Factory, id, want string) {
		t.Helper()
		if why := f.paced(c, engine.Action{Item: id}); why != want {
			t.Errorf("AC1: %s is told %q and not %q", id, why, want)
		}
	}
	const full, missing = "the factory works on 1 of 1 items", "a secret is missing"
	asks(w.Factory, "sto_1", "")
	r := w.begin("sto_1", worker).Answer(engine.Passed, "")
	r.After = &engine.Revision{ID: "made"}
	must(t, w.Book.Finish(r, satelle))
	next, err := Open(w.Root)
	must(t, err)
	defer next.Close()
	for _, f := range []*Factory{w.Factory, next} {
		asks(f, "sto_2", full)
		asks(f, "sto_1", "")
	}
	for range 3 {
		must(t, w.meets("sto_1", missing, false))
	}
	asks(w.Factory, "sto_2", full)
	w.waits.Store("sto_1", obstacle{why: missing, since: time.Now().Add(-patient)})
	for range 3 {
		must(t, w.meets("sto_1", missing, false))
	}
	if left := (&member{trial: w}).did("sto_1", engine.OpLeft); len(left) != 1 || left[0].Reason != missing {
		t.Errorf("AC1: it gives its place up as %+v", left)
	}
	asks(w.Factory, "sto_2", "")
	w.begin("sto_2", worker)
	asks(w.Factory, "sto_1", full)
	must(t, next.Book.Follow())
	asks(next, "sto_1", full)
	asks(next, "sto_2", "")
	if most := mostAtWork(t, (&member{trial: w}).events0()); most != 1 {
		t.Errorf("AC1: %d were at work at once", most)
	}
}
