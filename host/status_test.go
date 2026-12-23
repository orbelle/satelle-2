package host

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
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

func TestAC4StatusListsWhatWaitsForAPlaceInItsOrder(t *testing.T) {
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

func TestOnlyACommitThatChangesTheSubstrateAndIsAheadIsNewerAC1(t *testing.T) {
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
	w.edit(configFile, "items = 2", "items = 3")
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
		f, err := Look(w.Root, t.TempDir())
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

func TestAC4StatusDropsTheReasonOfAnEarlierStep(t *testing.T) {
	t.Parallel()
	w := newStepped(t, strings.Replace(manySteps, "to = \"plan\"\n", "to = \"plan\"\ngates = [\"review\"]\n", 1))
	w.story("sto_1", "child")
	w.recorded("sto_1")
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
