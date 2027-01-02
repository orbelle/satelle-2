package share_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestATaskOfOneMachineIsDoneByNoOther(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Tidying(2, engine.OnMachine)
	a := fl.Hosts[0]
	first := a.Begins("tidy", "")
	if len(first) != 2 {
		t.Fatalf("two machines have the runs %v", first)
	}
	a.Until("each machine did its own", func() bool { return a.Ended(first[0]) && a.Ended(first[1]) })
	for i, want := range []string{"host 1", "host 2"} {
		if who := a.StartedBy(first[i]); !slices.Equal(who, []string{want}) {
			t.Errorf("the task of %s was done by %v", want, who)
		}
	}
	a.RaiseAt("sto_1")
	a.Until("the prime is full", a.Started("sto_1"))
	if who := a.Runs("sto_1"); who != "host 1" {
		t.Fatalf("the story is with %s", who)
	}
	mine := a.Begins("tidy", "host 1")[0]
	a.Lists(mine, func(s work.Status) []factory.Line { return s.Places }, "works on 1 of 1 items", "it is the task of")
	a.Until("it waits for long", func() bool { return a.WaitsSince(mine, 3*time.Second) })
	if who := a.StartedBy(mine); len(who) != 0 {
		t.Errorf("while its machine is full its task was given to %v", who)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("its machine does it", func() bool { return a.Ended(mine) })
	if who := a.StartedBy(mine); !slices.Equal(who, []string{"host 1"}) {
		t.Errorf("the task of host 1 was done by %v", who)
	}
}

func TestAMachineThatTakesNothingNewStillDoesItsOwnScheduledTasks(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	flow := strings.Replace(hosttest.Tidy, "command = \"tidy\"", "command = \"tidy\"\ngates = [\"seen\"]", 1) + "on = \"machine\"\n"
	flow += "[schedules.soon]\nworkflow = \"tidy\"\nevery = \"3s\"\nrepository = \"child\"\non = \"machine\"\n"
	fl := s.Fleet(2, hosttest.Somebody, map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen, "tidy.toml": flow}, map[string]string{"hold": hosttest.Hold, "look": "true\n", "tidy": hosttest.Tidies})
	a := fl.Hosts[0]
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.credentials SET machine = 'attic' WHERE id = 2")
	fl.Ready()
	a.Until("the second machine serves under its own name", func() bool {
		j, err := a.Joined()
		hosttest.Must(t, err)
		return slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return h.ID == 2 && h.Machine == "attic" && h.Serves }) &&
			slices.ContainsFunc(a.Role.Known(), func(h cloud.Host) bool { return h.ID == 2 && h.Machine == "attic" })
	})
	a.Sets("attic", "max_stories=0")
	a.Sets(factory.Hostname(), "max_stories=0")
	a.RaiseAt("sto_1")

	made := func(schedule string) (ids []string) {
		a.Book.View(func(_ engine.Applied, state engine.State) {
			for id, it := range state.Items {
				if it.Run != nil && it.Run.Schedule == schedule {
					ids = append(ids, id)
				}
			}
		})
		return ids
	}
	doneBy := func(id, who string) {
		t.Helper()
		var did []string
		for _, step := range a.Did(id, engine.OpStarted) {
			did = append(did, strings.TrimSpace(step.Step+" "+step.Gate)+" on "+step.Worker)
		}
		if want := []string{"clean on " + who, "clean seen on " + who}; !slices.Equal(did, want) {
			t.Errorf("the task of %s was done as %q, and not %q", who, did, want)
		}
	}
	machines := []string{"host 1", "host 2"}
	before := made("soon")
	for _, who := range machines {
		var due string
		a.Until("a task that came due is done for "+who, func() bool {
			for _, id := range made("soon") {
				if !slices.Contains(before, id) && a.RunOf(id).Machine == who && a.Ended(id) {
					due = id
				}
			}
			return due != ""
		})
		doneBy(due, who)
	}
	begun := a.Begins("tidy", "")
	if len(begun) != len(machines) {
		t.Fatalf("two machines have the runs %v", begun)
	}
	for i, who := range machines {
		a.Until("the task that was started is done for "+who, func() bool { return a.Ended(begun[i]) })
		doneBy(begun[i], who)
	}
	a.Lists("sto_1", func(s work.Status) []factory.Line { return slices.Concat(s.Places, s.Waits) }, share.NothingNew)
	if who := a.StartedBy("sto_1"); len(who) != 0 {
		t.Errorf("the story was given to %v", who)
	}
}

func TestOnlyATaskOfItsOwnGoesToAMachineThatTakesNothingNew(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	flow := strings.Replace(hosttest.Tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n"
	flow += "[schedules.common]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\non = \"factory\"\n"
	w.Put(map[string]string{"workflows/tidy.toml": flow, factory.MachinesFile: "max_stories = 1\n"})
	hosttest.Must(t, w.Book.Create("sto_0", engine.Created{Title: "waits", Repository: "child"}, hosttest.Ann))
	joins := func(names ...string) {
		t.Helper()
		offers := map[string]factory.Offer{}
		for _, name := range names {
			offers[name] = factory.Offer{Items: 1}
		}
		w.JoinedBy(offers)
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.Role.Known()}
		}))
	}
	joins("attic")
	starts := func(schedule string) []string {
		t.Helper()
		ids, err := w.StartSchedule(schedule, "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
		hosttest.Must(t, err)
		return ids
	}
	own, common := starts("tidy"), starts("common")[0]
	w.AllSent()
	w.Sets("nut", "max_stories=0")
	w.Sets("attic", "max_stories=0")
	ownWork := func(when string) {
		t.Helper()
		for i, who := range []string{"host 1", "host 2"} {
			for what, a := range hosttest.WorkOf(own[i], "tidy") {
				w.GoesAs(when+": "+what+" of the task of "+who, a, who, "")
			}
		}
	}
	ownWork("without a pace")
	for id, workflow := range map[string]string{"sto_0": "small", common: "tidy"} {
		for what, a := range hosttest.WorkOf(id, workflow) {
			w.GoesAs(what+" of "+id, a, "", "m1: "+share.NothingNew+"; m2: "+share.NothingNew)
		}
	}

	known := w.Role.Known()
	away := slices.Clone(known)
	away[1].Serves = false
	w.Role.Know(away)
	for what, a := range hosttest.WorkOf(own[1], "tidy") {
		who, why, _ := w.Assign(t.Context(), a)
		if who != "" || !strings.Contains(why, "m1: it is the task of ") || strings.Contains(why, share.NothingNew) {
			t.Errorf("while its machine is away %s of its task goes to %q: %s", what, who, why)
		}
	}

	w.Parallel("[machine]\n", "[machine]\n[parallel]\n")
	joins("attic", "barn")
	w.ReadyItems(2)
	w.AllSent()
	w.Begin("sto_1", "host 3")
	w.Begin("sto_2", "host 3")
	w.Pace()
	story := hosttest.WorkOf("sto_0", "small")["a step"]
	w.GoesAs("a story while the others are full", story, "", "the factory works on 2 of 2 items")
	ownWork("while the others are full")
	w.Sets("", "parallel.limit=2")
	w.Pace()
	for _, id := range own {
		w.GoesAs("a task at the hard limit", hosttest.WorkOf(id, "tidy")["a step"], "", "the factory works on 2 of 2 items")
	}
}

func TestAMachineShortOfMemoryAndFullStillStartsItsOwnScheduledTask(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	flow := strings.Replace(hosttest.Tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n"
	flow += "[schedules.common]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\non = \"factory\"\n"
	w.Put(map[string]string{"workflows/tidy.toml": flow, factory.MachinesFile: "max_stories = 1\n"})
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 2\n")
	w.ReadyItems(3)
	joins := func(this, other *cloud.Load) {
		t.Helper()
		w.Gauge.Last = this
		w.JoinedBy(map[string]factory.Offer{"attic": {Items: 1, Full: "its places are taken", Load: other}})
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.Role.Known()}
		}))
	}
	calm := func() *cloud.Load { return &cloud.Load{Number: 1, Most: 1} }
	short := func() *cloud.Load {
		l := calm()
		l.Short = &cloud.Shortage{Measure: factory.FreeMemory, Why: "it is so"}
		return l
	}
	joins(calm(), calm())
	starts := func(schedule string) []string {
		t.Helper()
		ids, err := w.StartSchedule(schedule, "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
		hosttest.Must(t, err)
		return ids
	}
	own, common := starts("tidy"), starts("common")[0]
	w.AllSent()
	w.Begin("sto_1", "host 1")
	w.Begin("sto_2", "host 2")
	w.Pace()
	placed := []string{"a step", "a gate"}
	for _, id := range own {
		for _, what := range placed {
			w.GoesAs(what+" of a task while no memory is short", hosttest.WorkOf(id, "tidy")[what], "", "the factory works on 2 of 2 items")
		}
	}
	held := func(measure string) func() *cloud.Load {
		return func() *cloud.Load {
			l := calm()
			l.Held = []cloud.Shortage{{Measure: measure, Why: "it is so"}, {Measure: "load", Why: "it is so"}}
			return l
		}
	}
	joins(short(), short())
	hosttest.Must(t, w.Book.Revise(own[1], engine.Revision{ID: "made"}, factory.Satelle))
	w.Pushes(own[1], "made")
	w.AllSent()
	states := []func() *cloud.Load{held("swap"), held("memory disk /tmp"), short}
	for _, state := range states {
		joins(state(), state())
		w.AllSent()
		for i, who := range []string{"host 1", "host 2"} {
			for what, a := range hosttest.WorkOf(own[i], "tidy") {
				w.GoesAs(what+" of the task of "+who, a, who, "")
			}
		}
	}
	for what, a := range hosttest.WorkOf(common, "tidy") {
		w.GoesAs(what+" of a task of the factory", a, "", "m1: it is short of memory: it is so; m2: it is short of memory: it is so")
	}

	p := &factory.Places{}
	hosttest.Must(t, p.Joins([]string{w.Root, "other"}, time.Now()))
	hosttest.Must(t, p.Says("other", func() factory.AtHand { return factory.AtHand{Busy: []string{"one"}, Own: 1, Most: 1} }, time.Now()))
	_, err := p.Begins("other", "one", time.Now(), func() (bool, error) { return true, nil })
	hosttest.Must(t, err)
	w.LentBy(p)
	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	var begun map[string]string
	given := sh.Loop.Starts
	sh.Loop.Goes = nil
	sh.Loop.Starts = func(a engine.Action, who string, _ func() (bool, error)) (bool, error) {
		_, err := given(a, who, func() (bool, error) {
			begun[a.Item] = who
			return false, nil
		})
		return false, err
	}
	for _, state := range states {
		begun = map[string]string{}
		joins(state(), state())
		w.AllSent()
		hosttest.Must(t, sh.Loop.Settle(t.Context()))
		if want := map[string]string{own[0]: "host 1", own[1]: "host 2"}; !maps.Equal(begun, want) {
			t.Errorf("behind a story that waits, with the shared places taken, %v begin, and not %v: %+v", begun, want, state())
		}
		if why, got := w.GetsPlace(t.Context(), hosttest.WorkOf(own[0], "tidy")["a step"]); !got {
			t.Errorf("handed over by another prime the task does not begin: %s", why)
		}
	}

	a := hosttest.WorkOf(own[0], "tidy")["a step"]
	h := w.Enter(a, cloud.Lease{})
	defer w.CountsBeside(t.Context(), h, a)()
	p.Crests.Rises(3)
	if most := p.Crests.Most(h); most != 0 {
		t.Errorf("a limit of the task, which has no place, would count as beside %d places", most)
	}
}

func TestAScheduledTaskWaitsForAPlaceWhileAStoryRuns(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Tidying(1, engine.OnFactory)
	a := fl.Hosts[0]
	a.RaiseAt("sto_1")
	a.Until("the story runs", a.Started("sto_1"))
	id := a.Begins("tidy", "")[0]
	a.Lists(id, func(s work.Status) []factory.Line { return s.Places }, "works on 1 of 1 items")
	if who := a.StartedBy(id); len(who) != 0 {
		t.Errorf("without a place it was started by %v", who)
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open-sto_1"), "")
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended(id) })
	if lapsed := a.Did("sto_1", engine.OpLapsed); len(lapsed) != 0 || strings.Count(hosttest.Read(t, fl.Folder, "sto_1"), "start") != 1 {
		t.Errorf("the story was disturbed: %+v", lapsed)
	}
	finished := false
	for _, e := range a.Events0() {
		finished = finished || e.Subject == "sto_1" && e.Operation == engine.OpFinished
		if e.Subject == id && e.Operation == engine.OpStarted && !finished {
			t.Error("the task began while the story ran")
		}
	}
}

func TestAPrimeThatIsCutOffBeginsNoRunThatTheServerDoesNotKnow(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Tidying(2, engine.OnFactory)
	a, b := fl.Hosts[0], fl.Hosts[1]
	a.Until("everything is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
	a.Cut.Store(true)
	lost := a.Begins("tidy", "")[0]
	a.Until("the run waits for the server", func() bool {
		o, ok := a.ObstacleOf(lost)
		return ok && strings.Contains(o.Why, "the server does not hold yet that "+lost+" was made")
	})
	a.Role.Set(false, true, 1, time.Now())
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'")
	b.Says("this machine is prime under number")
	made := b.Begins("tidy", "")[0]
	b.Until("the next prime does the run", func() bool { return b.Ended(made) })
	a.Cut.Store(false)
	a.Until("the earlier prime has the ledger of the next", func() bool {
		_, err := a.Item(lost)
		return err != nil && a.Ended(made)
	})
	if ran := hosttest.Read(t, fl.Folder, "tidied"); ran != made+"\n" {
		t.Errorf("the task ran for %q, and not once for %s", ran, made)
	}
}

func TestATaskOfAScheduleTakesTheAnswerOfItsAgentWithoutAVerdict(t *testing.T) {
	testutil.Beside(t)
	for _, answer := range []string{engine.FoundWork, engine.FoundNothing} {
		for name, takenOver := range map[string]bool{"": false, " after the next program took over": true} {
			t.Run(answer+name, func(t *testing.T) {
				testutil.Beside(t)
				look := strings.Replace(hosttest.Works, `"small"`, `"look"`, 1) + "[schedules.look]\nworkflow = \"look\"\nevery = \"24h\"\non = \"factory\"\nrepository = \"child\"\n"
				m := hosttest.Alone(t, hosttest.AgentWork("workflows/look.toml", look, "skills/do.md", "Do it.\n\nomits verdict\ngives-first \"answer\":\""+answer+"\"\n"))
				id := m.Begins("look", "")[0]
				goOn := m.Paused(id)
				m.ServeNext(hosttest.Takes)
				m.AtWork(id)
				if takenOver {
					m.HandsOver()
					m.ServeNext(hosttest.Takes)
				}
				goOn()
				m.Once(id)
				it, err := m.Item(id)
				hosttest.Must(t, err)
				nothing := answer == engine.FoundNothing
				step := "last"
				if nothing {
					step = "first"
				}
				if it.Step != step || it.Run.Failed() || it.Run.Nothing() != nothing || nothing && it.Run.Reason != "first is done" {
					t.Errorf("it ended at %s: %+v", it.Step, it.Run)
				}
				var ends []engine.Report
				for _, e := range m.Events0() {
					if e.Subject == id && e.Operation == engine.OpFinished {
						var r engine.Report
						hosttest.Must(t, json.Unmarshal([]byte(e.Evidence), &r))
						ends = append(ends, r)
					}
				}
				if len(ends) != 1 || ends[0].Verdict != engine.Passed || ends[0].Answer != answer || ends[0].Reason != "first is done" {
					t.Errorf("the ledger holds %+v", ends)
				}
			})
		}
	}
}
