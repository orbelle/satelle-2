package host_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTheLiveViewCountsThePlacesTakenOnEachMachine(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	w.Put(map[string]string{"workflows/small.toml": hosttest.NoPlace})
	name, err := os.Hostname()
	hosttest.Must(t, err)
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
			{ID: 1, Machine: name, This: true, Offer: offertest.Of(`{"short":"desk"}`)},
			{ID: 2, Machine: "elsewhere", Principal: "ann", Does: "lead", Manages: true, Serves: true, Prime: true, Version: "2.9.1", Offer: offertest.Of(`{"short":"nut","items":3}`)},
			{ID: 3, Machine: "attic", Principal: "bo", Does: "own", Gone: true},
			{ID: 4, Machine: "pad", Principal: "bo", Does: "watch", Serves: true, Offer: offertest.Of(`{"items":2}`)},
		}}
	}))
	w.Gated("sto_two", factory.Worker, 2)
	w.Gated("sto_far", "host 2", 1)
	hosttest.Must(t, w.Book.Create("sto_quick", engine.Created{Title: "quick", Repository: "child", Workflow: "small"}, hosttest.Ann))
	w.Begin("sto_quick", factory.Worker)
	l := w.Lives(w.LiveView())
	if want := []work.Taken{{Machine: "desk", Items: 1, Places: 2, Of: "", Does: "lead"}, {Machine: "nut", Items: 1, Places: 3, Of: "ann", Does: "lead"}, {Machine: "m3", Items: 0, Places: 0, Of: "bo", Does: "own"}, {Machine: "m4", Items: 0, Places: 0, Of: "bo", Does: "watch"}}; !slices.Equal(l.Machines, want) {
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
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	v := w.LiveView()
	sent := func() {
		t.Helper()
		last, err := w.Store.Last()
		hosttest.Must(t, err)
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Sent: last}
		}))
	}
	sent()
	hosttest.Must(t, w.Book.Create("sto_now", engine.Created{Repository: "child"}, hosttest.Ann))
	if l := w.Lives(v); l.Unsent != 0 {
		t.Errorf("an event of this moment waits, and the view says %d since %s", l.Unsent, l.Waits)
	}
	sent()
	w.Events(3)
	if l := w.Lives(v); l.Unsent != 3 || l.Waits.Format("2006-01-02") != "2026-12-22" {
		t.Errorf("three old events wait, and the view says %d since %s", l.Unsent, l.Waits)
	}
}

func TestTheLiveViewFollowsALedgerThatWasTakenOver(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	hosttest.Must(t, w.Book.Create("sto_mine", engine.Created{Repository: "child"}, hosttest.Ann))
	v := w.LiveView()
	shows := func(when, want string) {
		t.Helper()
		l := w.Lives(v)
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
	mine, err := w.Store.Read(0)
	hosttest.Must(t, err)
	last := len(mine) - 1
	other := mine[last]
	other.Subject = "sto_theirs"
	theirs := ledger.Append(slices.Clone(mine[:last]), other)[last:]
	hosttest.Must(t, w.Store.TakeOver(uint64(len(mine)), uint64(last), theirs))
	shows("after", "sto_theirs")
}

func TestTheLiveViewSaysWhichCommitIsInForceWithoutAskingTheServer(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer server.Close()
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: server.URL, Name: "trial"}
	}))
	hosttest.Git(t, w.Root, "remote", "add", "origin", "git@git.example.com:team/trial.git")
	v := w.LiveView()
	head := func() string { return hosttest.Git(t, w.Root, "rev-parse", "HEAD") }
	is := func(when, commit, newer string) {
		t.Helper()
		l := w.Lives(v)
		p := l.Process
		if p.Commit != commit || p.Newer != newer || p.Applies != "" || p.Link != "https://git.example.com/team/trial/commit/"+commit || l.Server != server.URL {
			t.Errorf("%s the view says %+v at %s, and not commit %s with %q waiting", when, p, l.Server, commit, newer)
		}
		if want := hosttest.Git(t, w.Root, "show", "--no-patch", "--format=%ct", commit); fmt.Sprint(p.Date.Unix()) != want {
			t.Errorf("%s the commit is of %s, and not of %s", when, p.Date, want)
		}
	}
	first := head()
	is("at first", first, "")
	w.Edit(factory.MachinesFile, "max_stories = 2", "max_stories = 3")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "More items")
	second := head()
	is("after a commit", first, second)
	is("a second later", first, second)
	w.ApplyNow()
	is("once it is applied", second, "")
	if n := asked.Load(); n != 0 {
		t.Errorf("the server was asked %d times", n)
	}
}

func TestTheLiveViewNamesWhoDidEachEvent(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	name, err := os.Hostname()
	hosttest.Must(t, err)
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
			{ID: 1, Machine: name, This: true, Offer: offertest.Of(`{"short":"desk"}`)},
			{ID: 2, Machine: "elsewhere", Offer: offertest.Of(`{"short":"nut"}`)},
		}}
	}))
	v := w.LiveView()
	did := func(most int) (all []string) {
		t.Helper()
		l, err := v.Read(t.Context(), most)
		hosttest.Must(t, err)
		for _, e := range l.Latest {
			all = append(all, e.Subject+" "+e.Operation+" "+e.Who)
		}
		return all
	}
	w.Gated("sto_far", "host 2", 1)
	w.Gated("sto_near", factory.Worker, 1)
	want := []string{"sto_near engine.started left@desk", "sto_near engine.revised ", "sto_near engine.created ann", "sto_far engine.started left@nut", "sto_far engine.revised ", "sto_far engine.created ann"}
	if got := did(6); !slices.Equal(got, want) {
		t.Errorf("who did it is %q, and not %q", got, want)
	}
	far := w.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_far" })
	if len(far) != 1 {
		t.Fatalf("under way for sto_far is %+v", far)
	}
	hosttest.Must(t, w.Book.Finish(far[0].Answer(engine.Passed, ""), factory.Satelle))
	hosttest.Must(t, w.Book.Pause("sto_near", "", time.Time{}, "later", engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	want = []string{"sto_near engine.paused conductor", "sto_far engine.finished left@nut"}
	if got := did(2); !slices.Equal(got, want) {
		t.Errorf("who did it is %q, and not %q", got, want)
	}
}

func TestTheLiveViewHoldsTheUnansweredMessages(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	v := w.LiveView()
	for _, id := range []string{"sto_1", "sto_2"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
	}
	if l := w.Lives(v); l.Wishes != nil {
		t.Errorf("without a message the view holds %+v", l.Wishes)
	}
	tells := func(id, text string) uint64 {
		t.Helper()
		n, err := w.Tell(id, text, hosttest.Writer)
		hosttest.Must(t, err)
		return n
	}
	first, second, third := tells("sto_2", "Hold it"), tells("sto_1", "Cancel it"), tells("sto_2", "Soon")
	hosttest.Must(t, w.AnswerWish(second, "It is cancelled", hosttest.Writer))
	l := w.Lives(v)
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

func newLined(t *testing.T) *hosttest.Trial {
	t.Helper()
	w := hosttest.NewTrial(t)
	flows := filepath.Join(w.Root, factory.Folder, "workflows")
	hosttest.Must(t, os.RemoveAll(flows))
	hosttest.Write(t, filepath.Join(flows, "line.toml"), nextFlow)
	hosttest.Write(t, filepath.Join(flows, "ride.toml"), rideFlow)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\n")
	hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "small"), 0o755))
	w.Edit(factory.ConfigFile, "[machine]", "[trial]\nends = [\"shelf\", \"margin\", \"table\"]\n[machine]")
	hosttest.Git(t, w.Root, "add", "--all")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "A line")
	w.ApplyNow()
	return w
}

func entriesOf(l work.Live, kind string) (ids []string) {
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
	testutil.Beside(t)
	w := newLined(t)
	type span struct{ from, to time.Time }
	since := map[string]span{}
	later := func(id string, do func()) {
		t.Helper()
		from := time.Now()
		do()
		since[id] = span{from, time.Now()}
	}
	w.Brings("sto_yard")
	w.Brings("sto_paused", "work")
	hosttest.Must(t, w.Book.Pause("sto_paused", "", time.Time{}, "later", engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	w.Brings("sto_runs", "work")
	w.Begins("sto_runs")
	w.Brings("sto_person", "table")
	w.Begins("sto_person")
	later("sto_carried", func() { w.Brings("sto_carried", "shelf") })
	const task = "tsk_1"
	later(task, func() {
		offer := w.DueOf(func(a engine.Action) bool { return a.Kind == engine.KindOffer })
		offer.Item = task
		hosttest.Must(t, w.Book.Do(offer, hosttest.Ann, ""))
	})
	later("sto_queue", func() { w.Brings("sto_queue", "shelf") })
	later("sto_outside", func() { w.Brings("sto_outside", "margin"); w.Passes("sto_outside") })
	later("sto_cellar", func() { w.Brings("sto_cellar", "work", "cellar") })
	later("sto_told", func() { w.Brings("sto_told", "work") })
	w.Brings("sto_gate", "work")
	later("sto_gate", func() { w.Passes("sto_gate") })
	later("sto_step", func() { w.Brings("sto_step", "work") })

	v := w.LiveView()
	hosts := func(all ...cloud.Host) {
		t.Helper()
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: all}
		}))
	}
	says := func(when string, changes map[string]string) {
		t.Helper()
		want := map[string]string{
			"sto_step": "waits for a machine: step work", "sto_gate": "waits for a machine: gate right", "sto_told": "waits for a machine: step work",
			task: "waits for a machine: step roll", "sto_carried": "waits for " + task + ", which carries it", "sto_queue": "waits in queue train",
			"sto_outside": "gate ruler waits for an answer from outside", "sto_cellar": "set aside from work: it is so",
		}
		maps.Copy(want, changes)
		l := w.Lives(v)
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
	testutil.Beside(t)
	w := newLined(t)
	w.Brings("sto_told", "work")
	w.Brings("sto_other", "work")
	v := w.LiveView()
	next := func(when string, want ...string) work.Live {
		t.Helper()
		l := w.Lives(v)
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
	n, err := w.Tell("sto_told", "Hold it", hosttest.Writer)
	hosttest.Must(t, err)
	if l := next("while it waits", "sto_other"); l.Wishes == nil || len(l.Wishes.Entries) != 1 || l.Wishes.Entries[0].ID != "sto_told" {
		t.Errorf("while it waits the messages are %+v", l.Wishes)
	}
	hosttest.Must(t, w.AnswerWish(n, "Go on", hosttest.Writer))
	next("after the answer", "sto_told", "sto_other")
}

func TestTheLiveViewPutsWhatIsStoppedUnderActionsAndATrialUnderWaiting(t *testing.T) {
	testutil.Beside(t)
	w := newLined(t)
	w.Brings("sto_person", "table")
	w.Begins("sto_person")
	w.Brings("sto_stops", "work", "attic")
	tried := w.Tried(w.Beside(func() { w.Edit("workflows/line.toml", "queue = \"train\"\n", "") }))
	hosttest.Must(t, w.Book.Move(tried, "attic", "", "no ink", hosttest.Ann))
	l := w.Lives(w.LiveView())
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
