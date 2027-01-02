package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) worded(title string) string {
	w.t.Helper()
	file := filepath.Join(w.t.TempDir(), "story.toml")
	write(w.t, file, "title = \""+title+"\"\nrepository = \"child\"\n")
	return file
}

func TestAStoryIsKeptInAnOutageAndCarriedOutOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, b := s.pair()
		a.serve()
		a.says("this machine is prime under number")
		b.serve()
		b.says("and this machine stands by")
		a.raise("sto_there")
		a.until("it ends", func() bool { return a.ended("sto_there") })
		a.sentAll()
		a.cutOff()
		b.cutOff()
		var away Away
		if err := a.MayChange(t.Context(), "story new"); !errors.As(err, &away) || !away.Since.Equal(a.at().Away) {
			t.Fatalf("AC4: within the lease a story is not kept: %v", err)
		}
		must(t, a.MayChange(t.Context(), "move"))
		holds(t, b.MayChange(t.Context(), "story new"), "story new is refused here")
		id, err := a.KeepStory(t.Context(), a.worded("one"), ann)
		must(t, err)
		must(t, a.KeepWords(t.Context(), id, a.worded("two"), ann))
		must(t, a.KeepWords(t.Context(), "sto_there", a.worded("three"), ann))
		if err := a.KeepWords(t.Context(), "sto_none", a.worded("x"), ann); err == nil {
			t.Error("AC4: the words of a story that is not there are kept")
		}
		now, err := a.Status(t.Context())
		must(t, err)
		if !slices.ContainsFunc(now.Waits, func(l Line) bool {
			return l.Item == id && l.Title == "two" && strings.Contains(l.What, "waits for the server")
		}) {
			t.Errorf("AC4: status does not show what is kept: %+v", now.Waits)
		}
		if _, err := a.item(id); err == nil {
			t.Fatal("AC4: the story is in the ledger before the server answers")
		}
		s.passes(time.Hour, a, b)
		holds(t, a.MayChange(t.Context(), "move"), "move is refused here")
		a.cut.Store(false)
		b.cut.Store(false)
		b.until("the other machine has the story", func() bool { return b.ended(id) })
		if it, err := b.item(id); err != nil || it.Title != "two" {
			t.Errorf("AC4: it says %q: %v", it.Title, err)
		}
		b.until("the refusal is recorded", func() bool {
			list, err := b.missed()
			return err == nil && len(list) == 1 && list[0].Item == "sto_there"
		})
		if list, err := a.keptStories(); err != nil || len(list) != 0 {
			t.Errorf("AC4: it is still kept: %+v %v", list, err)
		}

		w := newSmall(t)
		w.apply()
		must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
		id, err = w.KeepStory(t.Context(), w.worded("new"), ann)
		must(t, err)
		must(t, w.KeepWords(t.Context(), "sto_1", w.worded("other words"), ann))
		files := map[string][]byte{}
		for _, of := range []string{id, "sto_1"} {
			data, err := os.ReadFile(w.keptFile(of))
			must(t, err)
			files[of] = data
		}
		must(t, w.carryOutKept())
		for of, data := range files {
			write(t, w.keptFile(of), string(data))
		}
		must(t, w.carryOutKept())
		events, err := w.store.Read(0)
		must(t, err)
		if got := append(operations(events, id), operations(events, "sto_1")...); !slices.Equal(got, []string{engine.OpCreated, engine.OpCreated, engine.OpReworded}) {
			t.Errorf("AC4: after a crash the ledger holds %v", got)
		}
		if list, _ := w.missed(); len(list) != 0 || exists(w.keptFile(id)) {
			t.Errorf("AC4: after a crash it is refused or kept: %+v", list)
		}
	})
}

func TestAStoryThatAScriptRaisesInAnOutageIsKeptOnce(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	o := cloud.Order{ID: "run_1", What: cloud.ActNew, Story: &cloud.Story{Title: "one", Repository: "child"}}
	id, waits, err := w.keepOrder(t.Context(), o)
	must(t, err)
	if !waits {
		t.Error("AC4: it is not said that the story waits")
	}
	same := func(when string, waits bool) {
		t.Helper()
		if got, kept, err := w.keepOrder(t.Context(), o); err != nil || got != id || kept != waits {
			t.Errorf("AC4: %s it is %q %v %v, and not %s", when, got, kept, err, id)
		}
	}
	same("when the script runs again in the outage", true)
	must(t, w.carryOutKept())
	same("when the story was carried out", false)
	if got, _, err := w.do(t.Context(), o); err != nil || got != id {
		t.Errorf("AC4: when the prime is asked again it is %q %v, and not %s", got, err, id)
	}
	if list, err := w.keptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}
	if it, err := w.item(id); err != nil || it.Title != "one" {
		t.Errorf("AC4: the ledger holds %+v %v", it, err)
	}
}

func TestARequestMadeInAnOutageIsRaisedOnce(t *testing.T) {
	t.Parallel()
	w := newNotes(t)
	wish := func(link string) Story {
		return Story{Text: "A lamp\nplease", Source: "mail", Link: "https://mail.example/" + link}
	}
	keeps := func(link string) string {
		t.Helper()
		id, waits, err := w.KeepRequest(t.Context(), wish(link), nil, false, ann)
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
	if got, waits, err := w.keepOrder(t.Context(), order); err != nil || !waits || got != id {
		t.Errorf("a script that asks for the same is given %q %v, and not %s", got, err, id)
	}
	must(t, w.KeepWords(t.Context(), id, w.worded("Two lamps"), ann))
	late := keeps("2")
	first, err := w.Request(t.Context(), wish("2"), nil, false, ann)
	must(t, err)
	must(t, w.carryOutKept())
	it, err := w.item(id)
	if err != nil || it.Title != "Two lamps" || it.Workflow != "note" || it.Origin != (engine.Origin{Source: "mail", Link: "https://mail.example/1"}) {
		t.Errorf("after the outage the request is %+v %v", it, err)
	}
	if _, err := w.item(late); err == nil {
		t.Error("what another machine raised meanwhile is raised again")
	}
	if list, err := w.missed(); err != nil || len(list) != 1 || !strings.Contains(list[0].Reason, first) {
		t.Errorf("it is not said that it was raised as %s: %+v %v", first, list, err)
	}
	if got, _, err := w.do(t.Context(), order); err != nil || got != id {
		t.Errorf("the script that asks again is given %q %v, and not %s", got, err, id)
	}
	if got, waits, err := w.KeepRequest(t.Context(), wish("1"), nil, false, ann); err != nil || waits || got != id {
		t.Errorf("in the next outage the same link is %q %v %v, and not %s", got, waits, err, id)
	}
}

func TestARequestAboutTheProcessKeepsItsMarkUntilAMachineIsPrime(t *testing.T) {
	t.Parallel()
	w := newGoverned(t)
	id, waits, err := w.KeepRequest(t.Context(), Story{Text: "one gate less"}, nil, true, ann)
	if err != nil || !waits {
		t.Fatalf("the request is not kept: %v", err)
	}
	of, waits, err := w.keepOrder(t.Context(), cloud.Order{ID: "run_1", What: cloud.ActRequest, Process: true, Story: &cloud.Story{Text: "a softer pen"}})
	if err != nil || !waits {
		t.Fatalf("the request of a script is not kept: %v", err)
	}
	must(t, w.carryOutKept())
	due, err := w.Book.Due()
	must(t, err)
	for _, id := range []string{id, of} {
		if it, err := w.item(id); err != nil || !it.Process {
			t.Errorf("after the outage it is %+v %v", it, err)
		}
		if slices.ContainsFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait }) {
			t.Errorf("%s starts work: %+v", id, due)
		}
	}
}

func TestAnOrderThatComesAgainAfterAnOutageFindsWhatWasKept(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	order := func(id, what, about, title string) cloud.Order {
		return cloud.Order{ID: id, What: what, About: about, Story: &cloud.Story{Title: title, Repository: "child"}}
	}
	raised := order("run_new", cloud.ActNew, "", "one")
	id, _, err := w.keepOrder(t.Context(), raised)
	must(t, err)
	must(t, w.KeepWords(t.Context(), id, w.worded("of a person"), ann))
	if got, _, err := w.do(t.Context(), raised); err != nil || got != id {
		t.Fatalf("AC4: the order is answered with %q %v, and not %s", got, err, id)
	}
	if it, err := w.item(id); err != nil || it.Title != "of a person" {
		t.Errorf("AC4: the ledger holds %+v %v", it, err)
	}

	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	revised := order("run_change", cloud.ActChange, "sto_1", "of a script")
	_, _, err = w.keepOrder(t.Context(), revised)
	must(t, err)
	must(t, w.Book.Reword("sto_1", engine.Created{Title: "later", Repository: "child"}, ann))
	for range 2 {
		answers, err := w.orders(t.Context(), nil, []cloud.Order{revised})
		if err != nil || len(answers) != 1 || !strings.Contains(answers[0].Refused, "sto_1 was changed since this was asked") {
			t.Errorf("AC4: words that came too late are answered with %+v %v", answers, err)
		}
	}
	if _, _, err := w.keepOrder(t.Context(), revised); err == nil {
		t.Error("AC4: words that came too late are kept again")
	}
	if it, err := w.item("sto_1"); err != nil || it.Title != "later" {
		t.Errorf("AC4: words that came too late are in the ledger: %+v %v", it, err)
	}
	if list, err := w.keptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}

	untagged := order("run_untagged", cloud.ActChange, "sto_1", "without the tag")
	_, _, err = w.keepOrder(t.Context(), untagged)
	must(t, err)
	_, err = w.Tag([]string{"sto_1"}, []string{"epic:web"}, nil, "", engine.Client("ann", "ann"))
	must(t, err)
	answers, err := w.orders(t.Context(), nil, []cloud.Order{untagged})
	if err != nil || len(answers) != 1 || !strings.Contains(answers[0].Refused, "sto_1 was changed since this was asked") {
		t.Errorf("words from before a tag was set are answered with %+v %v", answers, err)
	}
	if _, _, err := w.keepOrder(t.Context(), untagged); err == nil {
		t.Error("words from before a tag was set are kept again")
	}
	if it, err := w.item("sto_1"); err != nil || it.Title != "later" || !slices.Equal(it.Tags, []string{"epic:web"}) {
		t.Errorf("words from before a tag was set are in the ledger: %+v %v", it, err)
	}
}

func TestAnOrderWhoseWordsWereReplacedInAnOutageIsDoneOnce(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	keeps := func(id, what, about, title string) (cloud.Order, string) {
		t.Helper()
		o := cloud.Order{ID: id, What: what, About: about, Story: &cloud.Story{Title: title, Repository: "child"}}
		made, _, err := w.keepOrder(t.Context(), o)
		must(t, err)
		return o, made
	}
	said := func(id, title string, orders ...cloud.Order) {
		t.Helper()
		for _, o := range orders {
			if got, _, err := w.do(t.Context(), o); err != nil || got != id {
				t.Errorf("AC4: order %s is answered with %q %v, and not %s", o.ID, got, err, id)
			}
		}
		if it, err := w.item(id); err != nil || it.Title != title {
			t.Errorf("AC4: the ledger holds %+v %v, and not %q", it, err, title)
		}
	}
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	first, _ := keeps("run_first", cloud.ActChange, "sto_1", "of a script")
	second, _ := keeps("run_second", cloud.ActChange, "sto_1", "of another")
	must(t, w.KeepWords(t.Context(), "sto_1", w.worded("of a person"), ann))
	keeps("run_first", cloud.ActChange, "sto_1", "of a script")
	raised, id := keeps("run_new", cloud.ActNew, "", "new")
	revised, _ := keeps("run_change", cloud.ActChange, id, "new words")
	kept := map[string][]byte{}
	for _, of := range []string{id, "sto_1"} {
		data, err := os.ReadFile(w.keptFile(of))
		must(t, err)
		kept[of] = data
	}
	must(t, w.carryOutKept())
	head, err := w.store.last()
	must(t, err)
	for of, data := range kept {
		write(t, w.keptFile(of), string(data))
	}
	said("sto_1", "of a person", first, second)
	said(id, "new words", raised, revised)
	if now, err := w.store.last(); err != nil || now != head {
		t.Errorf("AC4: when all of it came again the ledger went from %d to %d: %v", head, now, err)
	}

	late, _ := keeps("run_late", cloud.ActChange, "sto_1", "too late")
	must(t, w.KeepWords(t.Context(), "sto_1", w.worded("too late as well"), ann))
	must(t, w.Book.Reword("sto_1", engine.Created{Title: "later", Repository: "child"}, ann))
	for range 2 {
		_, _, err := w.do(t.Context(), late)
		holds(t, err, "sto_1 was changed since this was asked")
	}
	said("sto_1", "later")
}

func TestAnOldOutageKeepsNothingWaitingWhenServeDoesNotRun(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		a, _ := s.pair()
		a.cut.Store(true)
		gone := time.Now().Add(-time.Hour)
		must(t, a.setJoined(func(j *joined) *joined {
			j.Away = gone
			j.Hosts = []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}}
			return j
		}))
		var away Away
		if err := a.MayChange(t.Context(), "story revise"); !errors.As(err, &away) || !away.Since.Equal(gone) {
			t.Errorf("AC4: with the server away the story is not kept: %v", err)
		}
		a.cut.Store(false)
		err := a.MayChange(t.Context(), "story revise")
		if holds(t, err, "no machine is prime now"); errors.As(err, &away) {
			t.Errorf("AC4: the server answers, and the story is kept: %v", err)
		}
	})
}
