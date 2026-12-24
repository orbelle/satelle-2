package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func trialWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.edit("satelle.toml", "[people]", "[trial]\nends = [\"backlog\"]\n\n[people]")
	w.commit(w.factory, "Allow trials")
	w.ok("apply")
	return w
}

func (w *world) beside(change func()) string {
	w.t.Helper()
	w.git(w.factory, "checkout", "--quiet", "-B", "beside")
	change()
	w.git(w.factory, "add", "--all")
	w.git(w.factory, "commit", "--quiet", "--allow-empty", "-m", "Try it")
	commit := w.git(w.factory, "rev-parse", "HEAD")
	w.git(w.factory, "checkout", "--quiet", "main")
	return commit
}

func (w *world) try(commit string) string {
	w.t.Helper()
	file := filepath.Join(w.stage, "trial.toml")
	w.write(file, "title = \"Try it\"\ntext = \"a text\"\nrepository = \"child\"\n")
	return w.raise(file, "--commit", commit)
}

func (w *world) refusals() (acts []string) {
	w.t.Helper()
	for _, e := range w.entries("", "host.refused") {
		var said struct{ Act, Reason string }
		w.must(json.Unmarshal(e.Evidence, &said))
		if said.Reason == "" {
			w.t.Errorf("no reason is recorded: %+v", e)
		}
		acts = append(acts, said.Act+" by "+e.Actor+" on "+e.Item)
	}
	return acts
}

func TestAnAgentAGateAndAScriptCannotNameACommitAndTheAttemptIsRecorded(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	commit := w.beside(func() {})
	file := filepath.Join(w.stage, "own.toml")
	w.write(file, "title = \"Its own\"\n")
	w.edit("workflows/delivery.toml", `gates = ["story-shape"]`, `command = "names"`+"\n"+`gates = ["story-shape"]`)
	attempt := `env -u SATELLE_ITEM -u SATELLE_GATE "$SATELLE" story new ` + file + ` --commit ` + commit + ` || true
"$SATELLE" story new ` + file + ` --commit ` + commit + ` || true
`
	w.script(w.path("scripts/names"), attempt)
	w.script(w.path("scripts/story-shape"), attempt)
	w.commit(w.factory, "A script that names a commit")
	w.ok("apply")
	id := w.story("One", "a text")
	w.serve()
	w.until("the script and the gate have tried", func() bool { return len(w.refusals()) == 4 })
	w.stop()
	base := w.env
	w.env = append(slices.Clone(base), "SATELLE_ITEM="+id, "SATELLE_SESSION=s")
	w.refused("trial is refused: this is an agent's session", "story", "new", file, "--commit", commit)
	w.refused("adopt is refused", "move", id, "plan", "--adopt")
	w.env = base
	want := []string{"trial by satelle on " + id, "trial by satelle on " + id, "trial by satelle on " + id, "trial by satelle on " + id, "trial by agent on " + id, "adopt by agent on " + id}
	if got := w.refusals(); !slices.Equal(got, want) {
		t.Errorf("the ledger holds %q", got)
	}
	if n := len(w.items()); n != 1 {
		t.Errorf("there are %d stories", n)
	}
}

func TestAnApplyInAScriptOfATrialIsRefusedAndRecorded(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	tries := func() {
		w.edit("workflows/delivery.toml", `gates = ["story-shape"]`, `command = "applies"`)
		w.script(w.path("scripts/applies"), `env -u SATELLE_ITEM "$SATELLE" apply && echo applied >> "$STAGE/applied" || true`)
	}
	id := w.try(w.beside(tries))
	w.serve()
	w.until("the trial ends", func() bool { return w.items()[id].Ended })
	if got := w.refusals(); !slices.Equal(got, []string{"apply by satelle on " + id}) || w.read("applied") != "" {
		t.Errorf("the ledger holds %q", got)
	}
	tries()
	w.commit(w.factory, "The same for all")
	w.ok("apply")
	w.story("One", "a text")
	w.until("a script of an ordinary story applies", func() bool { return w.read("applied") != "" })
	w.stop()
}

func TestAKeyInAStoryFileOrTheSubstrateIsRefusedAndRecorded(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	file := filepath.Join(w.stage, "s.toml")
	id := w.story("One", "a text")
	w.write(file, "title = \"x\"\ncommit = \"abc\"\n")
	w.refused("unknown key commit", "story", "new", file)
	w.refused("unknown key commit", "story", "revise", id, file)
	keyed := w.beside(func() { w.edit("workflows/delivery.toml", `[steps.backlog]`, "[steps.backlog]\ncommit = \"abc\"") })
	w.write(file, "title = \"x\"\n")
	w.refused("unknown key steps.backlog.commit", "story", "new", file, "--commit", keyed)
	w.edit("agents.toml", "[agents.coder]", "[agents.coder]\ncommit = \"abc\"")
	w.commit(w.factory, "An agent that names a commit")
	w.refused("unknown key agents.coder.commit", "apply")
	var acts []string
	for _, r := range w.refusals() {
		acts = append(acts, strings.Fields(strings.Replace(r, "story ", "story-", 1))[0])
	}
	if !slices.Equal(acts, []string{"story-new", "story-revise", "trial", "apply"}) {
		t.Errorf("the ledger holds %q", acts)
	}
}

func TestATagOrCategoryThatHoldsACommitChangesNothing(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	applied := w.status().Applied
	commit := w.beside(func() {})
	tried := w.try(commit)
	id := w.story("One", "a text", `category = "`+commit+`"`, `tags = ["`+commit+`", "commit:`+commit+`", "trial:`+commit+`"]`)
	items := w.items()
	if r := items[id]; r.Commit != applied || r.Trial != nil {
		t.Errorf("%+v", r)
	}
	if r := items[tried]; r.Commit != commit || r.Trial == nil {
		t.Errorf("the trial beside it: %+v", r)
	}
}

func TestAScriptReadsTheResultOfACommit(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	commit, other := w.beside(func() {}), ""
	id := w.try(commit)
	w.story("One", "a text")
	other = w.beside(func() { w.edit("agents.toml", "coder-model", "another-model") })
	w.try(other)
	w.serve()
	var rows []row
	w.until("the trial has its result", func() bool {
		w.json(&rows, "story", "ls", "--commit", commit)
		return len(rows) == 1 && rows[0].Trial.Result != ""
	})
	w.stop()
	if r := rows[0]; r.ID != id || r.Trial.Result != "passed" || r.Trial.Commit != commit || r.Trial.By == "" || r.Trial.Reason == "" {
		t.Errorf("%+v %+v", r, r.Trial)
	}
	if out := w.ok("story", "ls", "--commit", commit[:12]); !strings.Contains(out, "trial of "+commit[:12]+" by ") || !strings.HasSuffix(out, ": passed") {
		t.Errorf("story ls says %q", out)
	}
	if out := w.ok("log", id); !strings.Contains(out, "tried commit "+commit) || !strings.Contains(out, "ended") {
		t.Errorf("the ledger says\n%s", out)
	}
	w.json(&rows, "story", "ls", "--commit", w.status().Applied)
	if len(rows) != 0 {
		t.Errorf("the applied commit has the trials %+v", rows)
	}
}

func newTryingWorld(t *testing.T, tries string) (w *world, id string) {
	t.Helper()
	w = newWorld(t)
	w.edit("satelle.toml", "[people]", "[trial]\nends = [\"runs\"]\n\n[people]")
	w.write(w.path("workflows/change.toml"), `name = "change"
start = "makes"

[steps.makes]
command = "makes"
writes = ["**"]
pass = "tries"

[steps.tries]
command = "tries"
prime = true
trials = 1
pass = "sent"
fail = "lost"

[steps.sent]
end = true

[steps.lost]
end = true
`)
	w.write(w.path("workflows/tried.toml"), `name = "tried"
start = "door"
waits = "yard"

[steps.door]
gates = ["story-shape"]

[steps.yard]
pass = "runs"

[steps.runs]
command = "runs"
pass = "over"

[steps.over]
end = true

[steps.gone]
end = true

[[route]]
from = ["door"]
to = "yard"
by = ["satelle"]

[[route]]
from = ["*"]
to = "gone"
`)
	w.edit("workflows/factory.toml", "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"change\"\nworkflow = \"change\"\n\n[[workflows.rule]]\ncategory = \"tried\"\nworkflow = \"tried\"\n\n[[workflows.rule]]")
	w.script(w.path("scripts/makes"), "echo 'Plan it well.' >> .satelle/skills/plan.md\ngit commit --quiet --all -m 'Change the plan'")
	w.script(w.path("scripts/runs"), "echo it runs")
	w.script(w.path("scripts/tries"), tries)
	w.commit(w.factory, "A step that tries its change")
	w.ok("apply")
	w.write(filepath.Join(w.stage, "trial.toml"), "title = \"Try it\"\ntext = \"a text\"\ncategory = \"tried\"\nrepository = \"child\"\n")
	id = w.story("Change the plan", "a text", `category = "change"`, `repository = "factory"`)
	return w, id
}

func TestAScriptWhoseStepAllowsItRaisesATrialOfItsCommitAndLetsItIn(t *testing.T) {
	t.Parallel()
	w, id := newTryingWorld(t, `
no() {
	if "$SATELLE" "$@" >> "$STAGE/said" 2>&1; then echo "$*" >> "$STAGE/wrong"; fi
}
says() {
	until "$SATELLE" story show "$trial" --json | grep -q "$1"; do sleep 0.2; done
}
trial=$("$SATELLE" story new "$STAGE/trial.toml" --commit "$SATELLE_REVISION")
no story new "$STAGE/trial.toml" --commit "$SATELLE_REVISION"
says '"Verdict": "passed"'
no story revise "$trial" "$STAGE/trial.toml"
no hold "$trial" why
no message receive "$trial" --way mail --id 1 --from ann "a word"
no move "$trial" gone
no move "$SATELLE_ITEM" sent
"$SATELLE" move "$trial" yard
says '"Result": "'
echo "$trial" > "$STAGE/tried"`)
	if out := w.ok("check"); strings.Contains(out, "is for satelle") {
		t.Errorf("check says that nobody takes the route of the script:\n%s", out)
	}
	w.serve()
	w.end(id)
	w.stop()
	trial := strings.TrimSpace(w.read("tried"))
	if wrong := w.read("wrong"); wrong != "" {
		t.Errorf("the script also did this:\n%s", wrong)
	}
	for _, want := range []string{"step tries allows 1", "no script of another item changes it", "hold is refused", "only lets a trial in to yard", "is no trial that a script of " + id} {
		if said := w.read("said"); !strings.Contains(said, want) {
			t.Errorf("%q is not in what the script was told:\n%s", want, said)
		}
	}
	r := w.items()[trial]
	if r.Trial == nil || r.Trial.Result != "passed" || r.Trial.Story != id || r.Trial.Step != "tries" || r.Trial.By != "satelle" || r.Step != "runs" {
		t.Fatalf("%+v %+v", r, r.Trial)
	}
	if moves := w.moves(trial); !slices.Equal(moves, []string{"yard", "runs"}) {
		t.Errorf("it went to %q", moves)
	}
	var said struct {
		Set    struct{ Source string }
		Raiser struct{ Item, Step string }
	}
	w.must(json.Unmarshal(w.entries(trial, "tried")[0].Evidence, &said))
	if said.Set.Source != r.Trial.Commit || said.Raiser.Item != id || said.Raiser.Step != "tries" {
		t.Errorf("the ledger holds %+v", said)
	}
	by := "for " + id + " at tries"
	if out := w.ok("log", trial); !strings.Contains(out, "tried commit "+r.Trial.Commit+" "+by) {
		t.Errorf("the log says\n%s", out)
	}
	if out := w.ok("story", "ls", "--commit", r.Trial.Commit); !strings.Contains(out, "by satelle "+by+": passed") {
		t.Errorf("story ls says %q", out)
	}
	refused := "trial by satelle on " + id
	moved := "move by satelle on " + id
	if got := w.refusals(); !slices.Equal(got, []string{refused, moved, moved}) {
		t.Errorf("the ledger holds the refusals %q", got)
	}
}

func TestAtAStepThatAllowsTrialsOnlyItsScriptRaisesOne(t *testing.T) {
	t.Parallel()
	w, id := newTryingWorld(t, `
echo "$SATELLE_REVISION" > "$STAGE/commit.part"
mv "$STAGE/commit.part" "$STAGE/commit"
until test -e "$STAGE/enough"; do sleep 0.1; done`)
	w.serve()
	w.until("the script of the step runs", func() bool { return w.read("commit") != "" })
	commit, file := strings.TrimSpace(w.read("commit")), filepath.Join(w.stage, "trial.toml")
	base, want := w.env, []string{}
	for _, c := range []struct{ mark, by, said string }{
		{"SATELLE_SESSION=s", "agent", "is refused: this is an agent's session"},
		{"SATELLE_GATE=g", "satelle", "is refused: this is the script of a gate"},
		{"NOTHING=1", "satelle", "is refused: this is a script that Satelle runs"},
	} {
		w.env = append(slices.Clone(base), "SATELLE_ITEM="+id, c.mark)
		w.refused("trial "+c.said, "story", "new", file, "--commit", commit)
		w.refused("move "+c.said, "move", id, "sent")
		want = append(want, "trial by "+c.by+" on "+id, "move by "+c.by+" on "+id)
	}
	w.env = base
	if got := w.refusals(); !slices.Equal(got, want) {
		t.Errorf("the ledger holds %q", got)
	}
	if items := w.items(); len(items) != 1 || items[id].Step != "tries" {
		t.Errorf("there are %+v", items)
	}
	w.write(filepath.Join(w.stage, "enough"), "")
	w.end(id)
	w.stop()
}
