package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func placedAs(id, step, title string, since time.Duration, who ...string) engine.Entry {
	e := engine.Entry{ID: id, Step: step, Title: title, Since: *ago(since + time.Second)}
	for _, w := range who {
		e.Runs = append(e.Runs, engine.Working{Who: w})
	}
	return e
}

func TestStatusHasTheCategoriesOfTheWebWithTheDetail(t *testing.T) {
	t.Parallel()
	s := busy()
	may := engine.Call{Kind: "decide", Title: "May it go?", Reason: "gate must-hold judges revision one", Gate: "must-hold", Options: []engine.Option{{Title: "yes", Follows: "it goes", Recommended: true}, {Title: "no", Follows: "it stays"}}}
	s.Actions = []host.Action{{ID: 9, Item: "sto_gate", Call: may, Mark: "the verdict of gate must-hold", Advice: &engine.Advice{By: "claude", Answer: "yes", Reason: "It is small."}}}
	build := engine.Call{Kind: "decide", Title: "Shall it be built?", Reason: "step agree asks about revision one", Work: true, Options: []engine.Option{{Title: "yes", Follows: "it is planned"}, {Title: "no", Follows: "it is set aside"}}}
	s.Actions = append(s.Actions, host.Action{ID: 10, Item: "sto_step", Call: build, Unmarked: true})
	s.Views = []engine.View{
		{Kind: engine.InActions, Label: "Actions", Entries: []engine.Entry{{ID: "sto_ask", Step: "agree", Title: "Ask", Asks: engine.Operator, Since: *ago(61 * time.Second)}, {Queue: "press", What: "queue press waits to be started", Asks: engine.Operator},
			{ID: "sto_gate", Step: "agree", Title: "Gate", Asks: engine.Operator, Since: *ago(61 * time.Second), Call: &engine.OpenCall{Call: may}},
			{ID: "sto_step", Step: "agree", Title: "Step", Asks: engine.Orchestrator, Since: *ago(61 * time.Second), Call: &engine.OpenCall{Call: build}}}},
		{Kind: engine.InRunning, Label: "Running", Entries: []engine.Entry{placedAs("sto_old", "code", "Old", 3*time.Hour, "coder@nut"), placedAs("sto_run", "validate", "Run", time.Hour, "reviewer@nut", "unit@mac")}},
		{Kind: engine.InStopped, Label: "Stopped", Entries: []engine.Entry{{ID: "sto_stop", Step: "blocked", Title: "Stop", Asks: engine.Orchestrator, Since: *ago(48*time.Hour + time.Second)}}},
		{Kind: engine.InBefore, Name: "inbox", Label: "inbox", Entries: []engine.Entry{placedAs("sto_in", "inbox", "In", time.Minute)}},
		{Kind: engine.InHold, Label: "On hold"},
		{Kind: engine.InStart, Name: "backlog", Label: "backlog", Room: &engine.Intake{Waiting: 1, Limit: 15}, Entries: []engine.Entry{placedAs("sto_wait", "backlog", "Wait", time.Minute)}},
		{Kind: engine.InQueue, Name: "release", Label: "release"},
		{Kind: engine.InQueue, Name: "idle", Label: "idle"},
	}
	s.Person = []host.Line{{Item: "sto_ask", What: "gate approval asks owner", Question: &engine.Call{Title: `Does "Ask" pass gate approval at step agree?`, Options: []engine.Option{{Title: "yes", Follows: "The story goes to step print."}, {Title: "no", Follows: "The story goes to step draft."}}}, Do: "answer sto_ask approval yes|no REASON"}, {Queue: "press", What: "queue press waits to be started", Do: "start press"},
		{Item: "sto_run", Title: "Run", Step: "code", What: "its result came too late", Do: "seen 7"}}
	s.Orchestrator = []host.Line{{Item: "sto_stop", What: "it is not clear", Do: "move sto_stop STEP"}}
	s.Runs = []host.Line{{Item: "sto_old", What: "the work of the step", Who: "coder@nut"}, {Item: "sto_run", Gate: "review", Who: "reviewer@nut"}, {Item: "sto_run", Gate: "unit", Who: "unit@mac"}}
	s.Waits = []host.Line{{Item: "sto_kept", Title: "Kept", What: "the new story waits for the server"}, {Item: "sto_wait", What: "waits for sto_run"}}
	s.Queues = []host.Line{{Queue: "release", What: "queue release holds 0 and starts with 1", Do: "start release"}}
	s.Others = []host.Line{{Item: "sto_old", What: "on commit 0123"}}
	s.Held = []engine.Held{{ID: "sto_in", Raised: engine.Raised{By: "ann", Kind: ledger.KindAgent, At: *ago(2 * time.Hour)}, Said: "shape failed: say who wants it", Awaits: "waits for a change", Declined: "not yet", To: []string{"backlog", "returned"}}}
	s.Waiting = []engine.Waited{{ID: "sto_wait", Raised: *ago(25 * time.Hour), Looked: ago(time.Hour), Answer: "keep"}}
	s.Next = &engine.Next{Stories: []engine.Blocker{{ID: "sto_run", Holds: 3}}, Above: []engine.Above{{ID: "sto_wait", At: *ago(time.Hour), Reason: "the site is down"}}}
	want := `
Actions 4
  sto_ask   agree     operator                Ask                              1m
    gate approval asks owner
    Does "Ask" pass gate approval at step agree?
    yes: The story goes to step print.
    no: The story goes to step draft.
    answer sto_ask approval yes|no REASON
  press               operator                queue press waits to be started
    start press
  sto_gate  agree     operator                May it go?                       1m
    action 9, decide, only you: May it go?
    gate must-hold judges revision one
    only you have: the verdict of gate must-hold
    claude recommends yes: It is small.
    yes: it goes (recommended)
    no: it stays
    satelle reply 9 yes|no NOTE
  sto_step  agree     orchestrator            Shall it be built?               1m
    action 10, decide, waits for the orchestrator: Shall it be built?
    step agree asks about revision one
    yes: it is planned
    no: it is set aside
    satelle reply 10 yes|no NOTE
    satelle action pass 10 yes|no REASON

Stopped 1
  sto_stop  blocked   orchestrator            Stop                             2d
    it is not clear
    move sto_stop STEP

Running 2
  sto_run   validate  reviewer@nut, unit@mac  Run                              1h
    gate review, gate unit
    holds 3 back
  sto_old   code      coder@nut               Old                              3h
    on commit 0123

inbox 1
  sto_in    inbox                             In                               1m
    raised 2h ago by ann through an AI client; waits for a change
    shape failed: say who wants it
    its last move was declined: not yet
    move sto_in backlog|returned REASON

backlog 1 of 15
  sto_wait  backlog                           Wait                             1m
    waits for sto_run
    raised 1d ago, looked at 1h ago: keep
    let in above the limit 1h ago: the site is down

release 0
    queue release holds 0 and starts with 1
    start release

only on this machine
  sto_run   code  Run   its result came too late  seen 7
  sto_kept        Kept  the new story waits for the server
`
	text := printed(s)
	_, got, _ := strings.Cut(text, "\n\nActions")
	got, _, _ = strings.Cut("\nActions"+got, "\nmachines\n")
	if got != want {
		t.Errorf("status is\n%s\nand not\n%s", got, want)
	}
}

func TestStatusKeepsTheOrderOfTheViews(t *testing.T) {
	t.Parallel()
	s := busy()
	for _, kind := range []string{engine.InBefore, engine.InStart, engine.InQueue, engine.InWaiting} {
		s.Views = append(s.Views, engine.View{Kind: kind, Name: kind, Label: kind, Entries: []engine.Entry{
			placedAs(kind+"_b", "x", "", time.Minute), placedAs(kind+"_c", "x", "", time.Hour), placedAs(kind+"_a", "x", "", time.Second)}})
	}
	text := printed(s)
	for _, v := range s.Views {
		want := `\n` + v.Kind + ` 3\n  ` + v.Kind + `_b .*\n  ` + v.Kind + `_c .*\n  ` + v.Kind + `_a .*\n`
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("the order of %s is not kept:\n%s", v.Kind, text)
		}
	}
}

func TestStatusShowsEachScheduleWithItsLastRunAndTheNext(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const flow = "name = %q\nstart = \"look\"\n\n[steps.look]\ncommand = %[1]q\npass = \"over\"\n\n[steps.over]\nend = true\n\n[schedules.%[1]s]\nworkflow = %[1]q\n%s\nrepository = \"child\"\n"
	w.write(w.path("workflows/tidy.toml"), fmt.Sprintf(flow, "tidy", "every = \"24h\"\non = \"factory\""))
	w.write(w.path("workflows/watch.toml"), fmt.Sprintf(flow, "watch", "every = \"24h\"\non = \"machine\""))
	w.script(w.path("scripts/tidy"), "echo 'all is clean'\necho nothing > \"$SATELLE_ANSWER\"")
	w.script(w.path("scripts/watch"), "echo 'the disk is full'\nexit 1")
	w.commit(w.factory, "Two schedules")
	w.ok("apply")
	machine, err := os.Hostname()
	w.must(err)
	if out := w.ok("status"); !regexp.MustCompile(`\nschedules\n +tidy +every 24h0m0s +next [-0-9]+ [:0-9]+ +never ran\n +watch +` + regexp.QuoteMeta(machine) + ` +every 24h0m0s +next [-0-9]+ [:0-9]+ +never ran\n`).MatchString(out) {
		t.Fatalf("before the first run status is\n%s", out)
	}
	w.serve()
	tidy, watch := strings.TrimSpace(w.ok("schedule", "start", "tidy")), strings.TrimSpace(w.ok("schedule", "start", "watch", "--machine", machine))
	var rows []engine.Scheduled
	w.until("both runs end", func() bool {
		rows = w.status().Schedules
		return len(rows) == 2 && rows[0].Last != nil && rows[1].Last != nil
	})
	if last := rows[0].Last; last.Item != tidy || !last.Nothing() || last.Reason != "all is clean" || !rows[0].Next.Equal(last.Began.Add(24*time.Hour)) {
		t.Errorf("the schedule that found nothing is %+v, its last run %+v", rows[0], last)
	}
	if last := rows[1].Last; last.Item != watch || !last.Failed() || rows[1].Machine != machine {
		t.Errorf("the schedule that failed is %+v, its last run %+v", rows[1], last)
	}
	w.ok("schedule", "hold", "tidy", "the", "disk", "is", "replaced")
	out := w.ok("status")
	for _, want := range []string{`\n +tidy .*on hold by \S+: the disk is replaced +last .* ` + tidy + ` found nothing to do: all is clean\n`, `\n +watch .*next .*last .* ` + watch + ` failed: `} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %q:\n%s", want, out)
		}
	}
	if items := w.items(); len(items) != 1 || items[watch].ID != watch {
		t.Errorf("story ls has %v, and not only the run that did something", items)
	}
	if out := w.ok("story", "show", tidy); !strings.Contains(out, "all is clean") {
		t.Errorf("the run that found nothing cannot be read:\n%s", out)
	}
	w.ok("schedule", "unhold", "tidy")
	if rows := w.status().Schedules; rows[0].Held != nil || rows[0].Next.IsZero() {
		t.Errorf("off hold the schedule is %+v", rows[0])
	}
	w.stop()
}

func TestStatusSaysHowManyPlacesTheMachineHasAndWhoHoldsThem(t *testing.T) {
	t.Parallel()
	s := busy()
	if text := printed(s); strings.Contains(text, "places: ") {
		t.Errorf("status speaks of places that no service shares:\n%s", text)
	}
	s.Shared = &host.Shared{Number: 4, Most: 12, Here: 1, Others: 3, Why: "cpu use is 93% and the most is 80%"}
	want := "\nplaces: this machine has 4 of at most 12, this factory holds 1 and others hold 3: cpu use is 93% and the most is 80%"
	if text := printed(s); !strings.Contains(text, want+"\n") {
		t.Errorf("status does not say %q:\n%s", want, text)
	}
	s.Shared.Fault = "machine.toml: unknown key colour"
	if text := printed(s); !strings.Contains(text, want+"; machine.toml: unknown key colour\n") {
		t.Errorf("status does not say what is wrong with the file:\n%s", text)
	}
	if text := printed(s); strings.Contains(text, " uses ") || strings.Contains(text, "told apart") {
		t.Errorf("status divides the use of a machine with one factory:\n%s", text)
	}
	use := func(megabytes int64, processors float64) cloud.Use {
		megabytes <<= 20
		return cloud.Use{Memory: &megabytes, Processors: &processors}
	}
	half := use(300, 0)
	half.Processors = nil
	s.Shared.Uses, s.Shared.Rest = []host.NamedUse{{Name: "second", Use: half}, {Name: "trial", Use: use(1331, 0.72)}}, &cloud.Use{}
	uses := "\nsecond uses 300 MB of memory and processors not known\ntrial uses 1.3 GB of memory and 0.7 processors\nsatelle itself and what cannot be told apart: memory not known and processors not known\n"
	if text := printed(s); !strings.Contains(text, uses) {
		t.Errorf("status does not say %q:\n%s", uses, text)
	}
	s.Shared, s.Machine = nil, &cloud.Load{Uses: &cloud.Division{Here: use(1331, 0.72), Others: half}}
	uses = "\nthis factory uses 1.3 GB of memory and 0.7 processors, and the others together 300 MB of memory and processors not known\n"
	if text := printed(s); !strings.Contains(text, uses) {
		t.Errorf("status of a factory that is kept apart does not say %q:\n%s", uses, text)
	}
}

func TestStatusNamesTheMemoryOfARunAndTheFaultOfItsFile(t *testing.T) {
	t.Parallel()
	s := busy()
	if text := printed(s); strings.Contains(text, "memory of one run") {
		t.Errorf("status speaks of a limit that nobody set:\n%s", text)
	}
	const fault = `machine.toml: run_memory is "8", and it is a whole number above 0`
	for want, m := range map[string]host.RunMemory{
		"at most 8G, from machines.toml":                                       {Most: 8 << 30, From: "machines.toml"},
		"at most 1536M, from machine.toml":                                     {Most: 1536 << 20, From: "machine.toml"},
		"at most 8G, from machines.toml; " + fault + ", and it does not count": {Most: 8 << 30, From: "machines.toml", Fault: fault},
		"no limit; " + fault + ", and it does not count":                       {Fault: fault},
	} {
		s.RunMemory = &m
		if text := printed(s); !strings.Contains(text, "\nmemory of one run: "+want+"\n") {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
}

func TestStatusShowsThePoolWithItsNumbersAndWhyItStandsStill(t *testing.T) {
	t.Parallel()
	s := busy()
	if text := printed(s); strings.Contains(text, "\npool") {
		t.Errorf("without a pool status says:\n%s", text)
	}
	at := time.Now()
	s.Pool = &host.PoolStatus{At: at, Roles: []host.PoolRole{{Role: "builder", Waiting: 5, There: 2, Coming: 1, Wanted: 4, Fewest: 1, Most: 4}}, Used: "3 of 20 hours",
		Lost: []string{"builder-7"}, Call: "start builder", Since: &at, Failure: &host.PoolFailure{Call: "stop builder-1", Why: "it cannot be reached", Next: at},
		Replaces: &host.PoolTurn{PoolDue: host.PoolDue{Machine: "builder-2", Reason: "its image is old"}, Since: at, Holds: "story sto_9"}, Due: []host.PoolDue{{Machine: "builder-3", Reason: "its sign-in has ended"}, {Machine: "builder-4", Reason: "its image is old"}}}
	text := printed(s)
	for _, want := range []string{`\npool, as of ` + clock(at) + `\n +builder +5 waiting +2 there, 1 of them on their way +4 wanted +fewest 1, most 4\n`, `\n +used today: 3 of 20 hours\n`,
		`\n +not heard and perhaps at work, so neither counted on nor stopped: builder-7\n`, `\n +asked to start builder since ` + clock(at) + `\n`,
		`\n +stop builder-1 failed, and the next try is at ` + clock(at) + `: it cannot be reached\n`,
		`\n +being replaced: builder-2, since ` + clock(at) + `: its image is old; it waits, for it still holds what was not sent: story sto_9\n`,
		`\n +still to be replaced: builder-3 \(its sign-in has ended\), builder-4 \(its image is old\)\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
	turn := s.Pool.Replaces
	turn.Holds = ""
	if text := printed(s); !strings.Contains(text, "being replaced: builder-2, since "+clock(at)+": its image is old\n") {
		t.Errorf("status does not name the machine that is replaced:\n%s", text)
	}
	turn.Called = true
	for name, want := range map[string]string{"builder-5": "builder-2 was replaced by builder-5, which has not joined and passed its machine check yet, since ", "": "builder-2 was replaced, and no new machine has joined and passed its machine check yet, since "} {
		if turn.New = name; !strings.Contains(printed(s), want+clock(at)+": its image is old\n") {
			t.Errorf("status does not say %q:\n%s", want, printed(s))
		}
	}
	s.Pool = &host.PoolStatus{Why: "no machine that serves can read secret KEY"}
	if text := printed(s); !strings.Contains(text, "\npool\n    nothing is started or stopped: no machine that serves can read secret KEY\n") {
		t.Errorf("status does not say why the pool stands still:\n%s", text)
	}
}

func TestAFactoryWithLabelsIsToldToUseCanRunAndItsMachineThenDoesTheStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	name, err := os.Hostname()
	w.must(err)
	const signing = "name = \"signing\"\nstart = \"sign\"\n[steps.sign]\ncommand = \"sign\"\n%spass = \"signed\"\n[steps.signed]\nend = true\n"
	w.script(w.path("scripts/sign"), "echo signed")
	w.write(w.path("workflows/signing.toml"), fmt.Sprintf(signing, "labels = [\"signer\"]\n"))
	w.write(w.path("machines.toml"), fmt.Sprintf("[machines.%q]\nlabels = [\"signer\", \"desk\"]\n", name))
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"letter\"\nworkflow = \"signing\"\n\n[depends]")
	w.commit(w.factory, "A step with a label")
	const instead = " is not read any more, and can_run.roles takes its place: "
	w.refused("machines.toml: machines."+name+".labels"+instead, "check")
	w.refused("signing.toml: steps.sign.labels on line 5"+instead, "check")
	w.write(w.path("workflows/signing.toml"), fmt.Sprintf(signing, ""))
	set, err := engine.Load(w.path("workflows"))
	w.must(err)
	delete(set.Workflows, "signing")
	w.write(w.path("workflows/roles.toml"), "[can_run.roles]\norchestrator = []\nsigner = [\"signing\"]\nworker = [\""+strings.Join(slices.Sorted(maps.Keys(set.Workflows)), "\", \"")+"\"]\n")
	w.write(w.path("machines.toml"), fmt.Sprintf("[machines.%q]\ncan_run = [\"orchestrator\", \"worker\", \"signer\"]\n", name))
	w.commit(w.factory, "The roles of this machine")
	w.ok("check")
	w.ok("apply")
	const says = "this machine: can run lead, worker, signer"
	if out := w.ok("status"); !strings.Contains(out, says) {
		t.Errorf("status does not say %q:\n%s", says, out)
	}
	id := w.story("A letter", "Sign it.", `repository = "child"`, `category = "letter"`)
	w.serve()
	w.at("signed", id)
}

func TestCheckNamesEachPlaceThatStillCallsTheLeadOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load(w.path("workflows"))
	w.must(err)
	says := func(name string) string {
		w.write(w.path("workflows/roles.toml"), "[can_run.roles]\n"+name+" = []\nworker = [\""+strings.Join(slices.Sorted(maps.Keys(set.Workflows)), "\", \"")+"\"]\n")
		w.write(w.path("machines.toml"), fmt.Sprintf("[machines.nut]\ncan_run = [%q, \"worker\"]\n[machines.attic]\ncan_run = [%q]\n[machines.barn]\ncan_run = [\"worker\"]\n", name, name))
		return w.ok("check")
	}
	const now = ": orchestrator is now called lead: write lead once every machine and the server run a release that knows it"
	said := says("orchestrator")
	for _, at := range []string{"roles.toml: can_run.roles.orchestrator", "machines.toml: machines.nut.can_run", "machines.toml: machines.attic.can_run"} {
		if !strings.Contains(said, "note: "+at+now) {
			t.Errorf("check does not name %s:\n%s", at, said)
		}
	}
	if n := strings.Count(said, now); n != 3 {
		t.Errorf("check names %d places, and not 3:\n%s", n, said)
	}
	if said := says("lead"); strings.Contains(said, now) {
		t.Errorf("once the files say lead check still says:\n%s", said)
	}
}

func TestAFactoryChangesFromTheEarlierFormToListsOfWorkflows(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	name, err := os.Hostname()
	w.must(err)
	const signing = "name = \"signing\"\nstart = \"sign\"\n[steps.sign]\ncommand = \"sign\"\n%spass = \"signed\"\n[steps.signed]\nend = true\n"
	w.script(w.path("scripts/sign"), "echo signed")
	w.write(w.path("machines.toml"), fmt.Sprintf("[machines.%q]\ncan_run = [\"orchestrator\", \"scribe\"]\n", name))
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"letter\"\nworkflow = \"signing\"\n\n[depends]")
	plain := fmt.Sprintf(signing, "")
	for _, c := range []struct{ signing, roles, key string }{
		{plain, "[can_run]\nroles = [\"orchestrator\", \"scribe\"]\n", "roles.toml: can_run.roles as a list of names"},
		{plain, "[can_run]\ndefault = \"orchestrator\"\n", "roles.toml: can_run.default on line 2"},
		{fmt.Sprintf(signing, "role = \"scribe\"\n"), "", "signing.toml: steps.sign.role on line 5"},
		{plain + "[gates.sealed]\nrole = \"scribe\"\n", "", "signing.toml: gates.sealed.role on line 9"},
	} {
		w.write(w.path("workflows/signing.toml"), c.signing)
		w.write(w.path("workflows/roles.toml"), c.roles)
		w.commit(w.factory, "The earlier form")
		for _, command := range []string{"check", "apply"} {
			w.refused(c.key+" is not read any more, and can_run.roles takes its place: ", command)
		}
	}

	w.write(w.path("workflows/signing.toml"), plain)
	set, err := engine.Load(w.path("workflows"))
	w.must(err)
	delete(set.Workflows, "signing")
	others := "[can_run.roles]\norchestrator = [\"" + strings.Join(slices.Sorted(maps.Keys(set.Workflows)), "\", \"") + "\"]\n"
	w.write(w.path("workflows/roles.toml"), others+"scribe = []\n")
	w.refused("workflow signing is in no role of can_run.roles", "check")
	w.write(w.path("workflows/roles.toml"), others+"scribe = [\"signing\"]\n")
	w.commit(w.factory, "Roles as lists of workflows")
	w.ok("check")
	w.ok("apply")
	const says = "this machine: can run lead, scribe"
	if out := w.ok("status"); !strings.Contains(out, says) {
		t.Errorf("status does not say %q:\n%s", says, out)
	}
	w.serve()
	w.at("signed", w.story("A letter", "Sign it.", `repository = "child"`, `category = "letter"`))
}

func TestStatusSaysForWhichRolesAScheduleWaits(t *testing.T) {
	t.Parallel()
	const waits = "waits for a machine that can run scribe or smith"
	s := busy()
	s.Schedules = []engine.Scheduled{{Name: "tidy", When: "every 1h0m0s", Waits: waits}, {Name: "watch", When: "every 1h0m0s", Waits: waits, Held: &engine.Pause{By: "ann", Reason: "later"}}}
	text := printed(s)
	for _, want := range []string{`\n +tidy +every 1h0m0s +` + waits + ` +never ran\n`, `\n +watch +every 1h0m0s +on hold by ann: later +never ran\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
}

func TestStatusSaysWhichKeysHoldAllWorkBack(t *testing.T) {
	t.Parallel()
	const line, gone = "no work is given out: ", "machines.toml: machines.nut.labels is not read any more"
	for what, joined := range map[string]*host.Joined{"beside others": busy().Joined, "alone": nil} {
		s := busy()
		s.Joined = joined
		if text := printed(s); strings.Contains(text, line) {
			t.Errorf("%s: with files that name no label status says:\n%s", what, text)
		}
		s.Replaced = gone
		if text := printed(s); !strings.Contains(text, "\n"+line+gone+"\n") {
			t.Errorf("%s: status does not say %q:\n%s", what, gone, text)
		}
		var programs bytes.Buffer
		var read host.Status
		if err := (call{out: &programs}).encode(s); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(programs.Bytes(), &read); err != nil || read.Replaced != gone {
			t.Errorf("%s: programs read %q: %v", what, read.Replaced, err)
		}
	}
}

func TestStatusSaysWhetherASessionIsThereAndWhenItWasLastHeard(t *testing.T) {
	t.Parallel()
	s := busy()
	if text := printed(s); strings.Contains(text, "orchestrator:") {
		t.Errorf("where no time is set it says of a session:\n%s", text)
	}
	heard := ago(2*time.Hour + time.Second)
	for want, now := range map[string]host.Orchestrates{
		"orchestrator: a session is there, last heard 2h ago":                       {There: true, Heard: heard},
		"orchestrator: no session is there, last heard 2h ago, at " + clock(*heard): {Heard: heard},
		"orchestrator: no session is there, and none was heard yet":                 {},
	} {
		s.Session = &now
		if text := printed(s); !strings.Contains(text, "\n"+want+"\n") {
			t.Errorf("it does not say %q:\n%s", want, text)
		}
	}
}

func TestStatusAndStoryShowSayWhatMovesEachItemAndHowManyStandStill(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	held, after, due := w.story("Held", "a text"), w.story("After it", "a text"), w.story("Due", "a text")
	w.ok("hold", held, "no", "money")
	w.ok("hold", after, "--after", held, "the", "same", "files")
	const nothing = "nothing moves it: its hold has neither a time nor an item"
	waits := "it waits for " + held + ", which is on hold at backlog"
	out := w.ok("status")
	for _, want := range []string{`(?m)^not done: 3, longest without coming nearer to its end: ` + held + `, \d+[sm], nothing moves: 2$`,
		held + ` .*\n(?:    .*\n)*    next: ` + nothing + `\n`, after + ` .*\n(?:    .*\n)*    next: ` + waits + `\n`, due + ` .*\n(?:    .*\n)*    next: gate story-shape waits for a revision to judge\n`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %q:\n%s", want, out)
		}
	}
	p := w.status().Progress
	if p.Open != 3 || p.Nothing != 2 || p.Longest == nil || p.Longest.ID != held || len(p.Items) != 3 {
		t.Errorf("with --json it has %+v", p)
	}
	for id, want := range map[string]engine.MovedBy{held: {Says: nothing}, after: {By: engine.ByItem, Items: []string{held}, Says: waits},
		due: {By: engine.ByPlace, Name: "story-shape", Says: "gate story-shape waits for a revision to judge"}} {
		if s := p.Of(id); s == nil || fmt.Sprint(s.MovedBy) != fmt.Sprint(want) {
			t.Errorf("status has %+v for %s, and not %+v", s, id, want)
		}
		var show struct{ Next *engine.Still }
		w.json(&show, "story", "show", id)
		if show.Next == nil || fmt.Sprint(show.Next.MovedBy) != fmt.Sprint(want) {
			t.Errorf("story show has %+v for %s, and not %+v", show.Next, id, want)
		}
		if text := w.ok("story", "show", id); !regexp.MustCompile(`(?m)^  next +` + regexp.QuoteMeta(want.Says) + `$`).MatchString(text) {
			t.Errorf("story show does not say %q:\n%s", want.Says, text)
		}
	}
}
