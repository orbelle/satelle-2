package work_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAStoryIsKeptInAnOutageAndCarriedOutOnce(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	a.RaiseAt("sto_there")
	a.Until("it ends", func() bool { return a.Ended("sto_there") })
	a.SentAll()
	a.CutOff()
	b.CutOff()
	var away factory.Away
	if err := a.MayChange(t.Context(), "story new"); !errors.As(err, &away) || !away.Since.Equal(a.At().Away) {
		t.Fatalf("AC4: within the lease a story is not kept: %v", err)
	}
	hosttest.Must(t, a.MayChange(t.Context(), "move"))
	hosttest.Holds(t, b.MayChange(t.Context(), "story new"), "story new is refused here")
	id, err := a.KeepStory(t.Context(), a.Worded("one"), hosttest.Ann)
	hosttest.Must(t, err)
	hosttest.Must(t, a.KeepWords(t.Context(), id, a.Worded("two"), hosttest.Ann))
	hosttest.Must(t, a.KeepWords(t.Context(), "sto_there", a.Worded("three"), hosttest.Ann))
	if err := a.KeepWords(t.Context(), "sto_none", a.Worded("x"), hosttest.Ann); err == nil {
		t.Error("AC4: the words of a story that is not there are kept")
	}
	now, err := a.Status(t.Context())
	hosttest.Must(t, err)
	if !slices.ContainsFunc(now.Waits, func(l factory.Line) bool {
		return l.Item == id && l.Title == "two" && strings.Contains(l.What, "waits for the server")
	}) {
		t.Errorf("AC4: status does not show what is kept: %+v", now.Waits)
	}
	if _, err := a.Item(id); err == nil {
		t.Fatal("AC4: the story is in the ledger before the server answers")
	}
	s.Passes(time.Hour, a, b)
	hosttest.Holds(t, a.MayChange(t.Context(), "move"), "move is refused here")
	a.Cut.Store(false)
	b.Cut.Store(false)
	b.Until("the other machine has the story", func() bool { return b.Ended(id) })
	if it, err := b.Item(id); err != nil || it.Title != "two" {
		t.Errorf("AC4: it says %q: %v", it.Title, err)
	}
	b.Until("the refusal is recorded", func() bool {
		list, err := b.Missed()
		return err == nil && len(list) == 1 && list[0].Item == "sto_there"
	})
	if list, err := a.KeptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}

	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	id, err = w.KeepStory(t.Context(), w.Worded("new"), hosttest.Ann)
	hosttest.Must(t, err)
	hosttest.Must(t, w.KeepWords(t.Context(), "sto_1", w.Worded("other words"), hosttest.Ann))
	files := map[string][]byte{}
	for _, of := range []string{id, "sto_1"} {
		data, err := os.ReadFile(w.KeptFile(of))
		hosttest.Must(t, err)
		files[of] = data
	}
	hosttest.Must(t, w.CarryOutKept())
	for of, data := range files {
		hosttest.Write(t, w.KeptFile(of), string(data))
	}
	hosttest.Must(t, w.CarryOutKept())
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	if got := append(hosttest.Operations(events, id), hosttest.Operations(events, "sto_1")...); !slices.Equal(got, []string{engine.OpCreated, engine.OpCreated, engine.OpReworded}) {
		t.Errorf("AC4: after a crash the ledger holds %v", got)
	}
	if list, _ := w.Missed(); len(list) != 0 || factory.Exists(w.KeptFile(id)) {
		t.Errorf("AC4: after a crash it is refused or kept: %+v", list)
	}
}

func TestAStoryThatAScriptRaisesInAnOutageIsKeptOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	o := cloud.Order{ID: "run_1", What: cloud.ActNew, Story: &cloud.Story{Title: "one", Repository: "child"}}
	id, waits, err := w.KeepOrder(t.Context(), o)
	hosttest.Must(t, err)
	if !waits {
		t.Error("AC4: it is not said that the story waits")
	}
	same := func(when string, waits bool) {
		t.Helper()
		if got, kept, err := w.KeepOrder(t.Context(), o); err != nil || got != id || kept != waits {
			t.Errorf("AC4: %s it is %q %v %v, and not %s", when, got, kept, err, id)
		}
	}
	same("when the script runs again in the outage", true)
	hosttest.Must(t, w.CarryOutKept())
	same("when the story was carried out", false)
	if got, _, err := w.Do(t.Context(), o); err != nil || got != id {
		t.Errorf("AC4: when the prime is asked again it is %q %v, and not %s", got, err, id)
	}
	if list, err := w.KeptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}
	if it, err := w.Item(id); err != nil || it.Title != "one" {
		t.Errorf("AC4: the ledger holds %+v %v", it, err)
	}
}

func TestARequestMadeInAnOutageIsRaisedOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewNotes(t)
	wish := func(link string) factory.Story {
		return factory.Story{Text: "A lamp\nplease", Source: "mail", Link: "https://mail.example/" + link}
	}
	keeps := func(link string) string {
		t.Helper()
		id, waits, err := w.KeepRequest(t.Context(), wish(link), nil, false, hosttest.Ann)
		if err != nil || !waits {
			t.Fatalf("the request is not kept: %v", err)
		}
		return id
	}
	id := keeps("1")
	if again := keeps("1"); again != id {
		t.Errorf("the same link is kept as %s and as %s", id, again)
	}
	asked := cloud.Story(wish("1"))
	order := cloud.Order{ID: "run_1", What: cloud.ActRequest, Story: &asked}
	if got, waits, err := w.KeepOrder(t.Context(), order); err != nil || !waits || got != id {
		t.Errorf("a script that asks for the same is given %q %v, and not %s", got, err, id)
	}
	hosttest.Must(t, w.KeepWords(t.Context(), id, w.Worded("Two lamps"), hosttest.Ann))
	late := keeps("2")
	first, err := w.Request(t.Context(), wish("2"), nil, false, hosttest.Ann)
	hosttest.Must(t, err)
	hosttest.Must(t, w.CarryOutKept())
	it, err := w.Item(id)
	if err != nil || it.Title != "Two lamps" || it.Workflow != "note" || it.Origin != (engine.Origin{Source: "mail", Link: "https://mail.example/1"}) {
		t.Errorf("after the outage the request is %+v %v", it, err)
	}
	if _, err := w.Item(late); err == nil {
		t.Error("what another machine raised meanwhile is raised again")
	}
	if list, err := w.Missed(); err != nil || len(list) != 1 || !strings.Contains(list[0].Reason, first) {
		t.Errorf("it is not said that it was raised as %s: %+v %v", first, list, err)
	}
	if got, _, err := w.Do(t.Context(), order); err != nil || got != id {
		t.Errorf("the script that asks again is given %q %v, and not %s", got, err, id)
	}
	if got, waits, err := w.KeepRequest(t.Context(), wish("1"), nil, false, hosttest.Ann); err != nil || waits || got != id {
		t.Errorf("in the next outage the same link is %q %v %v, and not %s", got, waits, err, id)
	}
}

func TestARequestAboutTheProcessKeepsItsMarkUntilAMachineIsPrime(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGoverned(t)
	id, waits, err := w.KeepRequest(t.Context(), factory.Story{Text: "one gate less"}, nil, true, hosttest.Ann)
	if err != nil || !waits {
		t.Fatalf("the request is not kept: %v", err)
	}
	of, waits, err := w.KeepOrder(t.Context(), cloud.Order{ID: "run_1", What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: "a softer pen"}})
	if err != nil || !waits {
		t.Fatalf("the request of a script is not kept: %v", err)
	}
	hosttest.Must(t, w.CarryOutKept())
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	for _, id := range []string{id, of} {
		if it, err := w.Item(id); err != nil || !it.Process {
			t.Errorf("after the outage it is %+v %v", it, err)
		}
		if slices.ContainsFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait }) {
			t.Errorf("%s starts work: %+v", id, due)
		}
	}
}

func TestAnOrderThatComesAgainAfterAnOutageFindsWhatWasKept(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	order := func(id, what, about, title string) cloud.Order {
		return cloud.Order{ID: id, What: what, About: about, Story: &cloud.Story{Title: title, Repository: "child"}}
	}
	raised := order("run_new", cloud.ActNew, "", "one")
	id, _, err := w.KeepOrder(t.Context(), raised)
	hosttest.Must(t, err)
	hosttest.Must(t, w.KeepWords(t.Context(), id, w.Worded("of a person"), hosttest.Ann))
	if got, _, err := w.Do(t.Context(), raised); err != nil || got != id {
		t.Fatalf("AC4: the order is answered with %q %v, and not %s", got, err, id)
	}
	if it, err := w.Item(id); err != nil || it.Title != "of a person" {
		t.Errorf("AC4: the ledger holds %+v %v", it, err)
	}

	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	revised := order("run_change", cloud.ActChange, "sto_1", "of a script")
	_, _, err = w.KeepOrder(t.Context(), revised)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Reword("sto_1", engine.Created{Title: "later", Repository: "child"}, hosttest.Ann))
	for range 2 {
		answers, err := w.Orders(t.Context(), nil, []cloud.Order{revised})
		if err != nil || len(answers) != 1 || !strings.Contains(answers[0].Refused, "sto_1 was changed since this was asked") {
			t.Errorf("AC4: words that came too late are answered with %+v %v", answers, err)
		}
	}
	if _, _, err := w.KeepOrder(t.Context(), revised); err == nil {
		t.Error("AC4: words that came too late are kept again")
	}
	if it, err := w.Item("sto_1"); err != nil || it.Title != "later" {
		t.Errorf("AC4: words that came too late are in the ledger: %+v %v", it, err)
	}
	if list, err := w.KeptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}

	untagged := order("run_untagged", cloud.ActChange, "sto_1", "without the tag")
	_, _, err = w.KeepOrder(t.Context(), untagged)
	hosttest.Must(t, err)
	_, err = w.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, "", engine.Client("ann", "ann"))
	hosttest.Must(t, err)
	answers, err := w.Orders(t.Context(), nil, []cloud.Order{untagged})
	if err != nil || len(answers) != 1 || !strings.Contains(answers[0].Refused, "sto_1 was changed since this was asked") {
		t.Errorf("words from before a tag was set are answered with %+v %v", answers, err)
	}
	if _, _, err := w.KeepOrder(t.Context(), untagged); err == nil {
		t.Error("words from before a tag was set are kept again")
	}
	if it, err := w.Item("sto_1"); err != nil || it.Title != "later" || !slices.Equal(it.Tags, []string{"epic:web"}) {
		t.Errorf("words from before a tag was set are in the ledger: %+v %v", it, err)
	}
}

func TestAnOrderWhoseWordsWereReplacedInAnOutageIsDoneOnce(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	keeps := func(id, what, about, title string) (cloud.Order, string) {
		t.Helper()
		o := cloud.Order{ID: id, What: what, About: about, Story: &cloud.Story{Title: title, Repository: "child"}}
		made, _, err := w.KeepOrder(t.Context(), o)
		hosttest.Must(t, err)
		return o, made
	}
	said := func(id, title string, orders ...cloud.Order) {
		t.Helper()
		for _, o := range orders {
			if got, _, err := w.Do(t.Context(), o); err != nil || got != id {
				t.Errorf("AC4: order %s is answered with %q %v, and not %s", o.ID, got, err, id)
			}
		}
		if it, err := w.Item(id); err != nil || it.Title != title {
			t.Errorf("AC4: the ledger holds %+v %v, and not %q", it, err, title)
		}
	}
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
	first, _ := keeps("run_first", cloud.ActChange, "sto_1", "of a script")
	second, _ := keeps("run_second", cloud.ActChange, "sto_1", "of another")
	hosttest.Must(t, w.KeepWords(t.Context(), "sto_1", w.Worded("of a person"), hosttest.Ann))
	keeps("run_first", cloud.ActChange, "sto_1", "of a script")
	raised, id := keeps("run_new", cloud.ActNew, "", "new")
	revised, _ := keeps("run_change", cloud.ActChange, id, "new words")
	kept := map[string][]byte{}
	for _, of := range []string{id, "sto_1"} {
		data, err := os.ReadFile(w.KeptFile(of))
		hosttest.Must(t, err)
		kept[of] = data
	}
	hosttest.Must(t, w.CarryOutKept())
	head, err := w.Store.Last()
	hosttest.Must(t, err)
	for of, data := range kept {
		hosttest.Write(t, w.KeptFile(of), string(data))
	}
	said("sto_1", "of a person", first, second)
	said(id, "new words", raised, revised)
	if now, err := w.Store.Last(); err != nil || now != head {
		t.Errorf("AC4: when all of it came again the ledger went from %d to %d: %v", head, now, err)
	}

	late, _ := keeps("run_late", cloud.ActChange, "sto_1", "too late")
	hosttest.Must(t, w.KeepWords(t.Context(), "sto_1", w.Worded("too late as well"), hosttest.Ann))
	hosttest.Must(t, w.Book.Reword("sto_1", engine.Created{Title: "later", Repository: "child"}, hosttest.Ann))
	for range 2 {
		_, _, err := w.Do(t.Context(), late)
		hosttest.Holds(t, err, "sto_1 was changed since this was asked")
	}
	said("sto_1", "later")
}

func TestAnOldOutageKeepsNothingWaitingWhenServeDoesNotRun(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, _ := s.Pair()
	a.Cut.Store(true)
	gone := time.Now().Add(-time.Hour)
	hosttest.Must(t, a.SetJoined(func(j *factory.Membership) *factory.Membership {
		j.Away = gone
		j.Hosts = []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}}
		return j
	}))
	var away factory.Away
	if err := a.MayChange(t.Context(), "story revise"); !errors.As(err, &away) || !away.Since.Equal(gone) {
		t.Errorf("AC4: with the server away the story is not kept: %v", err)
	}
	a.Cut.Store(false)
	err := a.MayChange(t.Context(), "story revise")
	if hosttest.Holds(t, err, "no machine is prime now"); errors.As(err, &away) {
		t.Errorf("AC4: the server answers, and the story is kept: %v", err)
	}
}
