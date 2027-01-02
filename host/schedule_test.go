package host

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
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	tidy     = "name = \"tidy\"\nstart = \"clean\"\n[steps.clean]\ncommand = \"tidy\"\npass = \"cleaned\"\n[steps.cleaned]\nend = true\n[schedules.tidy]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\n"
	tidies   = "echo $SATELLE_ITEM >> $stage/tidied\n"
	somebody = "[people]\nann = []\n"
)

func (s *site) tidying(n int, on string) *fleet {
	s.t.Helper()
	fl := s.fleet(n, somebody, map[string]string{"small.toml": twoSteps, "rules.toml": seen, "tidy.toml": tidy + "on = \"" + on + "\"\n"}, map[string]string{"hold": hold, "look": "true\n", "tidy": tidies})
	if n > 1 {
		fl.ready()
		fl.hosts[0].until("the machines that serve are written down", func() bool {
			j, err := fl.hosts[0].Joined()
			must(s.t, err)
			return len(j.Hosts) == n && !slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return !h.Serves })
		})
	}
	return fl
}

func (m *member) begins(name, machine string) (ids []string) {
	m.t.Helper()
	ids, err := m.StartSchedule(name, machine, engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(m.t, err)
	return ids
}

func (w *trial) allSent() {
	w.t.Helper()
	last, err := w.store.last()
	must(w.t, err)
	must(w.t, w.setJoined(func(now *joined) *joined {
		now.Sent = last
		return now
	}))
}

func (m *member) startedBy(id string) (who []string) {
	m.t.Helper()
	for _, a := range m.did(id, engine.OpStarted) {
		who = append(who, a.Worker)
	}
	return who
}

func (m *member) waitsSince(id string, long time.Duration) bool {
	found, ok := m.obstacleOf(id)
	return ok && found.why != "" && found.since.Add(long).Before(time.Now())
}

func TestATaskOfOneMachineIsDoneByNoOther(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.tidying(2, engine.OnMachine)
		a := fl.hosts[0]
		first := a.begins("tidy", "")
		if len(first) != 2 {
			t.Fatalf("two machines have the runs %v", first)
		}
		a.until("each machine did its own", func() bool { return a.ended(first[0]) && a.ended(first[1]) })
		for i, want := range []string{"host 1", "host 2"} {
			if who := a.startedBy(first[i]); !slices.Equal(who, []string{want}) {
				t.Errorf("the task of %s was done by %v", want, who)
			}
		}
		a.raise("sto_1")
		a.until("the prime is full", a.started("sto_1"))
		if who := a.runs("sto_1"); who != "host 1" {
			t.Fatalf("the story is with %s", who)
		}
		mine := a.begins("tidy", "host 1")[0]
		a.lists(mine, func(s Status) []Line { return s.Places }, "works on 1 of 1 items", "it is the task of")
		a.until("it waits for long", func() bool { return a.waitsSince(mine, 3*time.Second) })
		if who := a.startedBy(mine); len(who) != 0 {
			t.Errorf("while its machine is full its task was given to %v", who)
		}
		write(t, filepath.Join(fl.stage, "open-sto_1"), "")
		a.until("its machine does it", func() bool { return a.ended(mine) })
		if who := a.startedBy(mine); !slices.Equal(who, []string{"host 1"}) {
			t.Errorf("the task of host 1 was done by %v", who)
		}
	})
}

func TestAMachineThatTakesNothingNewStillDoesItsOwnScheduledTasks(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		flow := strings.Replace(tidy, "command = \"tidy\"", "command = \"tidy\"\ngates = [\"seen\"]", 1) + "on = \"machine\"\n"
		flow += "[schedules.soon]\nworkflow = \"tidy\"\nevery = \"3s\"\nrepository = \"child\"\non = \"machine\"\n"
		fl := s.fleet(2, somebody, map[string]string{"small.toml": twoSteps, "rules.toml": seen, "tidy.toml": flow}, map[string]string{"hold": hold, "look": "true\n", "tidy": tidies})
		a := fl.hosts[0]
		s.memory.Renamed(2, "attic", cloud.ByPerson)
		fl.ready()
		a.until("the second machine serves under its own name", func() bool {
			j, err := a.Joined()
			must(t, err)
			return slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return h.ID == 2 && h.Machine == "attic" && h.Serves }) &&
				slices.ContainsFunc(a.role.known(), func(h cloud.Host) bool { return h.ID == 2 && h.Machine == "attic" })
		})
		a.sets("attic", "max_stories=0")
		a.sets(hostname(), "max_stories=0")
		a.raise("sto_1")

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
			for _, step := range a.did(id, engine.OpStarted) {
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
			a.until("a task that came due is done for "+who, func() bool {
				for _, id := range made("soon") {
					if !slices.Contains(before, id) && a.runOf(id).Machine == who && a.ended(id) {
						due = id
					}
				}
				return due != ""
			})
			doneBy(due, who)
		}
		begun := a.begins("tidy", "")
		if len(begun) != len(machines) {
			t.Fatalf("two machines have the runs %v", begun)
		}
		for i, who := range machines {
			a.until("the task that was started is done for "+who, func() bool { return a.ended(begun[i]) })
			doneBy(begun[i], who)
		}
		a.lists("sto_1", func(s Status) []Line { return slices.Concat(s.Places, s.Waits) }, nothingNew)
		if who := a.startedBy("sto_1"); len(who) != 0 {
			t.Errorf("the story was given to %v", who)
		}
	})
}

func TestOnlyATaskOfItsOwnGoesToAMachineThatTakesNothingNew(t *testing.T) {
	proc(t)
	w := newSmall(t)
	flow := strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n"
	flow += "[schedules.common]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\non = \"factory\"\n"
	w.put(map[string]string{"workflows/tidy.toml": flow, machinesFile: "max_stories = 1\n"})
	must(t, w.Book.Create("sto_0", engine.Created{Title: "waits", Repository: "child"}, ann))
	joins := func(names ...string) {
		t.Helper()
		offers := map[string]offer{}
		for _, name := range names {
			offers[name] = offer{Items: 1}
		}
		w.joinedBy(offers)
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
		}))
	}
	joins("attic")
	starts := func(schedule string) []string {
		t.Helper()
		ids, err := w.StartSchedule(schedule, "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
		must(t, err)
		return ids
	}
	own, common := starts("tidy"), starts("common")[0]
	w.allSent()
	w.sets("nut", "max_stories=0")
	w.sets("attic", "max_stories=0")
	ownWork := func(when string) {
		t.Helper()
		for i, who := range []string{"host 1", "host 2"} {
			for what, a := range workOf(own[i], "tidy") {
				w.goes(when+": "+what+" of the task of "+who, a, who, "")
			}
		}
	}
	ownWork("without a pace")
	for id, workflow := range map[string]string{"sto_0": "small", common: "tidy"} {
		for what, a := range workOf(id, workflow) {
			w.goes(what+" of "+id, a, "", "m1: "+nothingNew+"; m2: "+nothingNew)
		}
	}

	known := w.role.known()
	away := slices.Clone(known)
	away[1].Serves = false
	w.role.know(away)
	for what, a := range workOf(own[1], "tidy") {
		who, why, _ := w.assign(t.Context(), a)
		if who != "" || !strings.Contains(why, "m1: it is the task of ") || strings.Contains(why, nothingNew) {
			t.Errorf("while its machine is away %s of its task goes to %q: %s", what, who, why)
		}
	}

	w.parallel("[machine]\n", "[machine]\n[parallel]\n")
	joins("attic", "barn")
	w.readyItems(2)
	w.allSent()
	w.begin("sto_1", "host 3")
	w.begin("sto_2", "host 3")
	w.pace()
	story := workOf("sto_0", "small")["a step"]
	w.goes("a story while the others are full", story, "", "the factory works on 2 of 2 items")
	ownWork("while the others are full")
	w.sets("", "parallel.limit=2")
	w.pace()
	for _, id := range own {
		w.goes("a task at the hard limit", workOf(id, "tidy")["a step"], "", "the factory works on 2 of 2 items")
	}
}

func TestAMachineShortOfMemoryAndFullStillStartsItsOwnScheduledTask(t *testing.T) {
	proc(t)
	w := newSmall(t)
	flow := strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n"
	flow += "[schedules.common]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\non = \"factory\"\n"
	w.put(map[string]string{"workflows/tidy.toml": flow, machinesFile: "max_stories = 1\n"})
	w.parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 2\n")
	w.readyItems(3)
	joins := func(this, other *cloud.Load) {
		t.Helper()
		w.gauge.last = this
		w.joinedBy(map[string]offer{"attic": {Items: 1, Full: "its places are taken", Load: other}})
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: w.role.known()}
		}))
	}
	calm := func() *cloud.Load { return &cloud.Load{Number: 1, Most: 1} }
	short := func() *cloud.Load {
		l := calm()
		l.Short = &cloud.Shortage{Measure: freeMemory, Why: "it is so"}
		return l
	}
	joins(calm(), calm())
	starts := func(schedule string) []string {
		t.Helper()
		ids, err := w.StartSchedule(schedule, "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
		must(t, err)
		return ids
	}
	own, common := starts("tidy"), starts("common")[0]
	w.allSent()
	w.begin("sto_1", "host 1")
	w.begin("sto_2", "host 2")
	w.pace()
	placed := []string{"a step", "a gate"}
	for _, id := range own {
		for _, what := range placed {
			w.goes(what+" of a task while no memory is short", workOf(id, "tidy")[what], "", "the factory works on 2 of 2 items")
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
	must(t, w.Book.Revise(own[1], engine.Revision{ID: "made"}, satelle))
	w.pushes(own[1], "made")
	w.allSent()
	states := []func() *cloud.Load{held("swap"), held("memory disk /tmp"), short}
	for _, state := range states {
		joins(state(), state())
		w.allSent()
		for i, who := range []string{"host 1", "host 2"} {
			for what, a := range workOf(own[i], "tidy") {
				w.goes(what+" of the task of "+who, a, who, "")
			}
		}
	}
	for what, a := range workOf(common, "tidy") {
		w.goes(what+" of a task of the factory", a, "", "m1: it is short of memory: it is so; m2: it is short of memory: it is so")
	}

	p := &places{}
	must(t, p.joins([]string{w.Root, "other"}, time.Now()))
	must(t, p.says("other", func() atHand { return atHand{busy: []string{"one"}, own: 1, most: 1} }, time.Now()))
	_, err := p.begins("other", "one", time.Now(), func() (bool, error) { return true, nil })
	must(t, err)
	w.lentBy(p)
	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	var begun map[string]string
	given := sh.loop.Starts
	sh.loop.Goes = nil
	sh.loop.Starts = func(a engine.Action, who string, _ func() (bool, error)) (bool, error) {
		_, err := given(a, who, func() (bool, error) {
			begun[a.Item] = who
			return false, nil
		})
		return false, err
	}
	for _, state := range states {
		begun = map[string]string{}
		joins(state(), state())
		w.allSent()
		must(t, sh.loop.Settle(t.Context()))
		if want := map[string]string{own[0]: "host 1", own[1]: "host 2"}; !maps.Equal(begun, want) {
			t.Errorf("behind a story that waits, with the shared places taken, %v begin, and not %v: %+v", begun, want, state())
		}
		if why, got := w.getsPlace(t.Context(), workOf(own[0], "tidy")["a step"]); !got {
			t.Errorf("handed over by another prime the task does not begin: %s", why)
		}
	}

	a := workOf(own[0], "tidy")["a step"]
	h := w.enter(a, cloud.Lease{})
	defer w.countsBeside(t.Context(), h, a)()
	p.crests.rises(3)
	if most := p.crests.most(h); most != 0 {
		t.Errorf("a limit of the task, which has no place, would count as beside %d places", most)
	}
}

func TestAScheduledTaskWaitsForAPlaceWhileAStoryRuns(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.tidying(1, engine.OnFactory)
		a := fl.hosts[0]
		a.raise("sto_1")
		a.until("the story runs", a.started("sto_1"))
		id := a.begins("tidy", "")[0]
		a.lists(id, func(s Status) []Line { return s.Places }, "works on 1 of 1 items")
		if who := a.startedBy(id); len(who) != 0 {
			t.Errorf("without a place it was started by %v", who)
		}
		write(t, filepath.Join(fl.stage, "open-sto_1"), "")
		a.until("both end", func() bool { return a.ended("sto_1") && a.ended(id) })
		if lapsed := a.did("sto_1", engine.OpLapsed); len(lapsed) != 0 || strings.Count(read(t, fl.stage, "sto_1"), "start") != 1 {
			t.Errorf("the story was disturbed: %+v", lapsed)
		}
		finished := false
		for _, e := range a.events0() {
			finished = finished || e.Subject == "sto_1" && e.Operation == engine.OpFinished
			if e.Subject == id && e.Operation == engine.OpStarted && !finished {
				t.Error("the task began while the story ran")
			}
		}
	})
}

func TestAPrimeThatIsCutOffBeginsNoRunThatTheServerDoesNotKnow(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.tidying(2, engine.OnFactory)
		a, b := fl.hosts[0], fl.hosts[1]
		a.until("everything is sent", func() bool { j, err := a.Joined(); return err == nil && j.Unsent == 0 })
		a.cut.Store(true)
		lost := a.begins("tidy", "")[0]
		a.until("the run waits for the server", func() bool {
			o, ok := a.obstacleOf(lost)
			return ok && strings.Contains(o.why, "the server does not hold yet that "+lost+" was made")
		})
		a.role.set(false, true, 1, time.Now())
		s.memory.LeadEnds(func(now, _ time.Time) time.Time { return now.Add(-time.Minute) })
		b.says("this machine is prime under number")
		made := b.begins("tidy", "")[0]
		b.until("the next prime does the run", func() bool { return b.ended(made) })
		a.cut.Store(false)
		a.until("the earlier prime has the ledger of the next", func() bool {
			_, err := a.item(lost)
			return err != nil && a.ended(made)
		})
		if ran := read(t, fl.stage, "tidied"); ran != made+"\n" {
			t.Errorf("the task ran for %q, and not once for %s", ran, made)
		}
	})
}

func TestATaskOfAScheduleTakesTheAnswerOfItsAgentWithoutAVerdict(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{engine.FoundWork, engine.FoundNothing} {
		for name, takenOver := range map[string]bool{"": false, " after the next program took over": true} {
			t.Run(answer+name, func(t *testing.T) {
				t.Parallel()
				virtually(t, func(t *testing.T) {
					look := strings.Replace(works, `"small"`, `"look"`, 1) + "[schedules.look]\nworkflow = \"look\"\nevery = \"24h\"\non = \"factory\"\nrepository = \"child\"\n"
					m := alone(t, agentWork("workflows/look.toml", look, "skills/do.md", "Do it.\n\nomits verdict\ngives-first \"answer\":\""+answer+"\"\n"))
					id := m.begins("look", "")[0]
					goOn := m.paused(id)
					m.serveNext(takes)
					m.atWork(id)
					if takenOver {
						m.handsOver()
						m.serveNext(takes)
					}
					goOn()
					m.once(id)
					it, err := m.item(id)
					must(t, err)
					nothing := answer == engine.FoundNothing
					step := "last"
					if nothing {
						step = "first"
					}
					if it.Step != step || it.Run.Failed() || it.Run.Nothing() != nothing || nothing && it.Run.Reason != "first is done" {
						t.Errorf("it ended at %s: %+v", it.Step, it.Run)
					}
					var ends []engine.Report
					for _, e := range m.events0() {
						if e.Subject == id && e.Operation == engine.OpFinished {
							var r engine.Report
							must(t, json.Unmarshal([]byte(e.Evidence), &r))
							ends = append(ends, r)
						}
					}
					if len(ends) != 1 || ends[0].Verdict != engine.Passed || ends[0].Answer != answer || ends[0].Reason != "first is done" {
						t.Errorf("the ledger holds %+v", ends)
					}
				})
			})
		}
	}
}
