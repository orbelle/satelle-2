package host

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	letters = `name = "letters"
start = "draft"
[steps.draft]
gates = ["liked"]
pass = "bag"
fail = "aside"
[steps.bag]
queue = "post"
pass = "sent"
[steps.sent]
end = true
[steps.aside]
park = true
[steps.burnt]
end = true
[[route]]
from = ["*"]
to = "aside"
[[route]]
from = ["aside"]
to = "@prior"
[[route]]
from = ["*", "aside"]
to = "burnt"
by = ["editor"]
[gates.liked]
person = "reader"
[queues.post]
workflow = "small"
start = "person"
min = 1
`
	people = "[people]\nann = [\"reader\", \"editor\"]\nbo = []\n"
)

type desk struct {
	*site
	held    *store.Server
	account int64
	a, b    *member
}

func newLetters(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	at := filepath.Join(w.Root, folder)
	write(t, filepath.Join(at, "workflows", "letters.toml"), letters)
	write(t, filepath.Join(at, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n")
	write(t, filepath.Join(at, "workflows", "rules.toml"), "[workflows]\ndefault = \"letters\"\n")
	config, err := os.ReadFile(filepath.Join(at, configFile))
	must(t, err)
	write(t, filepath.Join(at, configFile), string(config)+people)
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Letters")
	w.apply()
	return w
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{site: newSite(t, cloudtest.Migrated(t))}
	w := newLetters(t)
	d.a, d.b = d.member(w, false), d.member(w.clone(), false)
	_, err := d.a.Join(t.Context(), d.a.server)
	must(t, err)
	d.held, err = store.OpenServer(t.Context(), d.Setup(cloudtest.Ann), nil, log.New(io.Discard, "", 0))
	must(t, err)
	t.Cleanup(d.held.Close)
	session, err := d.held.SignIn(t.Context(), cloudtest.Ann.Subject)
	must(t, err)
	who, err := d.held.Session(t.Context(), session)
	must(t, err)
	d.account = who.ID
	return d
}

func (d *desk) send(by string, a cloud.Act) {
	d.t.Helper()
	must(d.t, d.held.Send(d.t.Context(), store.Account{ID: d.account, Principal: by}, "trial", a))
	d.a.share.hurry.Store(true)
}

func (d *desk) settled(id string) ledger.Event {
	d.t.Helper()
	d.a.until(id+" is settled", func() bool {
		acts, err := d.held.Acts(d.t.Context(), d.account, "trial", id)
		return err == nil && len(acts) == 1 && acts[0].Event != 0
	})
	events, err := d.held.Events(d.t.Context(), d.account, "trial", 0)
	must(d.t, err)
	found := slices.DeleteFunc(events, func(e ledger.Event) bool { return e.Session != id })
	if len(found) != 1 {
		d.t.Fatalf("%d events carry %s", len(found), id)
	}
	return found[0]
}

func (d *desk) refused(id, why string) ledger.Event {
	d.t.Helper()
	e := d.settled(id)
	var said notDone
	must(d.t, json.Unmarshal([]byte(e.Evidence), &said))
	if e.Operation != cloud.OpRefused || !strings.Contains(said.Reason, why) {
		d.t.Errorf("%s: %s %s, and not a refusal with %q", id, e.Operation, e.Evidence, why)
	}
	return e
}

func (m *member) asks(id string) (it engine.Item, asked uint64) {
	m.t.Helper()
	m.until(id+" asks a person", func() bool {
		it, _ = m.item(id)
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for _, open := range state.Items[id].Open {
				if open.Kind == engine.KindPerson {
					asked = open.Event()
				}
			}
		})
		return asked != 0
	})
	return it, asked
}

func TestAC2ThePrimeRecordsAnActAsThePersonOnTheWeb(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, _ := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_stop", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy, Reason: "not now"})
	is := func(e ledger.Event, operation, subject string) {
		t.Helper()
		if e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web || e.Operation != operation || e.Subject != subject && subject != "" {
			t.Errorf("AC2: the event is %+v", e)
		}
	}
	e := d.settled("act_stop")
	is(e, engine.OpMoved, "sto_1")
	if !strings.Contains(e.Evidence, "not now") {
		t.Errorf("AC2: the reason is not in the ledger: %s", e.Evidence)
	}
	it, _ = d.a.item("sto_1")
	d.send("ann", cloud.Act{ID: "act_wrong", What: cloud.ActMove, About: "sto_1", To: "sent", For: it.EnteredBy})
	is(d.refused("act_wrong", "the workflow has no route for sto_1 from aside to sent"), cloud.OpRefused, "sto_1")
	d.send("ann", cloud.Act{ID: "act_on", What: cloud.ActMove, About: "sto_1", To: "draft", For: it.EnteredBy})
	is(d.settled("act_on"), engine.OpMoved, "sto_1")
	d.send("ann", cloud.Act{ID: "act_none", What: cloud.ActStart, About: "post"})
	d.refused("act_none", "queue post holds nothing that waits")
	_, asked := d.a.asks("sto_1")
	d.send("ann", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes, Reason: "I like it"})
	is(d.settled("act_yes"), engine.OpFinished, "sto_1")
	d.a.until("the letter waits in its queue", func() bool { it, _ := d.a.item("sto_1"); return it.Step == "bag" })
	d.send("ann", cloud.Act{ID: "act_start", What: cloud.ActStart, About: "post"})
	is(d.settled("act_start"), engine.OpCreated, "")
	d.a.until("the letter is sent", func() bool { return d.a.ended("sto_1") })
	d.send("ann", cloud.Act{ID: "act_burn", What: "burn", About: "sto_1"})
	d.refused("act_burn", "does not know the act burn")
}

func TestAC3AnActSentWithoutTheRightIsRefusedByThePrime(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, asked := d.a.asks("sto_1")
	d.send("eve", cloud.Act{ID: "act_eve", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy})
	if e := d.refused("act_eve", "eve is not one of the people of this factory"); e.Actor != "eve" {
		t.Errorf("AC3: the refusal is of %s", e.Actor)
	}
	d.send("bo", cloud.Act{ID: "act_burn", What: cloud.ActMove, About: "sto_1", To: "burnt", For: it.EnteredBy})
	d.refused("act_burn", "is for editor, and bo is not one")
	d.send("bo", cloud.Act{ID: "act_yes", What: cloud.ActAnswer, About: "sto_1", For: asked, Answer: cloud.Yes})
	d.refused("act_yes", "is for the person reader to answer, and bo is not")
	if now, _ := d.a.item("sto_1"); now.EnteredBy != it.EnteredBy || len(now.Open) != 1 {
		t.Errorf("AC3: the story was changed: %+v", now)
	}
}

func TestAC4AnActForAStepThatWasLeftOrWithNoStepIsRefused(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.a.serve()
	d.a.raise("sto_1")
	it, asked := d.a.asks("sto_1")
	must(t, d.a.Book.Move("sto_1", "aside", "", "stop", ann))
	aside, _ := d.a.item("sto_1")
	for id, a := range map[string]cloud.Act{
		"act_old_move": {What: cloud.ActMove, To: "burnt", For: it.EnteredBy}, "act_no_move": {What: cloud.ActMove, To: "burnt"},
		"act_old_answer": {What: cloud.ActAnswer, Answer: cloud.Yes, For: asked}, "act_no_answer": {What: cloud.ActAnswer, Answer: cloud.Yes},
	} {
		a.ID, a.About = id, "sto_1"
		d.send("ann", a)
		d.refused(id, "sto_1 is now at aside")
	}
	if now, _ := d.a.item("sto_1"); now.EnteredBy != aside.EnteredBy {
		t.Errorf("AC4: the story moved to %s", now.Step)
	}
}

func TestAC4TheNextPrimeDoesWhatTheLastOneDidNotSendAndOnlyOnce(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.a.raise("sto_1")
	must(t, d.a.send(t.Context()))
	_, err := d.b.Join(t.Context(), d.b.server)
	must(t, err)
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.primes SET until = clock_timestamp()", "UPDATE cloud.hosts SET serves = clock_timestamp()")
	it, _ := d.a.item("sto_1")
	act := cloud.Act{ID: "act_stop", By: "ann", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy}
	d.send("ann", act)
	must(t, d.a.obey([]cloud.Act{act}))
	if now, _ := d.a.item("sto_1"); now.Step != "aside" {
		t.Fatalf("the first prime did not do it: %s", now.Step)
	}
	d.b.serve()
	d.settled("act_stop")
	n := len(d.b.events0())
	must(t, d.b.obey([]cloud.Act{act, act}))
	act.Back = true
	must(t, d.b.obey([]cloud.Act{act}))
	if now := len(d.b.events0()); now != n {
		t.Errorf("AC4: an act that is in the ledger made %d more events", now-n)
	}
	d.a.serve()
	d.a.until("both hold one ledger", func() bool { return slices.Equal(d.a.events0(), d.b.events0()) })
	if e := d.settled("act_stop"); e.Operation != engine.OpMoved {
		t.Errorf("AC4: the event is %+v", e)
	}
}

func TestAC5WhatWasTakenBackIsNotDoneAndTheLedgerSaysSo(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	it, err := w.item("sto_1")
	must(t, err)
	must(t, w.obey([]cloud.Act{{ID: "act_stop", By: "ann", What: cloud.ActMove, About: "sto_1", To: "aside", For: it.EnteredBy, Back: true}}))
	events, err := w.store.Read(0)
	must(t, err)
	if e := events[len(events)-1]; e.Operation != cloud.OpTakenBack || e.Session != "act_stop" || e.Subject != "sto_1" || e.Host != cloud.Web || e.Actor != "ann" {
		t.Errorf("AC5: the ledger says %+v", e)
	}
	if now, _ := w.item("sto_1"); now.Step != "draft" {
		t.Errorf("AC5: it was done all the same: %s", now.Step)
	}
}
