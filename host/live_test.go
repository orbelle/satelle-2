package host

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const gatedFlow = `name = "gated"
start = "first"
[steps.first]
gates = [["left", "right"]]
pass = "last"
[steps.last]
end = true
[gates.left]
command = "small"
[gates.right]
command = "small"
[workflows]
default = "gated"
`

func newGated(t *testing.T) *trial {
	t.Helper()
	w := newTrial(t)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	write(t, filepath.Join(flows, "gated.toml"), gatedFlow)
	write(t, filepath.Join(w.Root, folder, "scripts", "small"), "#!/bin/sh\n")
	must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", "small"), 0o755))
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Gates")
	w.apply()
	return w
}

func (w *trial) gated(id, by string, most int) {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	must(w.t, w.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	due, err := w.Book.Due()
	must(w.t, err)
	gates := slices.DeleteFunc(due, func(a engine.Action) bool { return a.Item != id })
	if len(gates) < most {
		w.t.Fatalf("%d gates of %s are due: %+v", len(gates), id, due)
	}
	for _, a := range gates[:most] {
		must(w.t, w.Book.Do(a, satelle, by))
	}
}

func (w *trial) lives(v *LiveView) Live {
	w.t.Helper()
	l, err := v.Read(w.t.Context(), 5)
	must(w.t, err)
	return l
}

func (w *trial) liveView() *LiveView {
	w.t.Helper()
	v := OpenLive(w.Root, w.t.TempDir())
	w.t.Cleanup(func() { v.Close() })
	return v
}

func TestTheLiveViewCountsThePlacesTakenOnEachMachine(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	w.put(map[string]string{"workflows/small.toml": noPlace})
	name, err := os.Hostname()
	must(t, err)
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
			{ID: 1, Machine: name, This: true, Offer: offertest.Of(`{"short":"desk"}`)},
			{ID: 2, Machine: "elsewhere", Principal: "ann", Does: "lead", Manages: true, Serves: true, Prime: true, Version: "2.9.1", Offer: offertest.Of(`{"short":"nut","items":3}`)},
			{ID: 3, Machine: "attic", Principal: "bo", Does: "own", Gone: true},
			{ID: 4, Machine: "pad", Principal: "bo", Does: "watch", Serves: true, Offer: offertest.Of(`{"items":2}`)},
		}}
	}))
	w.gated("sto_two", worker, 2)
	w.gated("sto_far", "host 2", 1)
	must(t, w.Book.Create("sto_quick", engine.Created{Title: "quick", Repository: "child", Workflow: "small"}, ann))
	w.begin("sto_quick", worker)
	l := w.lives(w.liveView())
	if want := []Taken{{"desk", 1, 2, "", "lead"}, {"nut", 1, 3, "ann", "lead"}, {"m3", 0, 0, "bo", "own"}, {"m4", 0, 0, "bo", "watch"}}; !slices.Equal(l.Machines, want) {
		t.Errorf("the places are %+v, and not %+v", l.Machines, want)
	}
	if !l.Serving || l.Serves != "satelle 2.9.1" {
		t.Errorf("another machine serves with 2.9.1, and the view says %v %q", l.Serving, l.Serves)
	}
	runs := map[string][]string{}
	for _, v := range l.Views {
		for _, e := range v.Entries {
			for _, r := range e.Runs {
				runs[e.ID] = append(runs[e.ID], r.Who)
			}
		}
	}
	if !slices.Equal(runs["sto_two"], []string{"left@desk", "right@desk"}) || len(runs["sto_far"]) != 1 || runs["sto_far"][0] != "left@nut" || !slices.Equal(runs["sto_quick"], []string{"small@desk"}) {
		t.Errorf("who runs is %v", runs)
	}
}

func TestTheLiveViewSaysWhenEventsWaitLongerThanAMinute(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	v := w.liveView()
	sent := func() {
		t.Helper()
		last, err := w.store.last()
		must(t, err)
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Sent: last} }))
	}
	sent()
	must(t, w.Book.Create("sto_now", engine.Created{Repository: "child"}, ann))
	if l := w.lives(v); l.Unsent != 0 {
		t.Errorf("an event of this moment waits, and the view says %d since %s", l.Unsent, l.Waits)
	}
	sent()
	w.events(3)
	if l := w.lives(v); l.Unsent != 3 || l.Waits.Format("2006-01-02") != "2026-12-22" {
		t.Errorf("three old events wait, and the view says %d since %s", l.Unsent, l.Waits)
	}
}

func TestTheLiveViewFollowsALedgerThatWasTakenOver(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	must(t, w.Book.Create("sto_mine", engine.Created{Repository: "child"}, ann))
	v := w.liveView()
	shows := func(when, want string) {
		t.Helper()
		l := w.lives(v)
		var ids []string
		for _, view := range l.Views {
			for _, e := range view.Entries {
				ids = append(ids, e.ID)
			}
		}
		if !slices.Equal(ids, []string{want}) || l.Latest[0].Subject != want || !l.Latest[0].Item {
			t.Errorf("%s the view holds %v and says last %+v, and not %s", when, ids, l.Latest[0], want)
		}
	}
	shows("before", "sto_mine")
	mine, err := w.store.Read(0)
	must(t, err)
	last := len(mine) - 1
	other := mine[last]
	other.Subject = "sto_theirs"
	theirs := ledger.Append(slices.Clone(mine[:last]), other)[last:]
	must(t, w.store.TakeOver(uint64(len(mine)), uint64(last), theirs))
	shows("after", "sto_theirs")
}

func TestTheLiveViewSaysWhichCommitIsInForceWithoutAskingTheServer(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer server.Close()
	must(t, w.setJoined(func(*joined) *joined { return &joined{Server: server.URL, Name: "trial"} }))
	git(t, w.Root, "remote", "add", "origin", "git@git.example.com:team/trial.git")
	v := w.liveView()
	head := func() string { return git(t, w.Root, "rev-parse", "HEAD") }
	is := func(when, commit, newer string) {
		t.Helper()
		l := w.lives(v)
		p := l.Process
		if p.Commit != commit || p.Newer != newer || p.Applies != "" || p.Link != "https://git.example.com/team/trial/commit/"+commit || l.Server != server.URL {
			t.Errorf("%s the view says %+v at %s, and not commit %s with %q waiting", when, p, l.Server, commit, newer)
		}
		if want := git(t, w.Root, "show", "--no-patch", "--format=%ct", commit); fmt.Sprint(p.Date.Unix()) != want {
			t.Errorf("%s the commit is of %s, and not of %s", when, p.Date, want)
		}
	}
	first := head()
	is("at first", first, "")
	w.edit(machinesFile, "max_stories = 2", "max_stories = 3")
	git(t, w.Root, "commit", "--quiet", "-am", "More items")
	second := head()
	is("after a commit", first, second)
	is("a second later", first, second)
	w.apply()
	is("once it is applied", second, "")
	if n := asked.Load(); n != 0 {
		t.Errorf("the server was asked %d times", n)
	}
}

func TestTheLiveViewNamesWhoDidEachEvent(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	name, err := os.Hostname()
	must(t, err)
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
			{ID: 1, Machine: name, This: true, Offer: offertest.Of(`{"short":"desk"}`)},
			{ID: 2, Machine: "elsewhere", Offer: offertest.Of(`{"short":"nut"}`)},
		}}
	}))
	v := w.liveView()
	did := func(most int) (all []string) {
		t.Helper()
		l, err := v.Read(t.Context(), most)
		must(t, err)
		for _, e := range l.Latest {
			all = append(all, e.Subject+" "+e.Operation+" "+e.Who)
		}
		return all
	}
	w.gated("sto_far", "host 2", 1)
	w.gated("sto_near", worker, 1)
	want := []string{"sto_near engine.started left@desk", "sto_near engine.revised ", "sto_near engine.created ann", "sto_far engine.started left@nut", "sto_far engine.revised ", "sto_far engine.created ann"}
	if got := did(6); !slices.Equal(got, want) {
		t.Errorf("who did it is %q, and not %q", got, want)
	}
	far := w.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_far" })
	if len(far) != 1 {
		t.Fatalf("under way for sto_far is %+v", far)
	}
	must(t, w.Book.Finish(far[0].Answer(engine.Passed, ""), satelle))
	must(t, w.Book.Pause("sto_near", "", time.Time{}, "later", engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	want = []string{"sto_near engine.paused conductor", "sto_far engine.finished left@nut"}
	if got := did(2); !slices.Equal(got, want) {
		t.Errorf("who did it is %q, and not %q", got, want)
	}
}

func TestTheLiveViewHoldsTheUnansweredMessages(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	v := w.liveView()
	for _, id := range []string{"sto_1", "sto_2"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	if l := w.lives(v); l.Wishes != nil {
		t.Errorf("without a message the view holds %+v", l.Wishes)
	}
	tells := func(id, text string) uint64 {
		t.Helper()
		n, err := w.Tell(id, text, writer)
		must(t, err)
		return n
	}
	first, second, third := tells("sto_2", "Hold it"), tells("sto_1", "Cancel it"), tells("sto_2", "Soon")
	must(t, w.AnswerWish(second, "It is cancelled", writer))
	l := w.lives(v)
	if l.Wishes == nil || len(l.Wishes.Entries) != 2 {
		t.Fatalf("the view holds %+v", l.Wishes)
	}
	for i, want := range []string{fmt.Sprintf("%d: Hold it", first), fmt.Sprintf("%d: Soon", third)} {
		if e := l.Wishes.Entries[i]; e.ID != "sto_2" || e.Title != want || e.Step != "first" || e.Asks != "ann" || e.Since.IsZero() {
			t.Errorf("entry %d is %+v, and not %q", i, e, want)
		}
	}
}

const nextFlow = `name = "line"
start = "yard"
[steps.yard]
gates = ["left"]
[steps.work]
command = "small"
gates = ["right"]
pass = "shelf"
[steps.shelf]
queue = "train"
pass = "last"
[steps.margin]
gates = ["ruler"]
pass = "last"
[steps.table]
gates = ["patron"]
pass = "last"
[steps.cellar]
park = true
for = "hold"
[steps.attic]
park = true
for = "orchestrator"
[steps.last]
end = true
[[route]]
from = ["*"]
to = "work"
[[route]]
from = ["*"]
to = "shelf"
[[route]]
from = ["*"]
to = "margin"
[[route]]
from = ["*"]
to = "table"
[[route]]
from = ["*"]
to = "cellar"
[[route]]
from = ["*"]
to = "attic"
[gates.left]
command = "small"
[gates.right]
command = "small"
[gates.ruler]
ask = "small"
answer = "small"
[gates.patron]
person = "owner"
[queues.train]
workflow = "ride"
start = "person"
min = 1
max = 1
[workflows]
default = "line"
`

const rideFlow = `name = "ride"
start = "roll"
[steps.roll]
command = "small"
pass = "over"
[steps.over]
end = true
carried = "pass"
`

func newLined(t *testing.T) *trial {
	t.Helper()
	w := newTrial(t)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	write(t, filepath.Join(flows, "line.toml"), nextFlow)
	write(t, filepath.Join(flows, "ride.toml"), rideFlow)
	write(t, filepath.Join(w.Root, folder, "scripts", "small"), "#!/bin/sh\n")
	must(t, os.Chmod(filepath.Join(w.Root, folder, "scripts", "small"), 0o755))
	w.edit(configFile, "[machine]", "[trial]\nends = [\"shelf\", \"margin\", \"table\"]\n[machine]")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "A line")
	w.apply()
	return w
}

func (w *trial) brings(id string, steps ...string) {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: "Title of " + id, Repository: "child"}, ann))
	must(w.t, w.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	for _, step := range steps {
		must(w.t, w.Book.Move(id, step, "", "it is so", ann))
	}
}

func (w *trial) dueOf(fits func(a engine.Action) bool) engine.Action {
	w.t.Helper()
	due, err := w.Book.Due()
	must(w.t, err)
	i := slices.IndexFunc(due, fits)
	if i < 0 {
		w.t.Fatalf("what is looked for is not due: %+v", due)
	}
	return due[i]
}

func (w *trial) begins(id string) {
	w.t.Helper()
	a := w.dueOf(func(a engine.Action) bool { return a.Item == id && a.Kind != engine.KindWait })
	must(w.t, w.Book.Do(a, satelle, worker))
}

func (w *trial) passes(id string) {
	w.t.Helper()
	w.begins(id)
	under := w.Book.Begun(func(a engine.Action) bool { return a.Item == id })
	must(w.t, w.Book.Finish(under[0].Answer(engine.Passed, ""), satelle))
}

func entriesOf(l Live, kind string) (ids []string) {
	for _, v := range l.Views {
		if v.Kind == kind {
			for _, e := range v.Entries {
				ids = append(ids, e.ID)
			}
		}
	}
	return ids
}

func TestTheLiveViewListsWhatComesNextWithWhatItWaitsForAndSinceWhen(t *testing.T) {
	t.Parallel()
	w := newLined(t)
	type span struct{ from, to time.Time }
	since := map[string]span{}
	later := func(id string, do func()) {
		t.Helper()
		from := time.Now()
		do()
		since[id] = span{from, time.Now()}
	}
	w.brings("sto_yard")
	w.brings("sto_paused", "work")
	must(t, w.Book.Pause("sto_paused", "", time.Time{}, "later", engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	w.brings("sto_runs", "work")
	w.begins("sto_runs")
	w.brings("sto_person", "table")
	w.begins("sto_person")
	later("sto_carried", func() { w.brings("sto_carried", "shelf") })
	const task = "tsk_1"
	later(task, func() {
		offer := w.dueOf(func(a engine.Action) bool { return a.Kind == engine.KindOffer })
		offer.Item = task
		must(t, w.Book.Do(offer, ann, ""))
	})
	later("sto_queue", func() { w.brings("sto_queue", "shelf") })
	later("sto_outside", func() { w.brings("sto_outside", "margin"); w.passes("sto_outside") })
	later("sto_cellar", func() { w.brings("sto_cellar", "work", "cellar") })
	later("sto_told", func() { w.brings("sto_told", "work") })
	w.brings("sto_gate", "work")
	later("sto_gate", func() { w.passes("sto_gate") })
	later("sto_step", func() { w.brings("sto_step", "work") })

	v := w.liveView()
	hosts := func(all ...cloud.Host) {
		t.Helper()
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: all} }))
	}
	says := func(when string, changes map[string]string) {
		t.Helper()
		want := map[string]string{
			"sto_step": "waits for a machine: step work", "sto_gate": "waits for a machine: gate right", "sto_told": "waits for a machine: step work",
			task: "waits for a machine: step roll", "sto_carried": "waits for " + task + ", which carries it", "sto_queue": "waits in queue train",
			"sto_outside": "gate ruler waits for an answer from outside", "sto_cellar": "set aside from work: it is so",
		}
		maps.Copy(want, changes)
		l := w.lives(v)
		var ids []string
		now := map[string]engine.Item{}
		for _, it := range w.Items() {
			now[it.ID] = it
		}
		for _, e := range l.Next.Entries {
			ids = append(ids, e.ID)
			if e.What != want[e.ID] {
				t.Errorf("%s %s says %q, and not %q", when, e.ID, e.What, want[e.ID])
			}
			if at := since[e.ID]; e.Since.Before(at.from) || e.Since.After(at.to) {
				t.Errorf("%s %s waits since %s, and not since %s", when, e.ID, e.Since, at.from)
			}
			if it := now[e.ID]; e.Title != it.Title || e.Step != it.Step {
				t.Errorf("%s %s has title %q and step %q", when, e.ID, e.Title, e.Step)
			}
		}
		if order := []string{task, "sto_told", "sto_gate", "sto_step", "sto_carried", "sto_queue", "sto_outside", "sto_cellar"}; !slices.Equal(ids, order) {
			t.Errorf("%s next are %q, and not %q", when, ids, order)
		}
	}
	says("without a server", nil)
	nut := cloud.Host{ID: 4, Machine: "nut", Prime: true, Offer: offertest.Of(`{"items":2,"waits":{"sto_told":"no machine has a quill","sto_outside":"no machine has a ruler"}}`)}
	hosts(nut)
	says("with a prime", map[string]string{"sto_told": "no machine has a quill", "sto_outside": "gate ruler waits for an answer from outside, and nobody looks for it: no machine has a ruler"})
	nut.Prime = false
	hosts(nut)
	const nobody = "is due, and no machine is prime now"
	says("without a prime", map[string]string{"sto_told": nobody, "sto_gate": nobody, "sto_step": nobody, task: nobody})
}

func TestTheLiveViewHasAStoryWithAnUnansweredMessageUnderMessagesAndNotUnderNext(t *testing.T) {
	t.Parallel()
	w := newLined(t)
	w.brings("sto_told", "work")
	w.brings("sto_other", "work")
	v := w.liveView()
	next := func(when string, want ...string) Live {
		t.Helper()
		l := w.lives(v)
		var ids []string
		for _, e := range l.Next.Entries {
			ids = append(ids, e.ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s next are %q, and not %q", when, ids, want)
		}
		return l
	}
	next("before the message", "sto_told", "sto_other")
	n, err := w.Tell("sto_told", "Hold it", writer)
	must(t, err)
	if l := next("while it waits", "sto_other"); l.Wishes == nil || len(l.Wishes.Entries) != 1 || l.Wishes.Entries[0].ID != "sto_told" {
		t.Errorf("while it waits the messages are %+v", l.Wishes)
	}
	must(t, w.AnswerWish(n, "Go on", writer))
	next("after the answer", "sto_told", "sto_other")
}

func TestTheLiveViewPutsWhatIsStoppedUnderActionsAndATrialUnderWaiting(t *testing.T) {
	t.Parallel()
	w := newLined(t)
	w.brings("sto_person", "table")
	w.begins("sto_person")
	w.brings("sto_stops", "work", "attic")
	tried := w.tried(w.beside(func() { w.edit("workflows/line.toml", "queue = \"train\"\n", "") }))
	must(t, w.Book.Move(tried, "attic", "", "no ink", ann))
	l := w.lives(w.liveView())
	if got, want := entriesOf(l, engine.InActions), []string{"sto_person", "sto_stops"}; !slices.Equal(got, want) {
		t.Errorf("under Actions are %q, and not %q", got, want)
	}
	if got := entriesOf(l, engine.InWaiting); !slices.Equal(got, []string{tried}) {
		t.Errorf("under Waiting are %q, and not the trial %s", got, tried)
	}
	for _, v := range l.Views {
		if v.Kind == engine.InStopped {
			t.Errorf("there is a view of what is stopped: %+v", v)
		}
		for _, e := range v.Entries {
			if e.ID == "sto_stops" && (e.Asks != engine.ForOrchestrator || e.Stands != engine.ForOrchestrator) {
				t.Errorf("what is stopped waits for %q and stands with %q", e.Asks, e.Stands)
			}
		}
	}
	if len(l.Next.Entries) != 0 {
		t.Errorf("next are %+v", l.Next.Entries)
	}
}
