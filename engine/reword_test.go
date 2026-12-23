package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func TestWhatAGateJudgedOnTheEarlierWordingIsJudgedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, noFail(t))
	w.exits("story-shape", 1, 1)
	w.create("sto_1", Created{Title: "one"})
	w.settle()
	w.pass(time.Hour)
	w.settle()
	if it := w.item("sto_1"); w.ran("story-shape") != 1 || it.Stay == "" {
		t.Fatalf("it does not wait until it changes: %s", w.history("sto_1"))
	}
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	if it := w.item("sto_1"); it.Title != "two" || it.Step != "backlog" || it.Stay != "" || len(it.Results) != 0 {
		t.Fatalf("after the correction it is %+v", it)
	}
	w.settle()
	if w.ran("story-shape") != 2 {
		t.Fatalf("the gate ran %d times", w.ran("story-shape"))
	}
	w.went("sto_1", "backlog hold blocked")
	w.must(w.book.Reword("sto_1", Created{Title: "three"}, owner))
	w.must(w.book.Move("sto_1", "backlog", "", "corrected", owner))
	w.until("sto_1", "done")
}

func TestAPassOnTheEarlierWordingDoesNotStand(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, edited(t, "factory.toml", `start = "auto"`, `start = "person"`)))
	w.create("sto_1", Created{})
	w.settle()
	units := w.ran("test")
	if w.item("sto_1").Step != "approved" {
		t.Fatal(w.history("sto_1"))
	}
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	if len(w.due(KindCommand, "sto_1")) != 1 || len(w.due(KindOffer, "")) != 0 {
		t.Fatal("the step does not judge what it needs again")
	}
	w.settle()
	if it := w.item("sto_1"); it.Step != "approved" || w.ran("test") != units+1 || len(w.due(KindOffer, "")) != 1 {
		t.Fatalf("at %s, and the gate ran %d times after %d", it.Step, w.ran("test"), units)
	}
}

func TestAStoryIsNotRewordedWhileItIsWorkedOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	refused := func(id, want string) {
		t.Helper()
		w.refused(w.book.Reword(id, Created{Title: "two"}, owner), id+" cannot be revised while "+want)
	}
	w.create("sto_1", Created{})
	w.settleTo("sto_1", KindCommand)
	w.must(w.book.Do(w.due(KindCommand, "sto_1")[0], satelle, "host-2"))
	refused("sto_1", "gate story-shape is under way")
	w.must(w.book.Lapse("sto_1", "host-2", "it was killed", satelle))
	w.settleTo("sto_1", KindAgent)
	w.must(w.book.Do(w.due(KindAgent, "sto_1")[0], satelle, "host-2"))
	refused("sto_1", "the work of step plan is under way")
	w.must(w.book.Lapse("sto_1", "host-2", "it was killed", satelle))
	w.must(w.book.Move("sto_1", "cancelled", "", "", owner))
	refused("sto_1", "its move to cancelled is being judged")

	w.exits("merge-candidate", 75)
	w.create("sto_2", Created{})
	w.until("tsk_00000001", "blocked")
	refused("sto_2", "tsk_00000001 carries it")
}

func TestARewordingIsHeldToTheWorkflowOnlyWhenItChangesTheChoice(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Workflow: "article"})
	w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner))
	w.refused(w.book.Reword("sto_1", Created{Title: "three", Category: "substrate"}, owner), `on workflow "article" and cannot be moved to workflow "substrate"`)
}

func (w *world) words(script, text string) {
	w.t.Helper()
	w.must(os.WriteFile(filepath.Join(w.dir, "state", "wording-"+script), []byte(text), 0o644))
}

func TestATaskTakesItsTitleAndTextFromAScriptThatEndsWithZero(t *testing.T) {
	t.Parallel()
	const task, wording = "tsk_00000001", "Release 1.4\n\nIt brings\nthe search.\n"
	const action = "kind = \"do\"\ntitle = \"Approve it\"\nreason = \"r\"\nsteps = [\"a\"]\n"
	for name, c := range map[string]struct {
		script, wording, later, action string
		code                           int
		step, title, text              string
	}{
		"it ends with 0":             {script: "merge-candidate", wording: wording, step: "done", title: "Release 1.4", text: "It brings\nthe search."},
		"it fails":                   {script: "merge-candidate", wording: wording, code: 1, step: "blocked"},
		"it cannot":                  {script: "merge-candidate", wording: wording, code: 75, step: "blocked"},
		"the file is blank":          {script: "merge-candidate", wording: " \n\n", step: "done"},
		"blank lines come first":     {script: "merge-candidate", wording: "\n \n  Release 1.4  \n", step: "done", title: "Release 1.4"},
		"a later step writes it":     {script: "merge-candidate", wording: wording, later: "Release 1.5\n", step: "done", title: "Release 1.5"},
		"it asks for an action":      {script: "merge-candidate", wording: wording, action: action, step: "merge", title: "Release 1.4", text: "It brings\nthe search."},
		"the action does not fit":    {script: "merge-candidate", wording: wording, action: "kind = \"do\"\n", step: "blocked"},
		"the script is of a gate":    {script: "integration", wording: wording, step: "done"},
		"a later file holds nothing": {script: "merge-candidate", wording: wording, later: "\n", step: "done", title: "Release 1.4", text: "It brings\nthe search."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, manned(loaded(t, factoryDir)))
			w.words(c.script, c.wording)
			if c.later != "" {
				w.words("land", c.later)
			}
			if c.action != "" {
				w.asksIn(c.script, c.action)
			}
			w.exits(c.script, c.code)
			w.create("sto_1", Created{Title: "one"})
			w.until(task, c.step)
			it := w.item(task)
			if it.Title != c.title || it.Text != c.text {
				t.Fatalf("it is named %q with the text %q\n%s", it.Title, it.Text, w.history(task))
			}
			if asks := c.action != "" && c.title != ""; (it.Call != nil) != asks {
				t.Fatalf("its open action is %+v", it.Call)
			}
			if c.step == "done" && (it.Results["integration#0"].Verdict != Passed || w.ran("integration") != 1) {
				t.Fatalf("the gate ran %d times, and its result is %+v", w.ran("integration"), it.Results)
			}
			if it.Call != nil {
				events, err := w.store.Read(0)
				w.must(err)
				made := events[slices.IndexFunc(events, func(e ledger.Event) bool { return e.Subject == task })].Sequence
				w.refused(w.book.RewordSince(task, made, Created{Title: "another"}, owner), "was changed since this was asked")
			}
		})
	}
}

func TestAStoryIsNotNamedByItsScript(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "pr"))
	w.words("pr", "Another\n\nAnother text\n")
	w.create("sto_1", Created{Title: "one", Text: "its text"})
	w.settle()
	w.went("sto_1", "pr stuck blocked")
	if it := w.item("sto_1"); it.Title != "one" || it.Text != "its text" || !strings.Contains(it.Last.Reason, "sto_1 cannot be given a title by its script: only a task can") {
		t.Fatalf("it is %q with the text %q, and stopped with %q", it.Title, it.Text, it.Last.Reason)
	}
}
