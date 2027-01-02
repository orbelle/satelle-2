package work_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const asksOutside = "[gates.asked]\nask = \"small\"\nanswer = \"small\"\n" + hosttest.OnlyRule

func TestStatusOfAMachineAloneGivesTheReasonOfTheLastTryOfItsServe(t *testing.T) {
	hosttest.OwnFolder(t)
	hosttest.Proc(t)
	const outside = "gate asked waits for an answer from outside, and nobody looks for it: "
	w := hosttest.WithAgents(t)
	const last = "pass = \"last\"\n[steps.last]\nend = true\n"
	w.Put(map[string]string{
		"workflows/written.toml": "name = \"written\"\nstart = \"first\"\n[steps.first]\nagent = \"writer\"\nskill = \"write-article\"\n" + last,
		"workflows/asked.toml":   "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\n" + last,
		"workflows/rules.toml":   asksOutside})
	w.Story("sto_1", "child")
	w.Recorded("sto_1")
	hosttest.Must(t, w.Book.Create("sto_written", engine.Created{Title: "written", Repository: "child", Workflow: "written"}, hosttest.Ann))
	w.Recorded("sto_written")
	look := w.AsksAbout("sto_asked")
	w.ServesAlone()

	w.GivesBackNow(w.WorksOn("sto_1"), "the remote does not answer")
	w.WaitsWith("once it was given back", "sto_1", hosttest.GaveItBack+"the remote does not answer")

	w.Able.Found[factory.RepositoryOf("child")] = factory.Found{Until: time.Now().Add(time.Hour), Fault: "it is gone", At: time.Now()}
	w.GoesAs("a look that lacks something", look, "", factory.Nobody)
	w.WaitsWith("with what only serve knows", "sto_asked", outside+factory.Nobody+"it has not got "+factory.RepositoryOf("child")+": it is gone")
	delete(w.Able.Found, factory.RepositoryOf("child"))
	w.GoesAs("a look again", look, w.Me(), "")

	now := time.Now()
	w.Recall(now)
	(&hosttest.Member{Trial: w}).Memory(now, 6, 0)
	const short = "it is short of memory: free memory is 6% and the least is 30%"
	w.GoesAs("a look without memory", look, "", short)
	w.WaitsWith("short of memory", "sto_asked", outside+short)
	if s := w.BesideServe(); slices.ContainsFunc(s.Places, func(l factory.Line) bool { return l.Item == "sto_asked" }) {
		t.Errorf("a look waits for a place: %+v", s.Places)
	}

	program, err := os.Executable()
	hosttest.Must(t, err)
	sh, err := w.Shift(t.Context(), program, "satelle 2.9.1", func(string) {})
	hosttest.Must(t, err)
	limit := engine.Limit{Account: engine.Account{Agent: "writer", Program: "claude", Model: "writer-model"}, Until: time.Now().Add(time.Hour)}
	w.Book.View(func(_ engine.Applied, state engine.State) { state.Limits[limit.Account] = limit })
	written := w.WorksOn("sto_written")
	if _, err := sh.Loop.Author(written); err == nil {
		t.Fatal("an agent at its limit is an author")
	}
	w.WaitsWith("at the limit of its agent", "sto_written", "agent writer is at its limit until "+limit.Until.Local().Format(time.RFC3339))
	written.Agent = "nobody"
	_, unread := sh.Loop.Author(written)
	if unread == nil {
		t.Fatal("an agent that is not there is an author")
	}
	w.WaitsWith("once its agent cannot be read", "sto_written", unread.Error())
}

func TestStatusGivesNoReasonOfAnEarlierVisitAttemptOrRevision(t *testing.T) {
	testutil.Beside(t)
	for name, change := range map[string]func(*hosttest.Trial){
		"a later visit": func(w *hosttest.Trial) {
			hosttest.Must(w.T, w.Book.Move("sto_1", "aside", "", "stop", hosttest.Ann))
			hosttest.Must(w.T, w.Book.Move("sto_1", "first", "", "go on", hosttest.Ann))
		},
		"a later attempt": func(w *hosttest.Trial) {
			w.Begin("sto_1", factory.Worker)
			hosttest.Must(w.T, w.Book.Lapse("sto_1", factory.Worker, "", factory.Satelle))
		},
		"a later revision": func(w *hosttest.Trial) {
			hosttest.Must(w.T, w.Book.Revise("sto_1", engine.Revision{ID: "later"}, factory.Satelle))
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.Put(map[string]string{"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.aside]\npark = true\n[steps.last]\nend = true\n" +
				"[[route]]\nfrom = [\"first\"]\nto = \"aside\"\n[[route]]\nfrom = [\"aside\"]\nto = \"first\"\n"})
			w.Story("sto_1", "child")
			w.Recorded("sto_1")
			w.ServesAlone()
			before := w.WorksOn("sto_1")
			w.GivesBackNow(before, "the remote does not answer")
			w.WaitsWith("before", "sto_1", hosttest.GaveItBack+"the remote does not answer")
			change(w)
			if work.NowOf(w.WorksOn("sto_1")) == work.NowOf(before) {
				t.Fatal("the piece of work is the one of before")
			}
			if s := w.BesideServe(); len(s.Waits) != 1 || strings.Contains(s.Waits[0].What, "does not answer") {
				t.Errorf("status says %+v", s.Waits)
			}
		})
	}
	t.Run("a serve that ended", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewSmall(t)
		w.ApplyNow()
		w.Story("sto_1", "child")
		w.Recorded("sto_1")
		w.CheckPasses()
		w.GivesBackNow(w.WorksOn("sto_1"), "the remote does not answer")
		w.WaitsWith("while no serve runs", "sto_1", "is due, and serve is not running")
	})
}

func TestNoSecretIsInTheReasonThatServeKeepsForStatus(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	w.Recorded("sto_1")
	w.ServesAlone()
	const value = "s3cret-of-the-kept-reason"
	factory.Conceal(value)
	w.GivesBackNow(w.WorksOn("sto_1"), "no answer to "+value)
	if kept := hosttest.Read(t, w.Runtime(), work.ReasonsFile); strings.Contains(kept, value) || !strings.Contains(kept, factory.Hidden) {
		t.Errorf("the file holds %s", kept)
	}
	w.WaitsWith("with a secret in it", "sto_1", hosttest.GaveItBack+"no answer to "+factory.Hidden)
}
