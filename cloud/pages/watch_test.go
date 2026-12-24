package pages_test

import (
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

const changes = "/f/fac_1/changes"

func (w *world) restart() { w.handler = pages.New(w.source, site, pages.Kept) }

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
		if w.source.calls != 0 || w.source.asked != 0 || w.source.others != 0 {
			t.Errorf("AC3: 120 askings read the ledger %d times, the machines %d times and the rest %d times", w.source.calls, w.source.asked, w.source.others)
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
	nuc := cloud.Host{ID: 4, Machine: "nuc", Prime: true, Serves: true, Seen: now, Agents: []cloud.Agent{agent}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")}
	attic := cloud.Host{ID: 7, Machine: "attic", Serves: true, Seen: now, Offer: offers("2.3.32", "0123abcd", 2, 2, "")}
	w.source.beat(nuc, attic)
	narrow, wide, troubles := w.mark(""), w.mark("?all=1"), w.mark("?less=1")

	beat := attic
	beat.Seen = now.Add(15 * time.Second)
	w.source.beat(nuc, beat)
	if w.mark("") != narrow || w.mark("?all=1") != wide || w.mark("?less=1") != troubles {
		t.Error("AC3: a beat changes the mark")
	}
	loaded := nuc
	loaded.Offer = json.RawMessage(strings.Replace(string(nuc.Offer), "93.5", "12.5", 1))
	w.source.beat(loaded, attic)
	if w.mark("") != narrow || w.mark("?all=1") == wide {
		t.Error("AC3: a load changes the mark of a page that does not show it, or not of one that does")
	}
	if w.mark("?less=1") != troubles {
		t.Error("a new measure of a calm machine changes the mark of Active")
	}
	held := attic
	held.Offer = offers("2.3.32", "0123abcd", 1, 2, "")
	w.source.beat(nuc, held)
	if w.mark("") != narrow || w.mark("?less=1") == troubles {
		t.Error("a machine that takes less changes the mark of a page that does not show it, or not that of Active")
	}

	taking := w.mark("?less=1")
	held.Offer = json.RawMessage(strings.Replace(string(held.Offer), `"by":"cpu use"`, `"by":"free memory"`, 1))
	w.source.beat(nuc, held)
	if w.mark("?less=1") == taking {
		t.Error("another limit at the same number does not change the mark of the pages that show it")
	}
	short := nuc
	short.Offer = roomIn(nuc.Offer, `{"items":1,"since":"2026-12-24T11:02:00Z","full":[4]}`)
	w.source.beat(short, attic)
	if w.mark("") != narrow || w.mark("?less=1") == troubles {
		t.Error("work that waits for a place changes the mark of a page that does not show it, or not that of Active")
	}

	w.source.issues = []troubled{{cloud.Issue{ID: "iss_00000001", Key: "issue-room", Level: 1}, map[string]bool{"ann": true}}}
	w.source.beat(nuc, attic)
	if w.mark("") != narrow || w.mark("?less=1") == troubles {
		t.Error("a cleared issue changes the mark of a page that does not show it, or not that of Active")
	}
	w.source.issues = nil

	gone, prime, fails := attic, attic, nuc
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
	waiting := nuc
	waiting.Offer = offers("2.3.32", "0123abcd", 6, 6, `,"waits":{"sto_5":"waits for a machine with ink"}`)
	limited := nuc
	agent.State, agent.Until = cloud.AtLimit, now.Add(time.Hour)
	limited.Agents = []cloud.Agent{agent}
	for name, hosts := range map[string][]cloud.Host{"a machine that is gone": {nuc, gone}, "another prime": {nuc, prime}, "an agent that fails": {fails, attic}, "an agent at its limit": {limited, attic}, "a machine less": {nuc}, "a new short name": {nuc, named}, "a machine that does something else": {nuc, owns}, "a machine that does less than was chosen": {nuc, less}, "a new reason of the prime": {waiting, attic}} {
		w.source.beat(hosts...)
		if w.mark("") == narrow {
			t.Errorf("AC3: %s does not change the mark", name)
		}
	}
	w.source.beat(nuc, attic)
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
		if body := w.page("/f/fac_1/"); !strings.Contains(body, `data-mark=""`) {
			t.Errorf("AC3: with %v the page has a mark", fault)
		}
		if rec := w.get("/f/changes"); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("AC3: with %v an asking for the list answers %d", fault, rec.Code)
		}
		if body := w.page("/f/"); !strings.Contains(body, `data-mark=""`) || !strings.Contains(body, "Scriptorium") {
			t.Errorf("AC3: with %v the list is not shown, or has a mark", fault)
		}
	}
}

func TestAnOpenPageIsToldToFetchItselfOnceAWaitBecomesAnIssue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for path, shown := range map[string]string{home: `id="issue-queue-monday"`, "/f/": `>Issues</a></dt> <dd class="tone-waiting">1</dd>`} {
			w := slowed(t, func(set *engine.Set) {
				monday := set.Queues["monday"]
				monday.Min = 5
				set.Queues["monday"] = monday
			})
			w.raise("sto_1")
			w.queued("sto_1")
			stop := w.follows()
			var ask, mark string
			open := func() (body string) {
				t.Helper()
				body = w.page(path)
				ask, mark = html.UnescapeString(between(body, `data-ask="`, `"`)), between(body, `data-mark="`, `"`)
				return body
			}
			told := func() bool {
				t.Helper()
				var said struct{ Mark string }
				read := w.source.calls
				w.must(json.Unmarshal([]byte(w.page(ask)), &said))
				if said.Mark == "" || w.source.calls != read {
					t.Fatalf("%s: an asking answers %q and reads the ledger %d times", path, said.Mark, w.source.calls-read)
				}
				return said.Mark != mark
			}
			if body := open(); strings.Contains(body, shown) || told() {
				t.Errorf("%s: at first it shows the issue, or is told to fetch itself", path)
			}
			time.Sleep(2*time.Hour - time.Second)
			if told() {
				t.Errorf("%s: it is told to fetch itself before the time is over", path)
			}
			time.Sleep(time.Second)
			if !told() {
				t.Errorf("%s: it is not told to fetch itself once the time is over", path)
			}
			time.Sleep(10 * time.Second)
			if body := open(); !strings.Contains(body, shown) || told() {
				t.Errorf("%s: the new page does not show the issue, or is told to fetch itself again", path)
			}
			time.Sleep(time.Hour)
			if told() {
				t.Errorf("%s: it is told to fetch itself again later", path)
			}
			stop()
		}
	})
}
