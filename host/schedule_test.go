package host

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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
	s := newSite(t, cloudtest.Migrated(t))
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
}

func TestAScheduledTaskWaitsForAPlaceWhileAStoryRuns(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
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
}

func TestAPrimeThatIsCutOffBeginsNoRunThatTheServerDoesNotKnow(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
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
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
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
}

func TestATaskOfAScheduleTakesTheAnswerOfItsAgentWithoutAVerdict(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{engine.FoundWork, engine.FoundNothing} {
		for name, takenOver := range map[string]bool{"": false, " after the next program took over": true} {
			t.Run(answer+name, func(t *testing.T) {
				t.Parallel()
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
		}
	}
}
