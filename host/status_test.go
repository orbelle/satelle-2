package host

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const placesFlow = `name = "small"
start = "first"

[steps.first]
command = "small"
pass = "second"

[steps.second]
command = "small"
pass = "ready"

[steps.ready]
queue = "train"
pass = "last"
fail = "second"

[steps.last]
end = true

[queues.train]
workflow = "train"
start = "auto"
min = 1

[workflows]
default = "small"
`

func (w *trial) carry(id string, kinds ...engine.Kind) {
	w.t.Helper()
	for _, kind := range kinds {
		due, err := w.Book.Due()
		must(w.t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool {
			return a.Kind == kind && (a.Item == id || a.Kind == engine.KindTask)
		})
		if i < 0 {
			w.t.Fatalf("no %s is due for %s: %+v", kind, id, due)
		}
		a := due[i]
		if kind == engine.KindTask {
			a.Item = id
		}
		must(w.t, w.Book.Do(a, satelle, worker))
		if kind == engine.KindCommand {
			must(w.t, w.Book.Finish(a.Answer(engine.Passed, ""), satelle))
		}
	}
}

func TestStatusListsWhatWaitsForAPlaceInItsOrder(t *testing.T) {
	w := withAgents(t)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	write(t, filepath.Join(flows, "small.toml"), placesFlow)
	write(t, filepath.Join(flows, "train.toml"), "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n")
	write(t, filepath.Join(flows, "written.toml"), "name = \"written\"\nstart = \"draft\"\n[steps.draft]\nagent = \"writer\"\nskill = \"write-article\"\npass = \"out\"\n[steps.out]\nend = true\n")
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Places")
	w.apply()
	for _, id := range []string{"sto_new", "sto_begun", "sto_carried", "sto_moving"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	for _, id := range []string{"sto_writing", "sto_limited"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "written"}, ann))
	}
	command, move := engine.KindCommand, engine.KindMove
	w.carry("sto_begun", command, move)
	w.carry("sto_carried", command, move, command, move)
	w.carry("tsk_1", engine.KindTask)
	w.carry("sto_moving", command)
	w.carry("sto_writing", engine.KindAgent)
	w.count("sto_other", 1)
	s, err := w.Status(t.Context())
	must(t, err)
	full := "this machine works on 2 of 2 items"
	want := []Line{{Item: "tsk_1", Step: "merge", What: full}, {Item: "sto_begun", Title: "sto_begun", Step: "second", What: full}, {Item: "sto_new", Title: "sto_new", Step: "first", What: full}}
	if !slices.Equal(s.Places, want) {
		t.Errorf("what waits for a place is\n%+v\nand not\n%+v", s.Places, want)
	}
	for id, what := range map[string]string{"sto_limited": "agent writer has 1 of 1 sessions open", "sto_moving": "is due, and serve is not running"} {
		if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && l.What == what }) {
			t.Errorf("%s does not wait with %q: %+v", id, what, s.Waits)
		}
	}
}

func TestStatusNamesTheRoleThatNoMachineThereCanRun(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	name, err := os.Hostname()
	must(t, err)
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	w.put(map[string]string{
		machinesFile:           fmt.Sprintf("max_stories = 2\n[machines.%q]\ncan_run = [\"worker\"]\n", name),
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ngates = [\"one\"]\n" + last,
		"workflows/built.toml": "name = \"built\"\nstart = \"first\"\n[steps.first]\ngates = [\"two\"]\n" + last,
		"workflows/asked.toml": "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\n" + last,
		"workflows/plain.toml": "name = \"plain\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\n" + last,
		"workflows/rules.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"built\"]\ntester = [\"small\", \"asked\"]\nworker = [\"plain\"]\n[gates.one]\ncommand = \"small\"\n[gates.two]\ncommand = \"small\"\n" +
			"[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule})
	for id, workflow := range map[string]string{"sto_one": "small", "sto_two": "built", "sto_asked": "asked", "sto_plain": "plain"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
		_, err := w.made(t.Context(), id)
		must(t, err)
		w.recorded(id)
	}
	ask := w.begin("sto_asked", worker)
	must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
	says := func(when string, want map[string][]string) (s Status) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		got := map[string][]string{}
		for _, l := range s.Waits {
			got[l.Item] = append(got[l.Item], l.What)
		}
		for id, want := range want {
			if !slices.Equal(got[id], want) {
				t.Errorf("%s: status says of %s %q, and not %q", when, id, got[id], want)
			}
		}
		return s
	}
	const tester, builder = "waits for a machine that can run tester: ", "waits for a machine that can run builder: "
	const outside = "gate asked waits for an answer from outside"
	nobodyCan := map[string][]string{"sto_one": {tester + "gate one"}, "sto_two": {builder + "gate two"}, "sto_asked": {outside + ", and nobody looks for it: " + tester + "gate asked"}, "sto_plain": {"is due, and serve is not running"}}
	if s := says("a machine alone", nobodyCan); s.CanRun == nil || !slices.Equal(s.CanRun.Roles, []string{"worker"}) {
		t.Errorf("a machine alone can run %+v", s.CanRun)
	}
	w.sets(name, "max_stories=0")
	says("a machine alone that takes nothing new", map[string][]string{"sto_one": {tester + "gate one; " + nothingNew}, "sto_two": {builder + "gate two; " + nothingNew},
		"sto_asked": {outside + ", and nobody looks for it: " + tester + "gate asked; " + nothingNew}, "sto_plain": {nothingNew}})
	w.sets(name, "max_stories=")
	among := func(prime bool, roles ...string) {
		t.Helper()
		why := map[string]string{"sto_one": "no place", "sto_two": "no place", "sto_asked": "no place", "sto_plain": "no place"}
		waits, err := offers.Write(offer{Items: 1, Waits: why, CanRun: []string{engine.Orchestrator}})
		must(t, err)
		can, err := offers.Write(offer{Items: 1, CanRun: roles})
		must(t, err)
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: name, This: true}, {ID: 2, Machine: "prime", Prime: prime, Serves: true, Offer: waits}, {ID: 3, Machine: "box", Serves: true, Offer: can}}}
		}))
	}
	nobodyCan["sto_plain"] = []string{"no place"}
	among(true, "worker")
	if s := says("one that stands by", nobodyCan); !slices.Equal(s.Joined.CanRun[1].Roles, []string{"worker"}) || !slices.Equal(s.Joined.CanRun[2].Roles, []string{"lead"}) {
		t.Errorf("the machines can run %+v", s.Joined.CanRun)
	}
	w.sets("box", "max_stories=0")
	says("beside one that takes nothing new", map[string][]string{"sto_one": {tester + "gate one; m3: " + nothingNew}, "sto_two": {builder + "gate two; m3: " + nothingNew},
		"sto_asked": {outside + ", and nobody looks for it: " + tester + "gate asked; m3: " + nothingNew}, "sto_plain": {"no place"}})
	w.sets("box", "max_stories=")
	among(true, "tester", "testr")
	const nobodyWorks = "waits for a machine that can run worker: the work of the step"
	nobodyCan["sto_plain"] = []string{nobodyWorks}
	if s := says("beside a machine with a role that is not listed", nobodyCan); !slices.Equal(s.Joined.CanRun[3].Unknown, []string{"testr"}) {
		t.Errorf("the machines can run %+v", s.Joined.CanRun)
	}
	among(true, "tester")
	says("with a machine that has one of the roles", map[string][]string{"sto_one": {"no place"}, "sto_two": {builder + "gate two"}, "sto_asked": {outside + ", and nobody looks for it: no place"}, "sto_plain": {nobodyWorks}})
	serves, err := w.lock()
	must(t, err)
	says("while this machine serves too", map[string][]string{"sto_plain": {"no place"}})
	must(t, serves.Close())
	among(true)
	says("with a machine that can run every role", map[string][]string{"sto_one": {"no place"}, "sto_two": {"no place"}, "sto_plain": {"no place"}})
	among(false, "worker")
	const unled = "is due, and no machine leads now"
	says("with no machine in the lead", map[string][]string{"sto_one": {unled}, "sto_two": {unled}, "sto_plain": {unled}})
}

func TestStatusNamesEachMachineThatStillSaidOrchestratorAtItsStart(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule, machinesFile: "max_stories = 9\n[machines.filed]\ncan_run = [\"worker\"]\n"})
	words := map[string]bool{"orchestrator": true, "lead": false}
	for word, want := range words {
		w.begun.CanRun = []string{word}
		s, err := w.Status(t.Context())
		must(t, err)
		if s.CanRun == nil || s.CanRun.Renamed != want {
			t.Errorf("of a machine alone that said %s status has %+v", word, s.CanRun)
		}
	}
	for word, want := range words {
		w.begun.CanRun = []string{word}
		hosts := []cloud.Host{{ID: 1, Machine: "nut", This: true}}
		for i, name := range []string{"box", "filed", "worker"} {
			said := []string{word}
			if name == "worker" {
				said = []string{name}
			}
			text, err := offers.Write(offer{Items: 1, CanRun: said})
			must(t, err)
			hosts = append(hosts, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
		}
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
		s, err := w.Status(t.Context())
		must(t, err)
		for id, want := range map[int64]bool{1: want, 2: want, 3: want, 4: false} {
			if got := s.Joined.CanRun[id].Renamed; got != want {
				t.Errorf("where the start says %s, status names %s as one that said orchestrator: %v", word, hosts[id-1].Machine, got)
			}
		}
		if roles := s.Joined.CanRun[3].Roles; !slices.Equal(roles, []string{"worker"}) {
			t.Errorf("the machine with roles in the file can run %q", roles)
		}
	}
}

func TestStatusNamesTheRolesThatHaveTheWorkflowOfWaitingWork(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	const table = "[can_run.roles]\norchestrator = []\njudge = [\"tidy\"]\nprover = [{ gate = \"proof\" }]\nscribe = [\"small\", \"asked\", \"gated\", \"proven\", \"tidy\"]\nsmith = [\"small\", \"asked\", \"gated\", \"proven\"%s]\ntester = [{ gate = \"proof\" }]\n[gates.proof]\ncommand = \"small\"\n[gates.one]\ncommand = \"small\"\n[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule
	w.put(map[string]string{
		machinesFile:            "max_stories = 9\n",
		"workflows/gated.toml":  "name = \"gated\"\nstart = \"first\"\n[steps.first]\ngates = [\"one\"]\n" + last,
		"workflows/proven.toml": "name = \"proven\"\nstart = \"first\"\n[steps.first]\ngates = [\"proof\"]\n" + last,
		"workflows/asked.toml":  "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\n" + last,
		"workflows/left.toml":   "name = \"left\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\n" + last,
		"workflows/tidy.toml":   strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
		"workflows/rules.toml":  fmt.Sprintf(table, ", \"left\"")})
	raised := func(id, workflow string) {
		t.Helper()
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
		_, err := w.made(t.Context(), id)
		must(t, err)
		w.recorded(id)
	}
	raised("sto_left", "left")
	must(t, os.Remove(filepath.Join(w.Root, folder, "workflows", "left.toml")))
	w.put(map[string]string{"workflows/rules.toml": fmt.Sprintf(table, "")})
	raised("sto_step", "small")
	raised("sto_gate", "gated")
	raised("sto_asked", "asked")
	raised("sto_proof", "proven")
	must(t, w.Book.Create("sto_bare", engine.Created{Title: "no repository", Workflow: "small"}, ann))
	ask := w.begin("sto_asked", worker)
	must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))

	says := func(when, schedule string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		const both = "waits for a machine that can run scribe or smith: "
		want := map[string]string{"sto_step": both + "the work of the step", "sto_gate": both + "gate one",
			"sto_proof": "waits for a machine that can run prover or tester: gate proof",
			"sto_asked": "gate asked waits for an answer from outside, and nobody looks for it: " + both + "gate asked",
			"sto_left":  "waits for a machine without roles, because no role lists workflow left: the work of the step"}
		for _, l := range s.Waits {
			if what, of := want[l.Item]; of && l.What != what {
				t.Errorf("%s: status says of %s %q, and not %q", when, l.Item, l.What, what)
			} else if !of && strings.Contains(l.What, "waits for a machine") {
				t.Errorf("%s: work that stays on the prime %s", when, l.What)
			}
			delete(want, l.Item)
		}
		if len(want) != 0 {
			t.Errorf("%s: status does not list %v", when, want)
		}
		if len(s.Schedules) != 1 || s.Schedules[0].Waits != schedule {
			t.Errorf("%s: the schedule is %+v, and does not wait with %q", when, s.Schedules, schedule)
		}
	}
	const waits = "waits for a machine that can run judge or scribe"
	w.starts(begun{CanRun: []string{engine.Orchestrator}})
	says("a machine alone", waits)

	among := func(others ...cloud.Host) {
		t.Helper()
		prime, err := offers.Write(offer{Items: 9, CanRun: []string{engine.Orchestrator}})
		must(t, err)
		hosts := append([]cloud.Host{{ID: 1, Machine: hostname(), This: true, Does: staff.Watch}, {ID: 2, Machine: "prime", Prime: true, Serves: true, Offer: prime}}, others...)
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
	}
	judge, err := offers.Write(offer{Items: 9, CanRun: []string{"judge"}})
	must(t, err)
	among()
	says("beside a machine that lacks the role", waits)
	among(cloud.Host{ID: 3, Machine: "box", Serves: true, Offer: judge})
	says("with a machine that has the role of the schedule", "")
	by := engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	ids, err := w.Book.StartSchedule("tidy", "host 3", []string{"host 3"}, func() (string, error) { return "tsk_1", nil }, by)
	must(t, err)
	work := w.begin(ids[0], "host 3")
	must(t, w.Book.Finish(work.Answer(engine.Passed, ""), satelle))
	for w.runOf(ids[0]).Ended.IsZero() {
		w.begin(ids[0], worker)
	}
	among(cloud.Host{ID: 3, Machine: "box", Gone: true, Offer: judge})
	says("when the machine with the role is gone", waits)
	must(t, w.setJoined(func(j *joined) *joined {
		j.Hosts = []cloud.Host{{ID: 1, Machine: hostname(), This: true, Does: staff.Watch}, {ID: 2, Machine: "prime", Prime: true, Serves: true, Does: staff.Own}}
		return j
	}))
	s, err := w.Status(t.Context())
	must(t, err)
	if len(s.Schedules) != 1 || s.Schedules[0].Machine != "" || s.Schedules[0].Waits != waits {
		t.Errorf("without a machine that takes any work the schedule is %+v", s.Schedules)
	}
}

func TestStatusHasTheMaxStoriesOfEveryMachineAndTheNumberInForce(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	name, err := os.Hostname()
	must(t, err)
	w.put(map[string]string{machinesFile: "[machines.attic]\nheavy_gates = 2\nmax_stories = 4\n[machines.work]\nmax_stories = 6\n"})
	s, err := w.Status(t.Context())
	must(t, err)
	if s.Stories == nil || *s.Stories != (Stories{Max: -1}) {
		t.Errorf("a machine alone that does not serve has %+v", s.Stories)
	}
	if s.HeavyGates != 0 {
		t.Errorf("a machine alone without a number runs %d heavy gates at once", s.HeavyGates)
	}
	w.sets("", "heavy_gates=3")
	s, err = w.Status(t.Context())
	must(t, err)
	if s.HeavyGates != 3 {
		t.Errorf("a machine alone runs %d heavy gates at once, and not 3", s.HeavyGates)
	}
	w.sets("", "heavy_gates=")
	offers := func(n int) offertest.Received {
		text, err := offers.Write(offer{Items: n, Load: &cloud.Load{Number: n, Most: n}})
		must(t, err)
		return text
	}
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: name, This: true, Prime: true},
			{ID: 2, Machine: "attic", Serves: true, Offer: offers(3)}, {ID: 3, Machine: "work", Serves: true, Offer: offers(5)}, {ID: 4, Machine: "bare", Offer: offers(2)}, {ID: 5, Machine: "desk", Serves: true, Offer: offers(2)},
			{ID: 6, Machine: "box", Serves: true, Offer: offertest.Of(`{"items":2,"max_stories":3}`)}}}
	}))
	w.sets("work", "max_stories=-1")
	w.sets("desk", "max_stories=2")
	s, err = w.Status(t.Context())
	must(t, err)
	if want := map[int64]Stories{1: {Max: -1}, 2: {Max: 4, Now: 3}, 3: {Max: -1, UpTo: 6, Now: 5}, 4: {Max: -1}, 5: {Max: 2, Now: 2}, 6: {Max: 3, Now: 2}}; !maps.Equal(s.Joined.Stories, want) {
		t.Errorf("the machines take %v, and not %v", s.Joined.Stories, want)
	}
	if want := map[int64]int{2: 2}; !maps.Equal(s.Joined.HeavyGates, want) {
		t.Errorf("the machines run %v heavy gates at once, and not %v", s.Joined.HeavyGates, want)
	}
	w.sets("box", "max_stories=-1")
	s, err = w.Status(t.Context())
	must(t, err)
	if !slices.ContainsFunc(s.Settings, func(s Setting) bool { return s.Machine == "box" && s.Value == "-1" }) {
		t.Errorf("a setting that differs from what the machine said is not among %+v", s.Settings)
	}
	w.sets("desk", "max_stories=0")
	s, err = w.Status(t.Context())
	must(t, err)
	if got := s.Joined.Stories[5]; got != (Stories{}) {
		t.Errorf("a machine that takes nothing new has %+v", got)
	}
}

func TestAMachineAloneThatTakesNothingNewSaysSoOfEachItemThatWaits(t *testing.T) {
	t.Parallel()
	w := withAgents(t)
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	w.put(map[string]string{
		"workflows/written.toml": "name = \"written\"\nstart = \"first\"\n[steps.first]\nagent = \"writer\"\nskill = \"write-article\"\n" + last,
		"workflows/asked.toml":   "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\n" + last,
		"workflows/tidy.toml":    strings.Replace(tidy, "command = \"tidy\"", "command = \"small\"", 1) + "on = \"machine\"\n",
		"workflows/rules.toml":   "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule})
	for id, workflow := range map[string]string{"sto_command": "small", "sto_agent": "written", "sto_asked": "asked"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
		_, err := w.made(t.Context(), id)
		must(t, err)
		w.recorded(id)
	}
	ask := w.begin("sto_asked", worker)
	must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
	limit := engine.Limit{Account: engine.Account{Agent: "writer", Program: "claude", Model: "writer-model"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
	says := func(when string, want map[string]string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		for id, what := range want {
			if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && strings.HasPrefix(l.What, what) }) {
				t.Errorf("%s %s does not wait with %q: %+v", when, id, what, s.Waits)
			}
		}
	}
	tasks, err := w.StartSchedule("tidy", "", engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	_, err = w.made(t.Context(), tasks[0])
	must(t, err)
	w.recorded(tasks[0])
	w.sets(hostname(), "max_stories=0")
	says("with nothing new", map[string]string{tasks[0]: "is due, and serve is not running", "sto_command": nothingNew, "sto_agent": nothingNew, "sto_asked": "gate asked waits for an answer from outside, and nobody looks for it: " + nothingNew})
	w.sets(hostname(), "max_stories=")
	says("given work again", map[string]string{"sto_command": "is due, and serve is not running", "sto_agent": "agent writer is at its limit until "})
}

func TestStatusHasTheTypeOfEveryMachine(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{machinesFile: "max_stories = 2\n[machines.attic]\nmachine_type = \"dedicated\"\n[machines.work]\nmachine_type = \"off\"\n"})
	alone := func(want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if s.Type != want {
			t.Errorf("a machine alone is %q, and not %q", s.Type, want)
		}
	}
	alone(engine.Balanced)
	w.begun.Type = engine.Dedicated
	alone(engine.Server)
	w.sets("", "machine_type=balanced")
	alone(engine.Balanced)
	w.sets("", "machine_type=")
	said := offertest.Of(`{"items":2,"type":"dedicated"}`)
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: hostname(), This: true, Prime: true},
			{ID: 2, Machine: "attic", Serves: true, Offer: offertest.Of(`{"items":2}`)}, {ID: 3, Machine: "work", Serves: true, Offer: said},
			{ID: 4, Machine: "box", Serves: true, Offer: said}, {ID: 5, Machine: "desk", Serves: true, Offer: said}, {ID: 6, Machine: "old", Serves: true, Offer: offertest.Of(`{"items":2}`)}}}
	}))
	w.sets("desk", "machine_type=balanced")
	s, err := w.Status(t.Context())
	must(t, err)
	if want := map[int64]string{1: engine.Server, 2: engine.Server, 3: engine.Balanced, 4: engine.Server, 5: engine.Balanced, 6: engine.Balanced}; !maps.Equal(s.Joined.Types, want) {
		t.Errorf("the machines are %v, and not %v", s.Joined.Types, want)
	}
}

func TestStatusHasTheTagsOfEveryMachineThatHasSome(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(nil)
	alone := func(want ...string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if !slices.Equal(s.Tags, want) {
			t.Errorf("a machine alone has the tags %q, and not %q", s.Tags, want)
		}
	}
	alone()
	w.begun.Tags = []string{"a", "b"}
	alone("a", "b")
	w.sets(hostname(), "machine_tags=c")
	alone("c")
	said := offertest.Of(`{"items":2,"tags":["machine:container","a"]}`)
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: hostname(), This: true, Prime: true},
			{ID: 2, Machine: "attic", Serves: true, Offer: said}, {ID: 3, Machine: "work", Serves: true, Offer: said}, {ID: 4, Machine: "old", Serves: true, Offer: offertest.Of(`{"items":2}`)}}}
	}))
	w.sets("work", "machine_tags=d")
	s, err := w.Status(t.Context())
	must(t, err)
	if want := map[int64][]string{1: {"c"}, 2: {"machine:container", "a"}, 3: {"d"}}; !maps.EqualFunc(s.Joined.Tags, want, slices.Equal) {
		t.Errorf("the machines have the tags %v, and not %v", s.Joined.Tags, want)
	}
}

func TestOnlyACommitThatChangesTheSubstrateAndIsAheadIsNewer(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	newer := func(when, want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if s.Newer != want {
			t.Errorf("%s: the newer commit is %q, not %q", when, s.Newer, want)
		}
	}
	commit := func(message string) string {
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", message)
		return git(t, w.Root, "rev-parse", "HEAD")
	}
	newer("just applied", "")
	write(t, filepath.Join(w.Root, "notes.txt"), "a note\n")
	commit("Outside the substrate")
	newer("a commit outside .satelle", "")
	w.edit(machinesFile, "max_stories = 2", "max_stories = 3")
	newer("a change that is not committed", "")
	head := commit("More items")
	newer("a commit to .satelle", head)
	w.apply()
	newer("applied again", "")
	git(t, w.Root, "checkout", "--quiet", "HEAD~1")
	newer("a checkout that is behind", "")
}

func TestStatusReadsTheLoadThatServeLeft(t *testing.T) {
	w := newTrial(t)
	proc(t)
	w.apply()
	held, err := w.lock()
	must(t, err)
	for i := range 2 {
		stat(t, 40*i, 60*i)
		must(t, w.measure(t.Context(), time.Now().Add(time.Duration(i)*measuring)))
	}
	look := func() Status {
		t.Helper()
		f, err := Look(t.Context(), w.Root, t.TempDir())
		must(t, err)
		defer f.Close()
		s, err := f.Status(t.Context())
		must(t, err)
		return s
	}
	if m := look().Machine; m == nil || m.Number != 2 || m.Most != 2 || m.Measures[0].Value != 40 {
		t.Errorf("another process reads %+v", m)
	}
	must(t, held.Close())
	if m := look().Machine; m != nil {
		t.Errorf("serve is stopped, and status shows %+v", m)
	}
}

func TestStatusDropsTheReasonOfAnEarlierStep(t *testing.T) {
	t.Parallel()
	w := newStepped(t, strings.Replace(manySteps, "to = \"plan\"\n", "to = \"plan\"\ngates = [\"review\"]\n", 1))
	w.story("sto_1", "child")
	w.recorded("sto_1")
	w.checkPasses()
	must(t, w.noteCheck())
	held, err := w.lock()
	must(t, err)
	defer held.Close()
	says := func(want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if len(s.Waits) != 1 || s.Waits[0].What != want {
			t.Errorf("status says %+v and not %q", s.Waits, want)
		}
	}
	w.begin("sto_1", worker)
	must(t, w.Book.Lapse("sto_1", worker, "the remote does not answer", satelle))
	says("the remote does not answer")
	must(t, w.Book.Move("sto_1", "plan", "", "go on", ann))
	due, err := w.Book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Gate != "" })
	if i < 0 {
		t.Fatalf("no gate judges the move: %+v", due)
	}
	must(t, w.Book.Do(due[i], satelle, worker))
	if why, err := w.lapsed("sto_1"); err != nil || why != "the remote does not answer" {
		t.Errorf("while a gate judges a move, the reason is %q, %v", why, err)
	}
	must(t, w.Book.Finish(due[i].Answer(engine.Passed, ""), satelle))
	w.begin("sto_1", w.me())
	says("the step names it")
}

func TestStatusSaysThatTheAppliedWorkflowsLackTheStepOfAStory(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	flow := func(name, first, aside string) {
		write(t, filepath.Join(flows, name+".toml"), "name = \""+name+"\"\nstart = \""+first+"\"\n[steps."+first+"]\ncommand = \"small\"\npass = \"last\"\n[steps."+aside+"]\npark = true\n[steps.last]\nend = true\n"+
			"[[route]]\nfrom = [\""+first+"\"]\nto = \""+aside+"\"\n[[route]]\nfrom = [\""+aside+"\"]\nto = \"@prior\"\n")
	}
	flow("changed", "first", "aside")
	flow("kept", "first", "aside")
	write(t, filepath.Join(flows, "rules.toml"), "[workflows]\ndefault = \"changed\"\n")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Two workflows")
	w.allows("first", "")
	source, err := w.source()
	must(t, err)
	for id, workflow := range map[string]string{"sto_gone": "changed", "sto_parked": "changed", "sto_there": "kept"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
	}
	must(t, w.Book.Move("sto_parked", "aside", "", "stop", ann))
	beside := w.beside(func() {})
	tried := w.tried(beside)
	flow("changed", "begin", "shelf")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Rename the steps")
	w.apply()
	s, err := w.Status(t.Context())
	must(t, err)
	got := map[string]string{}
	for _, l := range s.Others {
		got[l.Item] = l.What
	}
	want := map[string]string{
		"sto_gone":   "on commit " + source[:12] + ": the applied workflows have no step first of changed to work at",
		"sto_parked": "on commit " + source[:12],
		"sto_there":  "on commit " + source[:12],
		tried:        "trial of commit " + beside[:12],
	}
	if !maps.Equal(got, want) {
		t.Errorf("status says\n%v\nand not\n%v", got, want)
	}
}

func TestStatusNamesWhoRunsAndWhere(t *testing.T) {
	w := withAgents(t)
	name, err := os.Hostname()
	must(t, err)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	write(t, filepath.Join(flows, "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"out\"\n[steps.out]\nend = true\n[workflows]\ndefault = \"small\"\n")
	write(t, filepath.Join(flows, "written.toml"), "name = \"written\"\nstart = \"draft\"\n[steps.draft]\nagent = \"writer\"\nskill = \"write-article\"\npass = \"out\"\n[steps.out]\nend = true\n")
	write(t, filepath.Join(w.Root, folder, machinesFile), fmt.Sprintf("max_stories = 2\n[machines.%q]\nalias = \"desk\"\n", name))
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Names")
	w.apply()
	must(t, w.Book.Create("sto_run", engine.Created{Title: "Run", Repository: "child"}, ann))
	must(t, w.Book.Create("sto_write", engine.Created{Title: "Write", Repository: "child", Workflow: "written"}, ann))
	w.carry("sto_write", engine.KindAgent)
	due, err := w.Book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_run" && a.Kind == engine.KindCommand })
	must(t, w.Book.Do(due[i], satelle, worker))
	says := func(when, at, on string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		got := map[string]string{}
		for _, l := range s.Runs {
			got[l.Item] = l.Who
			if l.Host != on {
				t.Errorf("AC1: %s: programs read the machine %q, and not %q", when, l.Host, on)
			}
		}
		if len(got) != 2 || got["sto_run"] != "small@"+at || got["sto_write"] != "writer@"+at {
			t.Errorf("AC1: %s: what runs is %v at %s", when, got, at)
		}
		if s.Joined != nil && len(s.Joined.Shorts) != len(s.Joined.Hosts) {
			t.Errorf("AC1: %s: the short names are %v", when, s.Joined.Shorts)
		}
		if s.Joined != nil {
			for id, short := range s.Joined.Shorts {
				if strings.Contains(short, "(machine") {
					t.Errorf("AC5: %s: machine %d, whose name no other listed one has, is %q", when, id, short)
				}
			}
		}
	}
	says("with no hub", "desk", "")
	joins := func(hosts ...cloud.Host) {
		t.Helper()
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: hosts} }))
	}
	joins(cloud.Host{ID: 2, Machine: "elsewhere"})
	says("not listed", "desk", "")
	joins(cloud.Host{ID: 2, Machine: "elsewhere", Offer: offertest.Of(`{"short":"desk"}`)})
	says("not listed, with a name that another one has", name, "")
	joins(cloud.Host{ID: 1, Machine: name, Offer: offertest.Of(`{"short":"desk"}`)}, cloud.Host{ID: 2, Machine: "elsewhere"})
	says("not listed, with its full name on another one", name, "")
	joins(cloud.Host{ID: 1, Machine: name}, cloud.Host{ID: 2, Machine: "elsewhere"})
	says("not listed, with its full name on another one that has sent no short name", name, "")
	joins(cloud.Host{ID: 1, Machine: name, This: true, Offer: offertest.Of(`{"short":"desk"}`)}, cloud.Host{ID: 2, Machine: "elsewhere"})
	says("listed", "desk", name+" (host 1)")
	joins(cloud.Host{ID: 53, Machine: name, This: true}, cloud.Host{ID: 2, Machine: "elsewhere"})
	says("listed without an alias", "m53", name+" (host 53)")
}

func TestAnItemThatWaitsLongForACommitNeedsAPersonAndNamesTheMachine(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.edit(configFile, "[machine]\n", "[machine]\n[people]\nann = []\n")
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"one\", \"two\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.one]\ncommand = \"small\"\n[gates.two]\ncommand = \"small\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	})
	now := time.Now()
	var at time.Time
	book, err := engine.Open(w.store, "nut", func() time.Time { return at })
	must(t, err)
	revised := func(string) {}
	ended := func(limited bool, call *engine.Call) func(string) {
		return func(id string) {
			due, err := book.Due()
			must(t, err)
			i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
			if i < 0 {
				t.Fatalf("nothing is due for %s", id)
			}
			must(t, book.Do(due[i], satelle, "host 2"))
			r := due[i].Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: id + "-made"}
			if !limited {
				r.Call = call
				must(t, book.Finish(r, satelle))
				if call == nil {
					return
				}
				var asked uint64
				book.View(func(_ engine.Applied, state engine.State) { asked = state.Items[id].Call.ID })
				must(t, book.Reply(asked, engine.ReplyDone, "", ann))
				return
			}
			r.Verdict, r.Limit = engine.Cannot, &engine.Limit{Until: at}
			must(t, book.Note(engine.OpLimited, id, r, satelle))
		}
	}
	cases := []struct {
		id      string
		waited  time.Duration
		does    func(id string)
		machine string
		there   bool
	}{
		{"sto_revised", 11 * time.Minute, revised, "nut", false},
		{"sto_finished", 11 * time.Minute, ended(false, nil), "m2", false},
		{"sto_limited", 11 * time.Minute, ended(true, nil), "m2", false},
		{"sto_asked", 11 * time.Minute, ended(false, &engine.Call{Kind: engine.CallDo, Title: "Approve it", Reason: "r", Steps: []string{"a"}}), "m2", false},
		{"sto_recent", 9 * time.Minute, revised, "", false},
		{"sto_there", 11 * time.Minute, revised, "", true},
	}
	var missing []string
	for _, c := range cases {
		at = now.Add(-c.waited)
		must(t, book.Create(c.id, engine.Created{Title: c.id, Repository: "child"}, ann))
		must(t, book.Revise(c.id, engine.Revision{ID: c.id + "-first"}, satelle))
		c.does(c.id)
		if !c.there {
			missing = append(missing, c.id)
		}
	}
	must(t, w.Book.Follow())
	said, err := offerText(offer{Items: 1, Missing: missing})
	must(t, err)
	hosts, err := json.Marshal([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true, Offer: said}, {ID: 2, Machine: "attic"}})
	must(t, err)
	write(t, w.runtime("joined.json"), `{"Server":"http://status.invalid","Name":"trial","Sent":1,"Hosts":`+string(hosts)+`}`)
	s, err := w.Status(t.Context())
	must(t, err)
	of := func(lines []Line, id string) []Line {
		return slices.DeleteFunc(slices.Clone(lines), func(l Line) bool { return l.Item != id })
	}
	for _, c := range cases {
		person, waits := of(s.Person, c.id), of(slices.Concat(s.Waits, s.Places), c.id)
		var listed []string
		for _, v := range s.Views {
			for _, e := range v.Entries {
				if e.ID == c.id {
					listed = append(listed, v.Kind)
				}
			}
		}
		if (c.machine != "") != slices.Equal(listed, []string{engine.InActions}) || len(listed) != 1 {
			t.Errorf("%s is listed in %v", c.id, listed)
		}
		if c.machine == "" {
			if len(person) != 0 || len(waits) == 0 {
				t.Errorf("%s needs a person for %+v, and waits for %+v", c.id, person, waits)
			}
			continue
		}
		it, err := w.item(c.id)
		must(t, err)
		commit := it.Revision.ID[:min(12, len(it.Revision.ID))]
		if len(person) != 1 || len(waits) != 0 || !strings.Contains(person[0].What, "commit "+commit+",") || !strings.Contains(person[0].What, ": "+c.machine+" did the work") || !person[0].Since.Equal(it.Since) {
			t.Errorf("%s needs a person for %+v, and waits for %+v", c.id, person, waits)
		}
	}
}

func (w *trial) listedAs(id string) (views []engine.Entry, in []string, lines map[string][]Line) {
	w.t.Helper()
	s, err := w.Status(w.t.Context())
	must(w.t, err)
	for _, v := range s.Views {
		for _, e := range v.Entries {
			if e.ID == id {
				views, in = append(views, e), append(in, v.Kind)
			}
		}
	}
	lines = map[string][]Line{}
	for kind, all := range map[string][]Line{"orchestrator": s.Orchestrator, "person": s.Person, "waits": slices.Concat(s.Waits, s.Places)} {
		for _, l := range all {
			if l.Item == id {
				lines[kind] = append(lines[kind], l)
			}
		}
	}
	return views, in, lines
}

func (w *trial) offeredOf(id string) (all []engine.Offered) {
	w.t.Helper()
	all, err := w.Offers(ann)
	must(w.t, err)
	return slices.DeleteFunc(all, func(o engine.Offered) bool { return o.Item != id })
}

func TestAnItemWhoseFilesTheOrchestratorLacksIsListedForItWithTheMachineThatHasThem(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n",
	})
	now := time.Now()
	var at time.Time
	book, err := engine.Open(w.store, "nut", func() time.Time { return at })
	must(t, err)
	revised := func(id string) string {
		must(t, book.Revise(id, engine.Revision{ID: strings.Repeat("a", 40)}, satelle))
		return strings.Repeat("a", 12)
	}
	does := func(id string) bool {
		due, err := book.Due()
		must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if i < 0 {
			return false
		}
		must(t, book.Do(due[i], satelle, "host 2"))
		if due[i].Kind != engine.KindMove {
			r := due[i].Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: strings.Repeat("b", 40)}
			must(t, book.Finish(r, satelle))
		}
		return true
	}
	finished := func(id string) string {
		if !does(id) || !does(id) {
			t.Fatalf("nothing is due for %s", id)
		}
		return strings.Repeat("b", 12)
	}
	cases := []struct {
		id      string
		waited  time.Duration
		does    func(id string) (revision string)
		machine string
		stands  string
	}{
		{"sto_lacks", 11 * time.Minute, revised, "nut", engine.Orchestrator},
		{"sto_finished", 11 * time.Minute, finished, "host 2", engine.Orchestrator},
		{"sto_recent", 9 * time.Minute, finished, "", engine.StandsNext},
		{"sto_there", 11 * time.Minute, func(id string) string {
			must(t, w.Book.Follow())
			p, err := w.made(t.Context(), id)
			must(t, err)
			write(t, filepath.Join(p.dir, "a.txt"), "x\n")
			made := w.revision(id)
			finished(id)
			must(t, book.Revise(id, made, satelle))
			return ""
		}, "", engine.StandsNext},
		{"sto_held", 11 * time.Minute, func(id string) string {
			must(t, book.Pause(id, "", time.Time{}, "not now", conductor))
			return revised(id)
		}, "", engine.StandsOnHold},
		{"sto_over", 11 * time.Minute, func(id string) string {
			for does(id) {
			}
			return ""
		}, "", ""},
	}
	revisions := map[string]string{}
	for _, c := range cases {
		at = now.Add(-c.waited)
		must(t, book.Create(c.id, engine.Created{Title: c.id}, ann))
		revisions[c.id] = c.does(c.id)
	}
	must(t, w.Book.Follow())
	if it, err := w.item("sto_over"); err != nil || !it.Ended {
		t.Fatal("sto_over has not ended")
	}
	prime, err := json.Marshal([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}, {ID: 2, Machine: "attic"}})
	must(t, err)
	for _, f := range []struct{ name, hosts, second string }{
		{"on its own", "", "machine 2"},
		{"as prime", string(prime), "m2"},
		{"while no machine is prime", `[{"id":1,"machine":"nut","this":true,"serves":true}],"Others":true`, ""},
	} {
		if f.hosts != "" {
			write(t, w.runtime("joined.json"), `{"Server":"http://status.invalid","Name":"trial","Sent":1,"Hosts":`+f.hosts+`}`)
		}
		for _, c := range cases {
			entries, in, lines := w.listedAs(c.id)
			offers := w.offeredOf(c.id)
			if c.machine == "" || strings.HasPrefix(f.name, "while") {
				if len(lines["orchestrator"])+len(offers) != 0 {
					t.Errorf("%s, %s is listed for the orchestrator: %+v %+v", f.name, c.id, lines, offers)
				}
				if c.machine == "" && c.stands != "" && (len(entries) != 1 || entries[0].Stands != c.stands) {
					t.Errorf("%s, %s stands as %+v", f.name, c.id, entries)
				}
				continue
			}
			it, err := w.item(c.id)
			must(t, err)
			if len(lines) != 1 || len(lines["orchestrator"]) != 1 || !slices.Equal(in, []string{engine.InStopped}) || entries[0].Stands != c.stands || entries[0].Asks != engine.Orchestrator {
				t.Errorf("%s, %s is listed in %v as %+v, with %+v", f.name, c.id, in, entries, lines)
				continue
			}
			machine := c.machine
			if machine == "host 2" {
				machine = f.second
			}
			why := "waits for its files at revision " + revisions[c.id] + ", which the lead does not hold: " + machine + " did the last work on them"
			l := lines["orchestrator"][0]
			if l.What != why || !l.Since.Equal(it.Since) {
				t.Errorf("%s, %s waits since %s: %s", f.name, c.id, l.Since, l.What)
			}
			if len(offers) != 1 || offers[0].What != c.id || offers[0].Title != l.What || !offers[0].Since.Equal(it.Since) {
				t.Errorf("%s, what waits for the orchestrator about %s is %+v", f.name, c.id, offers)
			}
		}
	}
}

func TestStatusNamesAStuckTrialWithItsStoryAndAsksNoPerson(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.allows("first", "")
	w.edit(configFile, "[machine]\n", "[machine]\n[people]\nann = []\n")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Name the people")
	w.apply()
	commit := w.beside(func() {})
	byPerson := w.beside(func() {
		write(t, filepath.Join(w.Root, folder, "workflows", "small.toml"), fmt.Sprintf(onlyFirst, "small", "person = \"ann\""))
	})
	must(t, w.Book.Create("sto_1", engine.Created{Title: "The change", Repository: "child"}, ann))
	must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit}, satelle))
	must(t, w.Book.Pause("sto_1", "", time.Time{}, "its trials come first", engine.Actor{Name: ann.Name, Kind: ann.Kind, Roles: []string{engine.Orchestrator}}))
	stayed, asks, missing := w.tried(commit), w.tried(commit), w.tried(commit)
	due, err := w.Book.Due()
	must(t, err)
	a := due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == stayed })]
	must(t, w.Book.Do(a, satelle, worker))
	must(t, w.Book.Finish(a.Answer(engine.Failed, "the script is not there"), satelle))
	w.carry(stayed, engine.KindStay)
	action, err := w.Book.Ask(asks, engine.Call{Kind: engine.CallDo, Title: "Approve it", Reason: "r", Steps: []string{"a"}}, engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	person := w.tried(byPerson)
	w.carry(person, engine.KindPerson)
	past, err := engine.Open(w.store, "nut", func() time.Time { return time.Now().Add(-time.Hour) })
	must(t, err)
	must(t, past.Revise(missing, engine.Revision{ID: "made"}, satelle))
	story := filepath.Join(t.TempDir(), "story.toml")
	write(t, story, "title = \"Try\"\ntext = \"a text\"\n")
	files, _, err := w.NewTrial(t.Context(), story, commit, Caller{Actor: ann})
	must(t, err)
	must(t, past.Follow())
	must(t, past.Revise(files, engine.Revision{ID: "written"}, satelle))
	must(t, w.Book.Follow())
	said, err := offerText(offer{Items: 1, Missing: []string{missing}})
	must(t, err)
	hosts, err := json.Marshal([]cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true, Offer: said}, {ID: 2, Machine: "attic"}})
	must(t, err)
	write(t, w.runtime("joined.json"), `{"Server":"http://status.invalid","Name":"trial","Sent":1,"Hosts":`+string(hosts)+`}`)
	s, err := w.Status(t.Context())
	must(t, err)
	if len(s.Person) != 0 || len(s.Actions) != 0 {
		t.Errorf("a person is asked %+v and %+v", s.Person, s.Actions)
	}
	var says []string
	for _, l := range slices.Concat(s.Runs, s.Waits, s.Orchestrator, s.OnHold) {
		if l.Item == person {
			says = append(says, l.What)
		}
	}
	if want := []string{"the work of the step asks ann"}; !slices.Equal(says, want) || !slices.ContainsFunc(s.Orchestrator, func(l Line) bool { return l.Item == person }) {
		t.Errorf("status says of a trial that asks a person %q, and not %q once, for the orchestrator: %+v", says, want, s.Orchestrator)
	}
	for id, reason := range map[string]string{stayed: "the script is not there", asks: "waits for the orchestrator, action " + fmt.Sprint(action), missing: "waits for commit made, which is not at the git remote", files: "waits for its files at revision written"} {
		if !slices.ContainsFunc(s.Orchestrator, func(l Line) bool {
			return l.Item == "sto_1" && l.Title == "The change" && strings.HasPrefix(l.What, "its trial "+id+" at first cannot go on: ") && strings.Contains(l.What, reason)
		}) {
			t.Errorf("no line of the story says of %s that %s: %+v", id, reason, s.Orchestrator)
		}
		var listed []string
		for _, v := range s.Views {
			for _, e := range v.Entries {
				if e.ID == id {
					listed = append(listed, v.Kind)
					if e.Asks != engine.Orchestrator {
						t.Errorf("%s asks %q", id, e.Asks)
					}
				}
			}
		}
		if !slices.Equal(listed, []string{engine.InStopped}) {
			t.Errorf("%s is listed in %v", id, listed)
		}
	}
	if !slices.ContainsFunc(s.Orchestrator, func(l Line) bool { return l.Item == files }) {
		t.Errorf("the trial that lacks its files is not listed: %+v", s.Orchestrator)
	}
	if !slices.ContainsFunc(s.Orchestrator, func(l Line) bool { return l.Item == asks && l.Do == fmt.Sprintf("action withdraw %d REASON", action) }) {
		t.Errorf("nothing says how the action is ended: %+v", s.Orchestrator)
	}
}

func TestStatusSaysUntilWhenAMachineLeavesWorkToOthers(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{
		machinesFile:           fmt.Sprintf("[machines.%q]\nleaves = { small = \"1h\", asked = \"2h\" }\n", w.fullName()),
		"workflows/asked.toml": strings.NewReplacer("\"small\"\nstart", "\"asked\"\nstart", "command = \"small\"", "gates = [\"asked\"]").Replace(oneStep),
		"workflows/rules.toml": "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule})
	for id, workflow := range map[string]string{"sto_1": "small", "sto_asked": "asked"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, ann))
		_, err := w.made(t.Context(), id)
		must(t, err)
		w.recorded(id)
	}
	w.checkPasses()
	ask := w.begin("sto_asked", worker)
	must(t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
	says := func(until map[string]string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		for id, want := range map[string]string{"sto_1": "it leaves workflow small to other machines ",
			"sto_asked": "gate asked waits for an answer from outside, and nobody looks for it: it leaves workflow asked to other machines "} {
			if want += until[id]; !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && l.What == want }) {
				t.Errorf("status does not say of %s %q: %+v", id, want, s.Waits)
			}
		}
	}
	const ready = ", counted from when its work is ready and no machine works on it"
	says(map[string]string{"sto_1": "for 1h0m0s" + ready, "sto_asked": "for 2h0m0s" + ready})
	due, err := w.Book.Due()
	must(t, err)
	for _, a := range due {
		w.goes("what is due", a, "", "it leaves workflow")
	}
	until := map[string]string{}
	for id, long := range map[string]time.Duration{"sto_1": time.Hour, "sto_asked": 2 * time.Hour} {
		it, err := w.item(id)
		must(t, err)
		until[id] = "until " + it.LeftSince.Add(long).UTC().Format(time.RFC3339)
	}
	says(until)
}

func (m *member) statusOfServer() map[string]any {
	m.t.Helper()
	s, err := client.SignedIn(m.server)
	must(m.t, err)
	answer, err := s.Query(m.t.Context(), "trial", json.RawMessage(`{"version":1,"parts":{"status":{}}}`))
	must(m.t, err)
	var said struct {
		Parts map[string]struct{ Rows []map[string]any }
	}
	must(m.t, json.Unmarshal(answer, &said))
	if len(said.Parts["status"].Rows) != 1 {
		m.t.Fatalf("the server answers %s", answer)
	}
	return said.Parts["status"].Rows[0]
}

func (m *member) statusOfMachine() map[string]any {
	m.t.Helper()
	now, err := m.Status(m.t.Context())
	must(m.t, err)
	data, err := json.Marshal(now)
	must(m.t, err)
	fields, found := map[string]any{}, map[string]any{}
	must(m.t, json.Unmarshal(data, &fields))
	for _, itself := range []string{"Name", "Version", "Serves", "Newer", "Serving", "Change", "Items", "Agents", "Machine", "Stories", "Type", "Tags", "RunMemory", "CanRun", "Offers", "Shared", "Service", "Unread", "Replaced", "Lacks"} {
		delete(fields, itself)
	}
	joined := fields["Joined"].(map[string]any)
	for _, itself := range []string{"Server", "Name", "Page", "SignedIn", "Key", "Unsent", "Fault", "Others", "Away", "Until", "Started", "Removed"} {
		delete(joined, itself)
	}
	for name, value := range fields {
		if list, is := value.([]any); value != nil && (!is || len(list) != 0) {
			found[strings.ToLower(regexp.MustCompile(`([a-z])([A-Z])`).ReplaceAllString(name, "${1}_$2"))] = value
		}
	}
	return found
}

func withoutBeats(status map[string]any) map[string]any {
	joined, _ := status["joined"].(map[string]any)
	hosts, _ := joined["Hosts"].([]any)
	for _, h := range hosts {
		host := h.(map[string]any)
		delete(host, "seen")
		if offer, is := host["offer"].(map[string]any); is {
			delete(offer, "does")
		}
	}
	return status
}

func (m *member) agreesWithTheServer(when string, want ...string) {
	m.t.Helper()
	var differs string
	defer func() {
		if differs != "" {
			m.t.Logf("%s:%s", when, differs)
		}
	}()
	m.until("the server says of the factory what status says, "+when, func() bool {
		differs = ""
		machine, server := withoutBeats(m.statusOfMachine()), withoutBeats(m.statusOfServer())
		for _, name := range want {
			if server[name] == nil {
				differs += "\nthe server says nothing of " + name
			}
		}
		names := maps.Clone(machine)
		maps.Copy(names, server)
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if !reflect.DeepEqual(machine[name], server[name]) {
				one, _ := json.Marshal(machine[name])
				other, _ := json.Marshal(server[name])
				differs += fmt.Sprintf("\n%s\n  machine %s\n  server  %s", name, one, other)
			}
		}
		return differs == ""
	})
}

func TestTheServerSaysOfTheFactoryWhatStatusSays(t *testing.T) {
	t.Parallel()
	for name, parallel := range map[string]string{"with a hard limit": "limit = 1\n", "without one": "history = \"2d\"\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t, cloudtest.Migrated(t))
			w, stage := newSmall(t), t.TempDir()
			bare := filepath.Join(t.TempDir(), "child.git")
			git(t, w.child, "clone", "--quiet", "--bare", w.child, bare)
			git(t, w.child, "remote", "add", "origin", bare)
			at := filepath.Join(w.Root, folder)
			write(t, filepath.Join(at, configFile), "name = \"trial\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n[people]\nann = []\n[parallel]\n"+parallel)
			write(t, filepath.Join(at, "workflows", "small.toml"), twoSteps+"[[route]]\nfrom = [\"first\"]\nto = \"last\"\n")
			write(t, filepath.Join(at, "workflows", "rules.toml"), seen+"[requests]\nworkflow = \"small\"\n")
			write(t, filepath.Join(at, "workflows", "tidy.toml"), tidy+"on = \"factory\"\n")
			for script, does := range map[string]string{"hold": hold, "look": "true\n", "tidy": tidies} {
				write(t, filepath.Join(at, "scripts", script), "#!/bin/sh\nset -eu\nstage="+stage+"\n"+does)
				must(t, os.Chmod(filepath.Join(at, "scripts", script), 0o755))
			}
			git(t, w.Root, "add", "--all")
			git(t, w.Root, "commit", "--quiet", "-m", "Shared")
			w.apply()
			for _, id := range []string{"sto_held", "sto_asks", "sto_over", "sto_aside", "sto_1", "sto_2", "sto_3", "sto_4", "sto_5"} {
				must(t, w.Book.Create(id, engine.Created{Title: "Title of " + id, Repository: "child"}, ann))
			}
			must(t, w.Hold("sto_held", "", time.Time{}, "it has to wait", conductor))
			_, err := w.Book.TellWith("sto_held", "How long does it wait?", []ledger.Attachment{attachmentOf("clock.png", "a clock")}, ann)
			must(t, err)
			_, err = w.Book.ReceiveMessage("sto_held", engine.Message{From: "eve", To: "ann", Way: "mail", WayID: "1", Text: "Hello"}, satelle)
			must(t, err)
			_, err = w.Book.Ask("sto_asks", engine.Call{Kind: "decide", Title: "Which", Reason: "it costs money",
				Options: []engine.Option{{Title: "red", Follows: "it is dear"}, {Title: "blue", Follows: "it is slow", Recommended: true}}}, conductor)
			must(t, err)
			must(t, w.Book.Note(OpAside, "", setAside{Host: "nut (host 9)", File: "one", Events: 2, Results: []outcome{
				{Item: "sto_aside", Step: "first", Event: "evt_waits"}, {Item: "sto_1", Step: "first", Event: "evt_lost"}}}, satelle))
			must(t, w.Book.Note(OpNotTaken, "sto_1", notTaken{Item: "sto_1", Step: "first", Host: "nut (host 9)", Event: "evt_lost", Reason: "it was finished before"}, satelle))

			_, err = w.Book.TellWith("sto_over", "Was it worth it?", []ledger.Attachment{attachmentOf("bill.png", "a bill")}, ann)
			must(t, err)
			must(t, w.Book.Move("sto_over", "last", "", "it is not needed", ann))
			must(t, w.Book.CarryException(engine.NewException{ID: "exc_1", Request: "sto_exempt", Repository: "child", Reason: "it is down", At: time.Now(), Until: time.Now().Add(time.Hour)}, ann))

			must(t, w.takeSettings(t.Context()))
			must(t, w.notePace(t.Context()))
			w.sets(hostname(), "machine_type=dedicated", "machine_tags=b")

			a, b := s.member(w, false), s.member(w.clone(), false)
			a.begun.Tags = []string{"machine:container"}
			git(t, b.child, "remote", "set-url", "origin", bare)
			_, err = a.Join(t.Context(), a.server, "")
			must(t, err)
			must(t, a.send(t.Context()))
			_, err = b.Join(t.Context(), b.server, "")
			must(t, err)
			everywhere := []string{"applied", "commit", "on_hold", "actions", "schedules", "joined", "person", "wishes", "attached", "messages", "exceptions", "settings", "progress"}
			b.agreesWithTheServer("while no machine serves", append(everywhere, "waits")...)

			a.serve()
			a.says("this machine is prime under number")
			b.serve()
			b.says("this machine stands by for work")
			b.agreesWithTheServer("while both serve", append(everywhere, "runs", "places", "parallel")...)
			for _, id := range []string{"sto_aside", "sto_1", "sto_2", "sto_3", "sto_4", "sto_5"} {
				write(t, filepath.Join(stage, "open-"+id), "")
			}
		})
	}
}
