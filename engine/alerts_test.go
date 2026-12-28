package engine

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var (
	monitor = Actor{Name: "monitor", Kind: ledger.KindPerson}
	sensor  = Actor{Name: "sensor", Kind: ledger.KindPerson}
)

func (w *world) alerts(id string, a Alert, by Actor) {
	w.t.Helper()
	if !a.Resolved && !a.Question {
		a.Count = 1
	}
	w.must(w.book.Alert(id, a, by))
}

func (w *world) subjectOfTheLast() string {
	w.t.Helper()
	return w.store.events[len(w.store.events)-1].Subject
}

func TestARepeatedAlertCountsInItsOpenRequestAndStartsANewOneAfterItClosed(t *testing.T) {
	t.Parallel()
	set := smallFlow(t, "one", answered)
	set.Requests = &Requests{Workflow: "small"}
	w := newWorld(t, set)
	raises := func(fresh, want string, a Alert, by Actor) {
		t.Helper()
		w.alerts(fresh, a, by)
		if got := w.subjectOfTheLast(); got != want {
			t.Errorf("the alert %+v of %s is in %s, and not in %s", a, by.Name, got, want)
		}
	}
	disk := Alert{Title: "The disk is full", Text: "95 %", Mark: "disk", Link: "https://watch.example/1"}
	raises("sto_1", "sto_1", disk, monitor)
	raises("sto_2", "sto_2", disk, sensor)
	raises("sto_3", "sto_3", Alert{Title: "No mark", Text: "a"}, monitor)
	raises("sto_4", "sto_4", Alert{Title: "No mark", Text: "a"}, monitor)
	raises("sto_5", "sto_5", Alert{Title: "Too much", Text: "a", Notice: true}, monitor)
	w.pass(time.Hour)
	fuller := Alert{Title: "The disk is fuller", Text: "99 %", Mark: "disk", Link: "https://watch.example/2"}
	raises("sto_6", "sto_1", fuller, monitor)
	it := w.item("sto_1")
	if it.Workflow != "small" || it.Title != disk.Title || it.Text != disk.Text || it.Origin != (Origin{Source: "monitor", Link: disk.Link}) {
		t.Errorf("the request is %+v", it)
	}
	if a := it.Alerts; a.Count != 2 || a.Title != disk.Title || !a.At.Equal(w.now().Add(-time.Hour)) || a.Last != (Words{fuller.Title, fuller.Text, fuller.Link, w.now()}) {
		t.Errorf("the request holds the alerts %+v", *a)
	}
	if n := w.item("sto_2").Alerts.Count; n != 1 {
		t.Errorf("the request of another service counts %d alerts", n)
	}
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	raises("sto_7", "sto_7", disk, monitor)
	if a := w.item("sto_7").Alerts; a.Earlier != "sto_1" || a.Count != 1 || w.item("sto_1").Alerts.Count != 2 {
		t.Errorf("after the first request closed the new one holds %+v", *a)
	}
	raises("sto_8", "sto_7", disk, monitor)
}

func TestAResolvedAlertIsNotedAndNeitherClosesNorReopens(t *testing.T) {
	t.Parallel()
	set := smallFlow(t, "one", "message = \"again\"\n"+answered)
	set.Requests = &Requests{Workflow: "small"}
	w := newWorld(t, set)
	over := Alert{Title: "The disk is fine", Text: "20 %", Mark: "disk", Resolved: true}
	w.refused(w.book.Alert("", over, monitor), "no request has this mark")
	w.alerts("sto_1", Alert{Title: "The disk is full", Text: "95 %", Mark: "disk"}, monitor)
	w.refused(w.book.Alert("", over, sensor), "no request has this mark")
	noted := func(step string, ended bool) {
		t.Helper()
		w.pass(time.Minute)
		w.alerts("", over, monitor)
		it := w.item("sto_1")
		if it.Step != step || it.Ended != ended || w.subjectOfTheLast() != "sto_1" {
			t.Errorf("after the note the request is at %s, and ended is %v", it.Step, it.Ended)
		}
		if a := it.Alerts; !a.Resolved.Equal(w.now()) || a.Resolving.Title != over.Title || a.Count != 1 {
			t.Errorf("the request holds %+v", *a)
		}
	}
	noted("first", false)
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	noted("done", true)
}

func (w *world) restored() *Book {
	w.t.Helper()
	k, err := w.book.Keep()
	w.must(err)
	s := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
	s.puts(k)
	b, err := Restore(w.store, s, "host", w.now)
	w.must(err)
	return b
}

func TestAQuestionIsAskedOnceAndStaysApartFromTheAlertsWithItsMark(t *testing.T) {
	t.Parallel()
	set := smallFlow(t, "one", answered)
	set.Requests = &Requests{Workflow: "small"}
	w := newWorld(t, set)
	asks := Alert{Title: "Which lamp?", Text: "The one in the hall?", Mark: "disk", Question: true}
	full := Alert{Title: "The disk is full", Text: "95 %", Mark: "disk"}
	over := Alert{Title: "The disk is fine", Text: "20 %", Mark: "disk", Resolved: true}
	w.alerts("sto_1", asks, monitor)
	w.refused(w.book.Alert("", over, monitor), "no request has this mark")
	w.alerts("sto_2", full, monitor)
	w.alerts("sto_3", asks, sensor)
	again := func(when string) {
		t.Helper()
		before := len(w.store.events)
		w.refused(w.book.Alert("sto_9", asks, monitor), "monitor asked this question before, in sto_1")
		w.refused(w.book.Alert("sto_9", asks, sensor), "sensor asked this question before, in sto_3")
		if len(w.store.events) != before {
			t.Errorf("%s the question that came again added %d events", when, len(w.store.events)-before)
		}
	}
	again("while its request is open")
	w.alerts("", full, monitor)
	w.alerts("", over, monitor)
	if a := w.item("sto_2").Alerts; a.Question || a.Count != 2 || a.Resolved.IsZero() {
		t.Errorf("the alert with the mark of a question holds %+v", *a)
	}
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	again("after its end")
	w.book = w.restored()
	again("from a kept state")
	if a := w.item("sto_1").Alerts; !a.Question || a.Count != 0 || a.Earlier != "" || !a.Resolved.IsZero() {
		t.Errorf("the question holds %+v", *a)
	}
}
