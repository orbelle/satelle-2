package pages_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const changes = "/f/fac_1/changes"

func (w *world) restart() { w.serve(site) }

func (w *world) mark(query string) string {
	w.t.Helper()
	w.restart()
	var said struct {
		Mark string
		Seen map[string]time.Time
	}
	w.must(json.Unmarshal([]byte(w.page(changes+query)), &said))
	if said.Mark == "" || len(said.Seen) != len(w.source.seen) {
		w.t.Fatalf("AC3: an asking answers %+v", said)
	}
	return said.Mark
}

func TestAnAskingReadsNoLedgerAC3(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		for range 120 {
			if rec := w.get(changes); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Body.Len() > 300 {
				t.Fatalf("AC3: an asking answers %d %v with %d bytes", rec.Code, rec.Header(), rec.Body.Len())
			}
			time.Sleep(time.Second)
		}
		if w.source.states != 0 || w.source.asked != 0 || w.source.others != 0 {
			t.Errorf("AC3: 120 askings read the state %d times, the machines %d times and the rest %d times", w.source.states, w.source.asked, w.source.others)
		}
		if n := w.source.looked; n < 23 || n > 25 {
			t.Errorf("AC3: in two minutes the server looked %d times", n)
		}
		time.Sleep(70 * time.Second)
		ended := w.source.looked
		time.Sleep(time.Hour)
		if w.source.looked != ended || ended > 38 {
			t.Errorf("AC3: with nobody there the server looked %d times and then %d", ended, w.source.looked)
		}
	})
}

func TestTheMarkChangesWithTheLedgerAndTheMachinesAC3(t *testing.T) {
	t.Parallel()
	w := filled(t)
	now := time.Now()
	agent := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: now}
	nut := cloud.Host{ID: 4, Machine: "nut", Prime: true, Serves: true, Seen: now, Agents: []cloud.Agent{agent}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")}
	attic := cloud.Host{ID: 7, Machine: "attic", Serves: true, Seen: now, Offer: offers("2.3.32", "0123abcd", 2, 2, "")}
	w.source.beat(nut, attic)
	narrow, wide, troubles := w.mark(""), w.mark("?all=1"), w.mark("?less=1")

	beat := attic
	beat.Seen = now.Add(15 * time.Second)
	w.source.beat(nut, beat)
	if w.mark("") != narrow || w.mark("?all=1") != wide || w.mark("?less=1") != troubles {
		t.Error("AC3: a beat changes the mark")
	}
	loaded := nut
	loaded.Offer = offertest.Of(strings.Replace(offertest.Text(nut.Offer), "93.5", "12.5", 1))
	w.source.beat(loaded, attic)
	if w.mark("") != narrow || w.mark("?all=1") == wide {
		t.Error("AC3: a load changes the mark of a page that does not show it, or not of one that does")
	}
	if w.mark("?less=1") != troubles {
		t.Error("a new measure of a calm machine changes the mark of Active")
	}
	reasoned := nut
	reasoned.Offer = offertest.Of(strings.Replace(offertest.Text(nut.Offer), "the most is 80%", "the most is 85%", 1))
	w.source.beat(reasoned, attic)
	if w.mark("") != narrow || w.mark("?all=1") == wide {
		t.Error("a new reason of the load changes the mark of a page that does not show it, or not of one that does")
	}
	divided := nut
	divided.Offer = offertest.Of(strings.Replace(offertest.Text(nut.Offer), `"why":`, `"uses":{"here":{"memory":1048576},"others":{}},"why":`, 1))
	w.source.beat(divided, attic)
	if w.mark("") != narrow || w.mark("?all=1") == wide {
		t.Error("what a factory uses changes the mark of a page that does not show it, or not of one that does")
	}
	tagged := attic
	tagged.Offer = offers("2.3.32", "0123abcd", 2, 2, `,"tags":["a"]`)
	w.source.beat(nut, tagged)
	if w.mark("") == narrow {
		t.Error("other tags of a machine do not change the mark")
	}
	held := attic
	held.Offer = offers("2.3.32", "0123abcd", 1, 2, "")
	w.source.beat(nut, held)
	if w.mark("") != narrow || w.mark("?less=1") == troubles {
		t.Error("a machine that takes less changes the mark of a page that does not show it, or not that of Active")
	}

	taking := w.mark("?less=1")
	held.Offer = offertest.Of(strings.Replace(offertest.Text(held.Offer), `"by":"cpu use"`, `"by":"free memory"`, 1))
	w.source.beat(nut, held)
	if w.mark("?less=1") == taking {
		t.Error("another limit at the same number does not change the mark of the pages that show it")
	}
	w.source.beat(nut, attic)
	w.source.cleared = map[string][]uint64{"ann": {7}}
	if w.mark("") != narrow || w.mark("?less=1") == troubles {
		t.Error("a limit that was cleared changes the mark of a page that does not show it, or not that of Active")
	}
	w.source.cleared = nil

	checks := func(state, why string) cloud.Host {
		h := attic
		h.Offer = offers("2.3.32", "0123abcd", 2, 2, fmt.Sprintf(`,"check":{"state":%q,"at":"2026-12-22T01:02:03Z","parts":[{"name":"tool quill","why":%q}]}`, state, why))
		return h
	}
	w.source.beat(nut, checks("passed", ""))
	passed := w.mark("")
	w.source.beat(nut, checks("failed", "it is away"))
	failed, open := w.mark(""), w.mark("?all=1")
	if failed == passed {
		t.Error("a machine check that fails does not change the mark")
	}
	w.source.beat(nut, checks("failed", "it is broken"))
	if w.mark("") != failed || w.mark("?all=1") == open {
		t.Error("a new reason of a part changes the mark of a page that does not show it, or not of one that does")
	}

	gone, prime, fails := attic, attic, nut
	gone.Gone = true
	prime.Prime = true
	agent.State = cloud.Failing
	fails.Agents = []cloud.Agent{agent}
	named := attic
	named.Offer = offers("2.3.32", "0123abcd", 2, 2, `,"short":"far"`)
	owns := attic
	owns.Does = "own"
	less := owns
	less.Chose = "work"
	waiting := nut
	waiting.Offer = offers("2.3.32", "0123abcd", 6, 6, `,"waits":{"sto_5":"waits for a machine with ink"}`)
	runs := attic
	runs.Offer = offers("2.3.32", "0123abcd", 2, 2, `,"can_run":["tester"]`)
	limited := nut
	agent.State, agent.Until = cloud.AtLimit, now.Add(time.Hour)
	limited.Agents = []cloud.Agent{agent}
	for name, hosts := range map[string][]cloud.Host{"a machine that is gone": {nut, gone}, "another prime": {nut, prime}, "an agent that fails": {fails, attic}, "an agent at its limit": {limited, attic}, "a machine less": {nut}, "a new short name": {nut, named}, "a machine that can run something else": {nut, runs}, "a machine that does something else": {nut, owns}, "a machine that does less than was chosen": {nut, less}, "a new reason of the prime": {waiting, attic}} {
		w.source.beat(hosts...)
		if w.mark("") == narrow {
			t.Errorf("AC3: %s does not change the mark", name)
		}
	}
	w.source.beat(nut, attic)
	w.must(w.book.Describe("sto_5", "verse", nil, patron))
	if w.mark("") == narrow {
		t.Error("AC3: an event does not change the mark")
	}
}

func TestAnAskingThatCannotBeAnsweredSaysSoAC3(t *testing.T) {
	t.Parallel()
	for status, fault := range map[int]error{http.StatusServiceUnavailable: errors.New("the database is away"), http.StatusNotFound: cloud.ErrNotFound} {
		w := filled(t)
		w.source.unseen = fault
		if rec := w.get(changes); rec.Code != status {
			t.Errorf("AC3: with %v an asking answers %d and not %d", fault, rec.Code, status)
		}
		if body := w.page(home + "status"); strings.Contains(body, `data-mark=""`) != (status == http.StatusServiceUnavailable) {
			t.Errorf("AC3: with %v a page has the mark %q", fault, between(body, `data-mark="`, `"`))
		}
		if rec := w.get("/f/changes"); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("AC3: with %v an asking for the list answers %d", fault, rec.Code)
		}
		if body := w.page("/f/"); !strings.Contains(body, `data-mark=""`) || !strings.Contains(body, "Scriptorium") {
			t.Errorf("AC3: with %v the list is not shown, or has a mark", fault)
		}
	}
}

func TestWhoeverOnlyFollowsIsToldOnlyHowFarTheFactoryIsRead(t *testing.T) {
	t.Parallel()
	w, _ := unreadWorld(t)
	w.source.beat(working(4, "nut"))
	marks := func(when string) string {
		t.Helper()
		var all []string
		for _, right := range []string{engine.RightFollow, engine.RightManage} {
			w.source.rights = []string{right}
			w.restart()
			var said struct {
				Mark string
				Seen map[string]time.Time
			}
			body := w.page(changes)
			w.must(json.Unmarshal([]byte(body), &said))
			if said.Mark == "" || said.Seen == nil || len(said.Seen) != 0 {
				t.Errorf("%s whoever has only the right %s is told %s", when, right, body)
			}
			all = append(all, said.Mark)
		}
		if all[0] != all[1] {
			t.Errorf("%s the marks are %q", when, all)
		}
		return all[0]
	}
	first := marks("before anything is read")
	w.round()
	part := marks("after a part was read")
	w.makes()
	made := marks("once the state is made")
	if all := []string{first, part, made}; len(slices.Compact(slices.Sorted(slices.Values(all)))) != 3 {
		t.Errorf("the marks while the state is made are %q", all)
	}
	w.source.events["fac_1"] = ledger.Append(w.source.events["fac_1"], w.source.events["fac_1"][unread-1])
	w.must(w.source.settled(t.Context()))
	w.source.beat(working(4, "nut"), working(5, "attic"))
	if later := marks("after an event and a machine"); later != made {
		t.Error("the mark tells whoever only follows of an event or a machine")
	}
	w.source.rights = []string{engine.RightAsk}
	if got, none := w.get(changes), w.get("/f/fac_9/changes"); got.Code != http.StatusNotFound || got.Body.String() != none.Body.String() {
		t.Errorf("whoever may neither see, follow nor manage is answered %d: %s", got.Code, got.Body)
	}
}
