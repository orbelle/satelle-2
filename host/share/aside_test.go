package share_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAResultThatWasSetAsideIsTakenAndItsStepIsNotDoneAgain(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = hosttest.NoGrace
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	fl.Works(b, "sto_2")
	a.SentAll()
	s.CutsOffPrime(a)
	a.Opens("sto_1")
	s.EndsCutOff(a, "sto_1")
	s.NamesAnother(b)
	b.Until("the new prime has no place for it", func() bool {
		now, err := b.Status(t.Context())
		hosttest.Must(t, err)
		return slices.ContainsFunc(now.Places, func(l factory.Line) bool { return l.Item == "sto_1" })
	})
	a.Cut.Store(false)
	b.Until("its results are taken", func() bool { return b.Ended("sto_1") })
	if b.Runs("sto_2") == "" {
		t.Error("AC3: the new prime had a place in this test")
	}
	fl.Begins("sto_1", 1)
	taken := 0
	for _, step := range []string{"first", "second"} {
		for _, r := range b.Finished("sto_1", step) {
			if r.Verdict != engine.Passed || r.From == "" {
				t.Errorf("AC3: at %s it holds %+v", step, r)
			}
			taken++
		}
	}
	it, err := b.Item("sto_1")
	hosttest.Must(t, err)
	if got := hosttest.Git(t, b.Child, "show", it.Revision.ID+":made-sto_1"); taken != 3 || got != "sto_1" {
		t.Errorf("AC3: %d results were taken and not 3, and the commit holds %q", taken, got)
	}
	if list, err := b.Missed(); err != nil || len(list) != 0 {
		t.Errorf("AC3: what was taken is named as not taken: %+v %v", list, err)
	}
	b.Opens("sto_2")
	b.Until("its own work ends", func() bool { return b.Ended("sto_2") })
}

func TestAFileIsNamedOnlyTogetherWithItsResults(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := hosttest.OutageOf(s, "")
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	a.SentAll()
	var mu sync.Mutex
	alone, named := 0, 0
	asked := func(r *http.Request) {
		if r.URL.Path != cloud.PrimePath {
			return
		}
		data, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		var said cloud.Beat
		json.Unmarshal(data, &said)
		mu.Lock()
		defer mu.Unlock()
		for _, file := range said.Aside {
			if named++; len(share.ResultsOf(cloud.Host{Offer: said.Offer}, file.File)) == 0 {
				alone++
			}
		}
	}
	a.Asked.Store(&asked)
	s.CutsOffPrime(a)
	hosttest.Git(t, a.Child, "remote", "set-url", "--push", "origin", fl.Bare+".gone")
	a.Opens("sto_1")
	s.EndsCutOff(a, "sto_1")
	s.NamesAnother(b)
	a.Cut.Store(false)
	a.Until("its events are set aside", func() bool { return a.AsideCount() == 1 && slices.Equal(a.Events0(), b.Events0()) })
	time.Sleep(2*factory.Again + factory.Every)
	mu.Lock()
	early := named
	mu.Unlock()
	if early != 0 || len(b.AsidesOf()) != 0 {
		t.Fatalf("AC3: a file is named %d times before its commit is at the git remote, and the ledger holds %+v", early, b.AsidesOf())
	}
	hosttest.Git(t, a.Child, "remote", "set-url", "--push", "origin", fl.Bare)
	b.Until("its results are taken", func() bool { return b.Ended("sto_1") })
	said := b.AsidesOf()
	mu.Lock()
	defer mu.Unlock()
	if len(said) != 1 || len(said[0].Results) != 3 || named == 0 || alone != 0 {
		t.Errorf("AC3: of %d beats that name the file %d have no result, and the ledger holds %+v", named, alone, said)
	}
	if got := b.Finished("sto_1", "first"); len(got) != 1 || got[0].From != said[0].Results[0].Event {
		t.Errorf("AC3: the result is recorded as %+v", got)
	}
}

func TestWhatCannotBeTakenIsInStatusUntilAPersonHasSeenIt(t *testing.T) {
	testutil.Beside(t)
	old := hosttest.NewSmall(t)
	hosttest.Write(t, old.Root+"/"+factory.Folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"asked\"\n[steps.asked]\ngates = [\"owner\"]\npass = \"last\"\n[steps.last]\nend = true\n")
	hosttest.Write(t, old.Root+"/"+factory.Folder+"/workflows/rules.toml", "[gates.owner]\nperson = \"owner\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	hosttest.Git(t, old.Root, "add", "--all")
	hosttest.Git(t, old.Root, "commit", "--quiet", "-m", "Asked")
	old.ApplyNow()
	next := old.Clone()
	at := func(id, revision string) {
		hosttest.Must(t, old.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, old.Book.Revise(id, engine.Revision{ID: revision}, factory.Satelle))
	}
	for _, id := range []string{"sto_other", "sto_same", "sto_answered", "sto_ended"} {
		at(id, "r1")
	}
	old.Finish("sto_answered", engine.KindCommand, "")
	for range 2 {
		due, err := old.Book.Due()
		hosttest.Must(t, err)
		for _, a := range due {
			if a.Item == "sto_answered" {
				hosttest.Must(t, old.Book.Do(a, factory.Satelle, factory.Worker))
			}
		}
	}
	common, err := old.Store.Read(0)
	hosttest.Must(t, err)
	hosttest.Must(t, next.Store.Append(common))
	hosttest.Must(t, next.Book.Follow())

	for _, id := range []string{"sto_other", "sto_same", "sto_ended"} {
		old.Finish(id, engine.KindCommand, "")
	}
	hosttest.Must(t, old.Answer("sto_answered", "owner", true, "it is good", hosttest.Ann))
	at("sto_new", "r1")
	all, err := old.Store.Read(uint64(len(common)))
	hosttest.Must(t, err)
	hosttest.Must(t, old.SetAside(all))
	files, err := old.AsideFiles()
	hosttest.Must(t, err)
	lost, err := old.ReadAside(files[0])
	hosttest.Must(t, err)
	hosttest.Must(t, next.Book.Revise("sto_other", engine.Revision{ID: "r2"}, factory.Satelle))
	next.Finish("sto_ended", engine.KindCommand, "")
	note := share.SetAside{Host: "nut (host 1)", File: files[0], Events: lost.Events, Results: lost.Results}
	hosttest.Must(t, next.Book.Note(factory.OpAside, "", note, factory.Satelle))
	hosttest.Must(t, next.SettleAsides())
	hosttest.Must(t, next.SettleAsides())

	hosttest.Write(t, next.Runtime("joined.json"), `{"Server":"http://127.0.0.1:1","Name":"trial","Sent":1}`)
	named := func(f *host.Factory) (found []factory.Line, waits []factory.Line) {
		t.Helper()
		s, err := f.Status(t.Context())
		hosttest.Must(t, err)
		return slices.DeleteFunc(s.Person, func(l factory.Line) bool { return !strings.HasPrefix(l.Do, "seen ") }),
			slices.DeleteFunc(s.Waits, func(l factory.Line) bool { return !strings.Contains(l.What, "was set aside") })
	}
	got, waits := named(next.Factory)
	want := map[string]string{"sto_other": "it is for revision r1, and sto_other is at r2", "sto_ended": "it was finished there before", "sto_new": "what ann did (created)", "sto_answered": "what ann did (finished)"}
	for _, l := range got {
		if why := want[l.Item]; why == "" || !strings.Contains(l.What, why) || !strings.Contains(l.What, "on nut") || strings.Contains(l.What, "host") || l.Step == "" {
			t.Errorf("AC3: status names %+v", l)
		}
	}
	if len(got) != 4 || len(waits) != 1 || waits[0].Item != "sto_same" || waits[0].Step != "first" {
		t.Fatalf("AC3: status names %+v, and %+v waits", got, waits)
	}
	hosttest.Must(t, next.Close())
	again, err := host.Open(next.Root)
	hosttest.Must(t, err)
	defer again.Close()
	if after, _ := named(again); !slices.Equal(after, got) {
		t.Fatalf("AC3: after a restart status names %+v", after)
	}
	for i, l := range got {
		list, err := again.Missed()
		hosttest.Must(t, err)
		if l.Do != "seen "+strconv.FormatUint(list[0].At, 10) {
			t.Errorf("AC3: it is seen by %q and not %d", l.Do, list[0].At)
		}
		hosttest.Holds(t, again.Saw(list[0].At, hosttest.Lead), "only a person says that they saw it")
		if left, _ := named(again); len(left) != len(got)-i {
			t.Errorf("after an agent was refused status names %+v", left)
		}
		hosttest.Must(t, again.Saw(list[0].At, hosttest.Ann))
		if left, _ := named(again); len(left) != len(got)-i-1 {
			t.Errorf("AC3: after it was seen status names %+v", left)
		}
		if err := again.Saw(list[0].At, hosttest.Ann); err == nil {
			t.Error("AC3: it is seen twice")
		}
	}
}

func TestAResultThatWasSetAsideSaysThatItsPlaceWentToAnotherFactory(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	next := w.Clone()
	for _, f := range []*hosttest.Trial{w, next} {
		f.ApplyNow()
		hosttest.Must(t, f.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Revision: engine.Revision{ID: "r1"}}, hosttest.Ann))
	}
	common, err := w.Store.Last()
	hosttest.Must(t, err)
	r := w.Begin("sto_1", factory.Worker).Answer(engine.Passed, "")
	r.After = &engine.Revision{ID: "r1"}
	hosttest.Must(t, w.Book.Finish(r, factory.Satelle))
	hosttest.Must(t, w.Book.Note(engine.OpLeft, "sto_1", engine.Action{Cause: engine.CauseTurn, Reason: "another has it"}, factory.Satelle))
	all, err := w.Store.Read(0)
	hosttest.Must(t, err)
	found, _, err := factory.Outcomes(all[:common], all[common:], "host 1")
	hosttest.Must(t, err)
	if len(found) != 1 || found[0].Result == nil {
		t.Fatalf("the results are offered as %+v", found)
	}
	hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "host 1", File: "aside", Results: found}, factory.Satelle))
	due, err := next.Book.Due()
	hosttest.Must(t, err)
	if got, _, _ := next.Had(t.Context(), due[0]); got == nil || !got.Left {
		t.Errorf("the next prime takes %+v", got)
	}
}

func TestAResultThatIsNamedTogetherWithThePrimeIsTakenBeforeAPlaceIsGiven(t *testing.T) {
	testutil.Beside(t)
	for name, keeps := range map[string]bool{"it is offered already": false, "its commit is still on its way": true} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			s := hosttest.NewSite(t, cloudtest.Migrated(t))
			fl := hosttest.OutageOf(s, "")
			fl.Ready()
			fl.Hosts[0].Sets(fl.Hosts[0].FullName(), "machine_tags=machine:container")
			a, _ := fl.EndsAside(keeps)
			cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
			a.Until("it is prime again", func() bool { _, may := a.Role.May(); return may })
			if keeps {
				time.Sleep(factory.Again + 4*factory.Every)
				fl.Begins("sto_1", 1)
				hosttest.Git(t, a.Child, "remote", "set-url", "--push", "origin", fl.Bare)
			}
			a.Until("the result is taken", func() bool { return a.Ended("sto_1") })
			fl.Begins("sto_1", 1)
			if got := a.Finished("sto_1", "first"); len(got) != 1 || got[0].From == "" {
				t.Errorf("AC3: the result is recorded as %+v", got)
			}
			for _, e := range a.Events0() {
				if e.Subject == "sto_1" && e.Station == "first" && (e.Operation == engine.OpStarted || e.Operation == engine.OpFinished) && !strings.Contains(e.Evidence, `"MachineTags":["machine:container"]`) {
					t.Errorf("%s is recorded without the tags of the machine that did the work: %s", e.Operation, e.Evidence)
				}
			}
		})
	}
}

func TestAResultIsFoundInTheLedgerAsSoonAsItIsRecorded(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "sto_1", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r1"}, factory.Satelle))
	next := w.Clone()
	common, err := w.Store.Read(0)
	hosttest.Must(t, err)
	hosttest.Must(t, next.Store.Append(common))
	hosttest.Must(t, next.Book.Follow())
	due, err := next.Book.Due()
	hosttest.Must(t, err)
	if r, _, waits := next.Had(t.Context(), due[0]); r != nil || waits {
		t.Fatalf("AC3: a result is there before one was recorded: %+v", r)
	}
	w.Finish("sto_1", engine.KindCommand, "")
	hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "nut", File: "one", Events: 2, Results: w.LostAfter(len(common))}, factory.Satelle))
	if r, _, _ := next.Had(t.Context(), due[0]); r == nil || r.From == "" {
		t.Errorf("AC3: the ledger holds the result and it is not taken: %+v", r)
	}
}

func TestAResultForAMoveThatIsNotAskedAnyMoreIsNamed(t *testing.T) {
	testutil.Beside(t)
	for name, asked := range map[string]bool{"declined": false, "asked again": true} {
		w := hosttest.NewRouted(t)
		w.RequestAction()
		common, err := w.Store.Read(0)
		hosttest.Must(t, err)
		next := w.Clone()
		hosttest.Must(t, next.Store.Append(common))
		hosttest.Must(t, next.Book.Follow())
		w.Finish("sto_1", engine.KindCommand, "")
		hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "nut", File: "one", Events: 2, Results: w.LostAfter(len(common))}, factory.Satelle))
		hosttest.Must(t, next.SettleAsides())
		if list, err := next.Missed(); err != nil || len(list) != 0 {
			t.Fatalf("AC3: %s: while the move is asked it is not taken: %+v %v", name, list, err)
		}
		hosttest.Must(t, next.Book.Note(engine.OpDeclined, "sto_1", engine.Action{}, factory.Satelle))
		if asked {
			next.RequestAction()
		}
		hosttest.Must(t, next.SettleAsides())
		list, err := next.Missed()
		hosttest.Must(t, err)
		if len(list) != 1 || !strings.Contains(list[0].Reason, "is not asked any more") {
			t.Errorf("AC3: %s: it is named as %+v", name, list)
		}
	}
}

func TestAReviewThatWasSetAsideCountsOnlyForItsOwnAction(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewRouted(t)
	w.Put(map[string]string{factory.AgentsFile: hosttest.Reader, "skills/do.md": "Is it for a person?\n",
		factory.ConfigFile: strings.Replace(hosttest.Read(t, w.Root, factory.Folder+"/"+factory.ConfigFile), "[machine]\n", "[machine]\n[people]\nann = []\n[actions.do]\nagent = \"reader\"\nskill = \"do\"\nrefusals = 1\n", 1)})
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "sto_2", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Revise("sto_2", engine.Revision{ID: "r1"}, factory.Satelle))
	call := engine.Call{Kind: "do", Title: "Approve it", Reason: "only a person may", Steps: []string{"Open the link"}}
	asks := func(w *hosttest.Trial) {
		t.Helper()
		_, err := w.Book.Ask("sto_2", call, hosttest.Conductor)
		hosttest.Must(t, err)
	}
	before := w.Newest()
	asks(w)
	common, err := w.Store.Read(0)
	hosttest.Must(t, err)
	w.Reported("sto_2", engine.Report{Verdict: engine.Passed, Reason: "only a person can"})
	if found := w.LostAfter(before); len(found) != 2 || found[1].Result != nil || !strings.Contains(found[1].Why, "an action that was set aside too") {
		t.Errorf("the review of an action that is not in the ledger of the others is kept as %+v", found)
	}
	for name, another := range map[string]bool{"the same action": false, "another action": true} {
		next := w.Clone()
		hosttest.Must(t, next.Store.Append(common))
		hosttest.Must(t, next.Book.Follow())
		hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "nut", File: "one", Events: 2, Results: w.LostAfter(len(common))}, factory.Satelle))
		if another {
			hosttest.Must(t, next.Book.Move("sto_2", "last", "", "it is done", hosttest.Ann))
			hosttest.Must(t, next.Book.Note(engine.OpDeclined, "sto_2", engine.Action{}, factory.Satelle))
			asks(next)
		}
		a := next.NextOf("sto_2")
		r, _, _ := next.Had(t.Context(), a)
		if a.Gate != engine.ReviewGate || (r != nil) == another || r != nil && r.Reason != "only a person can" {
			t.Errorf("%s: for %+v the review that was set aside gives %+v", name, a, r)
		}
		hosttest.Must(t, next.SettleAsides())
		list, err := next.Missed()
		hosttest.Must(t, err)
		if (len(list) == 1) != another || another && !strings.Contains(list[0].Reason, "the result of reviewing the action was set aside on nut and is not taken: the action that it judged is not open any more") {
			t.Errorf("%s: it is named as %+v", name, list)
		}
	}
}
