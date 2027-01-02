package host

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const gaveItBack = "it is passed over for now: "

const asksOutside = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + onlyRule

func (w *trial) servesAlone() {
	w.t.Helper()
	w.checkPasses()
	must(w.t, w.noteCheck())
	held, err := w.lock()
	must(w.t, err)
	w.t.Cleanup(func() { held.Close() })
}

func (w *trial) besideServe() Status {
	w.t.Helper()
	other, err := Open(w.Root)
	must(w.t, err)
	defer other.Close()
	s, err := other.Status(w.t.Context())
	must(w.t, err)
	return s
}

func (w *trial) waitsWith(when, id, want string) {
	w.t.Helper()
	s := w.besideServe()
	if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && l.What == want }) {
		w.t.Errorf("%s %s does not wait with %q: %+v", when, id, want, s.Waits)
	}
}

func (w *trial) worksOn(id string) engine.Action {
	w.t.Helper()
	return w.dueOf(func(a engine.Action) bool { return a.Item == id && a.Works() })
}

func (w *trial) givesBackNow(a engine.Action, why string) {
	w.t.Helper()
	w.givenBack(refusal{a.Item, a.Step, w.me()}, engine.Report{Lost: why})
	w.goes("given back", a, "", gaveItBack+why)
}

func (w *trial) asksAbout(id string) engine.Action {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "asked"}, ann))
	w.recorded(id)
	ask := w.begin(id, worker)
	must(w.t, w.Book.Finish(ask.Answer(engine.Passed, ""), satelle))
	return w.dueOf(func(a engine.Action) bool { return a.Item == id && a.Kind == engine.KindCheck })
}

func TestStatusOfAMachineAloneGivesTheReasonOfTheLastTryOfItsServe(t *testing.T) {
	ownFolder(t)
	proc(t)
	const outside = "gate asked waits for an answer from outside, and nobody looks for it: "
	w := withAgents(t)
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	w.put(map[string]string{
		"workflows/written.toml": "name = \"written\"\nstart = \"first\"\n[steps.first]\nagent = \"writer\"\nskill = \"write-article\"\n" + last,
		"workflows/asked.toml":   "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\n" + last,
		"workflows/rules.toml":   asksOutside})
	w.story("sto_1", "child")
	w.recorded("sto_1")
	must(t, w.Book.Create("sto_written", engine.Created{Title: "written", Repository: "child", Workflow: "written"}, ann))
	w.recorded("sto_written")
	look := w.asksAbout("sto_asked")
	w.servesAlone()

	w.givesBackNow(w.worksOn("sto_1"), "the remote does not answer")
	w.waitsWith("once it was given back", "sto_1", gaveItBack+"the remote does not answer")

	w.able.found[repositoryOf("child")] = finding{until: time.Now().Add(time.Hour), fault: "it is gone", at: time.Now()}
	w.goes("a look that lacks something", look, "", nobody)
	w.waitsWith("with what only serve knows", "sto_asked", outside+nobody+"it has not got "+repositoryOf("child")+": it is gone")
	delete(w.able.found, repositoryOf("child"))
	w.goes("a look again", look, w.me(), "")

	now := time.Now()
	w.recall(now)
	(&member{trial: w}).memory(now, 6, 0)
	const short = "it is short of memory: free memory is 6% and the least is 30%"
	w.goes("a look without memory", look, "", short)
	w.waitsWith("short of memory", "sto_asked", outside+short)
	if s := w.besideServe(); slices.ContainsFunc(s.Places, func(l Line) bool { return l.Item == "sto_asked" }) {
		t.Errorf("a look waits for a place: %+v", s.Places)
	}

	program, err := os.Executable()
	must(t, err)
	sh, err := w.shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	must(t, err)
	limit := engine.Limit{Account: engine.Account{Agent: "writer", Program: "claude", Model: "writer-model"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
	written := w.worksOn("sto_written")
	if _, err := sh.loop.Author(written); err == nil {
		t.Fatal("an agent at its limit is an author")
	}
	w.waitsWith("at the limit of its agent", "sto_written", "agent writer is at its limit until "+limit.Until.Local().Format(time.RFC3339))
	written.Agent = "nobody"
	_, unread := sh.loop.Author(written)
	if unread == nil {
		t.Fatal("an agent that is not there is an author")
	}
	w.waitsWith("once its agent cannot be read", "sto_written", unread.Error())
}

func TestStatusGivesNoReasonOfAnEarlierVisitAttemptOrRevision(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*trial){
		"a later visit": func(w *trial) {
			must(w.t, w.Book.Move("sto_1", "aside", "", "stop", ann))
			must(w.t, w.Book.Move("sto_1", "first", "", "go on", ann))
		},
		"a later attempt": func(w *trial) {
			w.begin("sto_1", worker)
			must(w.t, w.Book.Lapse("sto_1", worker, "", satelle))
		},
		"a later revision": func(w *trial) { must(w.t, w.Book.Revise("sto_1", engine.Revision{ID: "later"}, satelle)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSmall(t)
			w.put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.aside]\npark = true\n[steps.last]\nend = true\n" +
				"[[route]]\nfrom = [\"first\"]\nto = \"aside\"\n[[route]]\nfrom = [\"aside\"]\nto = \"first\"\n"})
			w.story("sto_1", "child")
			w.recorded("sto_1")
			w.servesAlone()
			before := w.worksOn("sto_1")
			w.givesBackNow(before, "the remote does not answer")
			w.waitsWith("before", "sto_1", gaveItBack+"the remote does not answer")
			change(w)
			if nowOf(w.worksOn("sto_1")) == nowOf(before) {
				t.Fatal("the piece of work is the one of before")
			}
			if s := w.besideServe(); len(s.Waits) != 1 || strings.Contains(s.Waits[0].What, "does not answer") {
				t.Errorf("status says %+v", s.Waits)
			}
		})
	}
	t.Run("a serve that ended", func(t *testing.T) {
		t.Parallel()
		w := newSmall(t)
		w.apply()
		w.story("sto_1", "child")
		w.recorded("sto_1")
		w.checkPasses()
		w.givesBackNow(w.worksOn("sto_1"), "the remote does not answer")
		w.waitsWith("while no serve runs", "sto_1", "is due, and serve is not running")
	})
}

func TestNoSecretIsInTheReasonThatServeKeepsForStatus(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.apply()
	w.story("sto_1", "child")
	w.recorded("sto_1")
	w.servesAlone()
	const value = "s3cret-of-the-kept-reason"
	conceal(value)
	w.givesBackNow(w.worksOn("sto_1"), "no answer to "+value)
	if kept := read(t, w.runtime(), reasonsFile); strings.Contains(kept, value) || !strings.Contains(kept, hidden) {
		t.Errorf("the file holds %s", kept)
	}
	w.waitsWith("with a secret in it", "sto_1", gaveItBack+"no answer to "+hidden)
}
