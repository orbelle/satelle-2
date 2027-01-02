package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (m *member) asidesOf() (found []setAside) {
	m.t.Helper()
	for _, e := range m.events0() {
		if e.Operation == OpAside {
			var said setAside
			must(m.t, json.Unmarshal([]byte(e.Evidence), &said))
			found = append(found, said)
		}
	}
	return found
}

func TestAResultThatWasSetAsideIsTakenAndItsStepIsNotDoneAgain(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		s.grace = noGrace
		fl := outageOf(s, "")
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		fl.works(a, "sto_1")
		fl.works(b, "sto_2")
		a.sentAll()
		s.cutsOffPrime(a)
		a.opens("sto_1")
		s.endsCutOff(a, "sto_1")
		s.namesAnother(b)
		b.until("the new prime has no place for it", func() bool {
			now, err := b.Status(t.Context())
			must(t, err)
			return slices.ContainsFunc(now.Places, func(l Line) bool { return l.Item == "sto_1" })
		})
		a.cut.Store(false)
		b.until("its results are taken", func() bool { return b.ended("sto_1") })
		if b.runs("sto_2") == "" {
			t.Error("AC3: the new prime had a place in this test")
		}
		fl.begins("sto_1", 1)
		taken := 0
		for _, step := range []string{"first", "second"} {
			for _, r := range b.finished("sto_1", step) {
				if r.Verdict != engine.Passed || r.From == "" {
					t.Errorf("AC3: at %s it holds %+v", step, r)
				}
				taken++
			}
		}
		it, err := b.item("sto_1")
		must(t, err)
		if got := git(t, b.child, "show", it.Revision.ID+":made-sto_1"); taken != 3 || got != "sto_1" {
			t.Errorf("AC3: %d results were taken and not 3, and the commit holds %q", taken, got)
		}
		if list, err := b.missed(); err != nil || len(list) != 0 {
			t.Errorf("AC3: what was taken is named as not taken: %+v %v", list, err)
		}
		b.opens("sto_2")
		b.until("its own work ends", func() bool { return b.ended("sto_2") })
	})
}

func TestAFileIsNamedOnlyTogetherWithItsResults(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := outageOf(s, "")
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		fl.works(a, "sto_1")
		a.sentAll()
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
				if named++; len(resultsOf(cloud.Host{Offer: said.Offer}, file.File)) == 0 {
					alone++
				}
			}
		}
		a.asked.Store(&asked)
		s.cutsOffPrime(a)
		git(t, a.child, "remote", "set-url", "--push", "origin", fl.bare+".gone")
		a.opens("sto_1")
		s.endsCutOff(a, "sto_1")
		s.namesAnother(b)
		a.cut.Store(false)
		a.until("its events are set aside", func() bool { return a.asideCount() == 1 && slices.Equal(a.events0(), b.events0()) })
		time.Sleep(2*again + every)
		mu.Lock()
		early := named
		mu.Unlock()
		if early != 0 || len(b.asidesOf()) != 0 {
			t.Fatalf("AC3: a file is named %d times before its commit is at the git remote, and the ledger holds %+v", early, b.asidesOf())
		}
		git(t, a.child, "remote", "set-url", "--push", "origin", fl.bare)
		b.until("its results are taken", func() bool { return b.ended("sto_1") })
		said := b.asidesOf()
		mu.Lock()
		defer mu.Unlock()
		if len(said) != 1 || len(said[0].Results) != 3 || named == 0 || alone != 0 {
			t.Errorf("AC3: of %d beats that name the file %d have no result, and the ledger holds %+v", named, alone, said)
		}
		if got := b.finished("sto_1", "first"); len(got) != 1 || got[0].From != said[0].Results[0].Event {
			t.Errorf("AC3: the result is recorded as %+v", got)
		}
	})
}

func (w *trial) finish(id string, kind engine.Kind, revision string) {
	w.t.Helper()
	due, err := w.Book.Due()
	must(w.t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id && a.Kind == kind })
	if i < 0 {
		w.t.Fatalf("no %s is due for %s: %+v", kind, id, due)
	}
	must(w.t, w.Book.Do(due[i], satelle, worker))
	r := due[i].Answer(engine.Passed, "")
	if revision != "" {
		r.After = &engine.Revision{ID: revision}
	}
	must(w.t, w.Book.Finish(r, satelle))
}

func TestWhatCannotBeTakenIsInStatusUntilAPersonHasSeenIt(t *testing.T) {
	t.Parallel()
	old := newSmall(t)
	write(t, old.Root+"/"+folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"asked\"\n[steps.asked]\ngates = [\"owner\"]\npass = \"last\"\n[steps.last]\nend = true\n")
	write(t, old.Root+"/"+folder+"/workflows/rules.toml", "[gates.owner]\nperson = \"owner\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	git(t, old.Root, "add", "--all")
	git(t, old.Root, "commit", "--quiet", "-m", "Asked")
	old.apply()
	next := old.clone()
	at := func(id, revision string) {
		must(t, old.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		must(t, old.Book.Revise(id, engine.Revision{ID: revision}, satelle))
	}
	for _, id := range []string{"sto_other", "sto_same", "sto_answered", "sto_ended"} {
		at(id, "r1")
	}
	old.finish("sto_answered", engine.KindCommand, "")
	for range 2 {
		due, err := old.Book.Due()
		must(t, err)
		for _, a := range due {
			if a.Item == "sto_answered" {
				must(t, old.Book.Do(a, satelle, worker))
			}
		}
	}
	common, err := old.store.Read(0)
	must(t, err)
	must(t, next.store.Append(common))
	must(t, next.Book.Follow())

	for _, id := range []string{"sto_other", "sto_same", "sto_ended"} {
		old.finish(id, engine.KindCommand, "")
	}
	must(t, old.Answer("sto_answered", "owner", true, "it is good", ann))
	at("sto_new", "r1")
	all, err := old.store.Read(uint64(len(common)))
	must(t, err)
	must(t, old.setAside(all))
	files, err := old.asideFiles()
	must(t, err)
	lost, err := old.readAside(files[0])
	must(t, err)
	must(t, next.Book.Revise("sto_other", engine.Revision{ID: "r2"}, satelle))
	next.finish("sto_ended", engine.KindCommand, "")
	note := setAside{Host: "nut (host 1)", File: files[0], Events: lost.events, Results: lost.results}
	must(t, next.Book.Note(OpAside, "", note, satelle))
	must(t, next.settleAsides())
	must(t, next.settleAsides())

	write(t, next.runtime("joined.json"), `{"Server":"http://127.0.0.1:1","Name":"trial","Sent":1}`)
	named := func(f *Factory) (found []Line, waits []Line) {
		t.Helper()
		s, err := f.Status(t.Context())
		must(t, err)
		return slices.DeleteFunc(s.Person, func(l Line) bool { return !strings.HasPrefix(l.Do, "seen ") }),
			slices.DeleteFunc(s.Waits, func(l Line) bool { return !strings.Contains(l.What, "was set aside") })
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
	must(t, next.Close())
	again, err := Open(next.Root)
	must(t, err)
	defer again.Close()
	if after, _ := named(again); !slices.Equal(after, got) {
		t.Fatalf("AC3: after a restart status names %+v", after)
	}
	for i, l := range got {
		list, err := again.missed()
		must(t, err)
		if l.Do != "seen "+strconv.FormatUint(list[0].at, 10) {
			t.Errorf("AC3: it is seen by %q and not %d", l.Do, list[0].at)
		}
		holds(t, again.Saw(list[0].at, lead), "only a person says that they saw it")
		if left, _ := named(again); len(left) != len(got)-i {
			t.Errorf("after an agent was refused status names %+v", left)
		}
		must(t, again.Saw(list[0].at, ann))
		if left, _ := named(again); len(left) != len(got)-i-1 {
			t.Errorf("AC3: after it was seen status names %+v", left)
		}
		if err := again.Saw(list[0].at, ann); err == nil {
			t.Error("AC3: it is seen twice")
		}
	}
}

func TestAResultThatIsTooLongOrCannotBeWrittenIsSentByNameOnly(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
		must(t, w.Book.Revise(id, engine.Revision{ID: "r1"}, satelle))
	}
	common, err := w.store.Read(0)
	must(t, err)
	for n, reason := range []string{"short", "a \x00 in it", strings.Repeat("long ", offerSize)} {
		id := fmt.Sprintf("sto_%d", n+1)
		due, err := w.Book.Due()
		must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		must(t, w.Book.Do(due[i], satelle, worker))
		result := due[i].Answer(engine.Passed, reason)
		result.After = &engine.Revision{ID: "r2"}
		must(t, w.Book.Finish(result, satelle))
	}
	lost, err := w.store.Read(uint64(len(common)))
	must(t, err)
	found, unsent, err := outcomes(common, lost, "host 1")
	must(t, err)
	if len(unsent) != 1 || unsent[0].Item != "sto_1" {
		t.Errorf("AC3: a file waits for the commits %+v, and only that of sto_1 is offered", unsent)
	}
	if len(found) != 3 || found[0].Result == nil || found[0].Start.Worker != "host 1" || found[1].Result != nil || found[2].Result != nil || found[2].Why == "" {
		t.Errorf("AC3: the results are offered as %+v", found)
	}
}

func TestAResultThatWasSetAsideSaysThatItsPlaceWentToAnotherFactory(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	next := w.clone()
	for _, f := range []*trial{w, next} {
		f.apply()
		must(t, f.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child", Revision: engine.Revision{ID: "r1"}}, ann))
	}
	common, err := w.store.last()
	must(t, err)
	r := w.begin("sto_1", worker).Answer(engine.Passed, "")
	r.After = &engine.Revision{ID: "r1"}
	must(t, w.Book.Finish(r, satelle))
	must(t, w.Book.Note(engine.OpLeft, "sto_1", engine.Action{Cause: engine.CauseTurn, Reason: "another has it"}, satelle))
	all, err := w.store.Read(0)
	must(t, err)
	found, _, err := outcomes(all[:common], all[common:], "host 1")
	must(t, err)
	if len(found) != 1 || found[0].Result == nil {
		t.Fatalf("the results are offered as %+v", found)
	}
	must(t, next.Book.Note(OpAside, "", setAside{Host: "host 1", File: "aside", Results: found}, satelle))
	due, err := next.Book.Due()
	must(t, err)
	if got, _, _ := next.had(t.Context(), due[0]); got == nil || !got.Left {
		t.Errorf("the next prime takes %+v", got)
	}
}

func (fl *fleet) endsAside(keeps bool) (a, b *member) {
	fl.t.Helper()
	a, b = fl.hosts[0], fl.hosts[1]
	fl.ready()
	fl.works(a, "sto_1")
	fl.works(b, "sto_2")
	a.sentAll()
	fl.cutsOffPrime(a)
	if keeps {
		git(fl.t, a.child, "remote", "set-url", "--push", "origin", fl.bare+".gone")
	}
	a.opens("sto_1")
	fl.endsCutOff(a, "sto_1")
	fl.namesAnother(b)
	b.cut.Store(true)
	a.cut.Store(false)
	a.until("its events are set aside", func() bool { return a.asideCount() == 1 })
	return a, b
}

func TestAResultThatIsNamedTogetherWithThePrimeIsTakenBeforeAPlaceIsGiven(t *testing.T) {
	t.Parallel()
	for name, keeps := range map[string]bool{"it is offered already": false, "its commit is still on its way": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				fl := outageOf(s, "")
				fl.ready()
				fl.hosts[0].sets(fl.hosts[0].fullName(), "machine_tags=machine:container")
				a, _ := fl.endsAside(keeps)
				s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now.Add(-time.Minute) })
				a.until("it is prime again", func() bool { _, may := a.role.may(); return may })
				if keeps {
					time.Sleep(again + 4*every)
					fl.begins("sto_1", 1)
					git(t, a.child, "remote", "set-url", "--push", "origin", fl.bare)
				}
				a.until("the result is taken", func() bool { return a.ended("sto_1") })
				fl.begins("sto_1", 1)
				if got := a.finished("sto_1", "first"); len(got) != 1 || got[0].From == "" {
					t.Errorf("AC3: the result is recorded as %+v", got)
				}
				for _, e := range a.events0() {
					if e.Subject == "sto_1" && e.Station == "first" && (e.Operation == engine.OpStarted || e.Operation == engine.OpFinished) && !strings.Contains(e.Evidence, `"MachineTags":["machine:container"]`) {
						t.Errorf("%s is recorded without the tags of the machine that did the work: %s", e.Operation, e.Evidence)
					}
				}
			})
		})
	}
}

func (w *trial) lostAfter(common int) []outcome {
	w.t.Helper()
	all, err := w.store.Read(0)
	must(w.t, err)
	found, _, err := outcomes(all[:common], all[common:], "host 1")
	must(w.t, err)
	return found
}

func (w *trial) newest() int {
	w.t.Helper()
	last, err := w.store.last()
	must(w.t, err)
	return int(last)
}

func TestAResultIsFoundInTheLedgerAsSoonAsItIsRecorded(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "sto_1", Repository: "child"}, ann))
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r1"}, satelle))
	next := w.clone()
	common, err := w.store.Read(0)
	must(t, err)
	must(t, next.store.Append(common))
	must(t, next.Book.Follow())
	due, err := next.Book.Due()
	must(t, err)
	if r, _, waits := next.had(t.Context(), due[0]); r != nil || waits {
		t.Fatalf("AC3: a result is there before one was recorded: %+v", r)
	}
	w.finish("sto_1", engine.KindCommand, "")
	must(t, next.Book.Note(OpAside, "", setAside{Host: "nut", File: "one", Events: 2, Results: w.lostAfter(len(common))}, satelle))
	if r, _, _ := next.had(t.Context(), due[0]); r == nil || r.From == "" {
		t.Errorf("AC3: the ledger holds the result and it is not taken: %+v", r)
	}
}

func newRouted(t *testing.T) *trial {
	t.Helper()
	w := newSmall(t)
	write(t, w.Root+"/"+folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n[[route]]\nfrom = [\"first\"]\nto = \"last\"\ngates = [\"seen\", \"owner\"]\n")
	write(t, w.Root+"/"+folder+"/workflows/rules.toml", "[gates.seen]\ncommand = \"small\"\n[gates.owner]\nperson = \"owner\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Routed")
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "sto_1", Repository: "child"}, ann))
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r1"}, satelle))
	return w
}

func (w *trial) request() uint64 {
	w.t.Helper()
	must(w.t, w.Book.Move("sto_1", "last", "", "it is done", ann))
	it, err := w.item("sto_1")
	must(w.t, err)
	return it.Request.Event()
}

func TestAResultForAMoveThatIsNotAskedAnyMoreIsNamed(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string]bool{"declined": false, "asked again": true} {
		w := newRouted(t)
		w.request()
		common, err := w.store.Read(0)
		must(t, err)
		next := w.clone()
		must(t, next.store.Append(common))
		must(t, next.Book.Follow())
		w.finish("sto_1", engine.KindCommand, "")
		must(t, next.Book.Note(OpAside, "", setAside{Host: "nut", File: "one", Events: 2, Results: w.lostAfter(len(common))}, satelle))
		must(t, next.settleAsides())
		if list, err := next.missed(); err != nil || len(list) != 0 {
			t.Fatalf("AC3: %s: while the move is asked it is not taken: %+v %v", name, list, err)
		}
		must(t, next.Book.Note(engine.OpDeclined, "sto_1", engine.Action{}, satelle))
		if asked {
			next.request()
		}
		must(t, next.settleAsides())
		list, err := next.missed()
		must(t, err)
		if len(list) != 1 || !strings.Contains(list[0].Reason, "is not asked any more") {
			t.Errorf("AC3: %s: it is named as %+v", name, list)
		}
	}
}

func TestAResultKnowsTheMoveThatWasAskedWhenItWasJudged(t *testing.T) {
	t.Parallel()
	w := newRouted(t)
	turn := w.request()
	must(t, w.Book.Note(engine.OpReworded, "sto_1", engine.Created{Title: "other words"}, satelle))
	common := w.newest()
	w.finish("sto_1", engine.KindCommand, "")
	if found := w.lostAfter(common); len(found) != 1 || found[0].For != turn {
		t.Errorf("AC3: after new words the move at %d is still asked, and the result is for %+v", turn, found)
	}

	w = newRouted(t)
	must(t, w.Book.Note(engine.OpStayed, "sto_1", engine.Action{Reason: "it waits"}, satelle))
	w.request()
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r2"}, satelle))
	common = w.newest()
	w.finish("sto_1", engine.KindCommand, "")
	if found := w.lostAfter(common); len(found) != 1 || found[0].For != 0 {
		t.Errorf("AC3: a new revision ended the move, and the result is for %+v", found)
	}
}
