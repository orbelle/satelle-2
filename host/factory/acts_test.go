package factory_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAPersonMayDoEveryActAndAnAgentOrScriptOnlyItsPart(t *testing.T) {
	acts := []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "seen", "explain", "setting", "start", "serve",
		"message write", "message ask", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hand-back", "lead", "hold", "reply", "action pass", "finding settle", "machine changed", "exception begin", "exception end"}
	for _, c := range []struct {
		who  string
		call factory.Caller
		may  []string
	}{
		{"a person", factory.Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindPerson}}, acts},
		{"an orchestrator's agent", factory.Caller{Actor: engine.Actor{Name: "claude", Kind: ledger.KindAgent}}, []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "seen", "setting", "start", "serve",
			"message write", "message ask", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hand-back", "lead", "hold", "reply", "action pass", "finding settle", "machine changed", "exception end"}},
		{"the agent of a step that acts as the orchestrator", factory.Caller{Actor: engine.Actor{Name: "steward", Kind: ledger.KindAgent, StandsIn: &engine.StandsIn{Item: "sto_1"}}, Inside: factory.OfAgent},
			[]string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "seen", "setting", "start",
				"message write", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hold", "reply", "action pass", "finding settle", "machine changed", "exception end"}},
		{"a script of a step", factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript}, []string{"apply", "story new", "request", "story revise",
			"message receive", "message take", "message sent", "message delivered", "message failed"}},
		{"a script of a step that allows trials", factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, Trials: true}, []string{"trial", "move", "apply", "story new", "request", "story revise",
			"message receive", "message take", "message sent", "message delivered", "message failed"}},
		{"a script of a trial", factory.Caller{Actor: factory.Satelle, Inside: factory.OfScript, OfTrial: true}, []string{"story new", "request", "story revise"}},
		{"a script of a gate", factory.Caller{Actor: factory.Satelle, Inside: factory.OfGate}, nil},
		{"a script of a gate at such a step", factory.Caller{Actor: factory.Satelle, Inside: factory.OfGate, Trials: true}, nil},
		{"an agent of a step", factory.Caller{Actor: engine.Actor{Name: factory.OfAgent, Kind: ledger.KindAgent}, Inside: factory.OfAgent}, []string{"raise"}},
		{"an agent at such a step", factory.Caller{Actor: engine.Actor{Name: factory.OfAgent, Kind: ledger.KindAgent}, Inside: factory.OfAgent, Trials: true}, []string{"raise"}},
	} {
		if err := factory.MayAct(c.call, "finding new"); (err == nil) != (c.call.Inside == factory.OfAgent) {
			t.Errorf("%s and finding new: %v", c.who, err)
		}
		for _, act := range acts {
			if err := factory.MayAct(c.call, act); (err == nil) != slices.Contains(c.may, act) {
				t.Errorf("%s and %s: %v", c.who, act, err)
			}
		}
	}
}

func TestAConfigurationThatCannotBeReadIsNoMissingRole(t *testing.T) {
	w := hosttest.NewTrial(t)
	_, err := w.Caller(t.Context(), "answer")
	hosttest.Holds(t, err, "nothing is applied yet")
	w.ApplyNow()
	source, _ := w.Source()
	hosttest.Must(t, os.Remove(filepath.Join(w.Runtime("commits", source), factory.ConfigFile)))
	_, err = w.Caller(t.Context(), "answer")
	hosttest.Holds(t, err, factory.ConfigFile)
	if by, err := w.Caller(t.Context(), "apply"); err != nil || by.Kind != ledger.KindPerson {
		t.Errorf("a person cannot apply the repair: %v", err)
	}
}

func TestTheItemOfACallerIsReadFromWhatItsKeeperRegistered(t *testing.T) {
	f := &factory.Factory{Root: t.TempDir()}
	for _, name := range []string{"SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Setenv(name, "")
	}
	for _, kind := range []string{factory.OfScript, factory.OfAgent} {
		for _, item := range []string{"sto_1", ""} {
			file, _, err := f.Registered(kind, item)
			hosttest.Must(t, err)
			hosttest.Must(t, factory.Register(file))
			want := file
			if item == "" {
				want = ""
			}
			if inside, got, run, err := f.Inside(); err != nil || inside != kind || got != item || run != want {
				t.Errorf("it is inside %q of %q, proven by %q, and not %s of %q, proven by %q: %v", inside, got, run, kind, item, want, err)
			}
			hosttest.Must(t, os.Remove(file))
		}
	}
}

func TestACallerIsKnownByItsMarkEvenOutsideTheProcessTree(t *testing.T) {
	f := &factory.Factory{Root: t.TempDir()}
	for _, c := range []struct{ item, gate, session, want string }{
		{"", "", "", ""}, {"sto_1", "", "", factory.OfScript}, {"sto_1", "g", "", factory.OfGate}, {"sto_1", "g", "s", factory.OfAgent}, {"", "", "s", factory.OfAgent},
	} {
		t.Setenv("SATELLE_ITEM", c.item)
		t.Setenv("SATELLE_GATE", c.gate)
		t.Setenv("SATELLE_SESSION", c.session)
		if got, item, run, err := f.Inside(); err != nil || run != "" || got != c.want || item != c.item {
			t.Errorf("item %q and session %q are inside %q, and not %q", c.item, c.session, got, c.want)
		}
	}
}

func TestOnlyTheAgentOfAStepWithTheKeyIsTakenForTheOrchestrator(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n[machine]\n")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows/steering.toml"), `name = "steering"
start = "steer"

[steps.steer]
agent = "writer"
prime = true
orchestrates = true
gates = ["facts"]
pass = "look"

[steps.look]
agent = "writer"
prime = true
pass = "over"

[steps.over]
end = true
`)
	w.Edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"steer\"\nworkflow = \"steering\"\n\n[depends]")
	hosttest.Git(t, w.Root, "add", "--all")
	w.Allows("look", "")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "steer", Category: "steer", Repository: "child"}, hosttest.Ann))
	source, err := w.Source()
	hosttest.Must(t, err)
	file := filepath.Join(t.TempDir(), "story.toml")
	hosttest.Write(t, file, "title = \"Try\"\ncategory = \"steer\"\nrepository = \"child\"\n")
	tried, _, err := w.NewTrial(t.Context(), file, source, factory.Caller{Actor: hosttest.Ann})
	hosttest.Must(t, err)
	outside, err := w.Raise(engine.Raising{Kind: engine.KindBlocker, Wrong: "No quill", Mends: "a quill"}, 0, engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	hosttest.Must(t, err)

	var asked []string
	var mu sync.Mutex
	taken := func(what string, want bool) {
		by, err := w.CallerHere()
		if err != nil || by.Orchestrates() != want || (factory.MayAct(by, "move") == nil) != want || factory.MayAct(by, "raise") != nil && by.Inside == factory.OfAgent {
			t.Errorf("%s is taken for %+v: %v", what, by, err)
		}
	}
	runs := work.Runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
		mu.Lock()
		defer mu.Unlock()
		what := a.Item + " " + a.Step + "/" + a.Gate
		asked = append(asked, what)
		for name, value := range map[string]string{"SATELLE_ITEM": a.Item, "SATELLE_STEP": a.Step, "SATELLE_GATE": a.Gate, "SATELLE_SESSION": a.Session} {
			t.Setenv(name, value)
		}
		taken(what+" that only says so", false)
		file, _, err := w.Registered(factory.OfAgent, a.Item)
		if err != nil {
			return engine.Report{}, err
		}
		if err := factory.Register(file); err != nil {
			return engine.Report{}, err
		}
		defer os.Remove(file)
		taken(what, what == "sto_1 steer/")
		t.Setenv("SATELLE_SESSION", factory.NewUUID())
		taken(what+" with another session", false)
		if what == tried+" steer/" {
			said := cloud.Raise{Kind: engine.KindLimit, Wrong: "No ink", Mends: "ink", Agent: a.Agent, Session: a.Session, Same: outside}
			if _, err := w.RaiseFromAgent(t.Context(), a.Item, said); err == nil || !strings.Contains(err.Error(), "joins nothing outside of it") {
				t.Errorf("a trial joins a blocker of the factory: %v", err)
			}
			said.Same = 0
			if _, err := w.RaiseFromAgent(t.Context(), a.Item, said); err != nil {
				t.Errorf("a trial raises none of its own: %v", err)
			}
		}
		return engine.Report{Verdict: engine.Passed, Reason: "fine", Session: a.Session}, nil
	})
	agents := w.Runner(runs)
	loop := engine.Loop{Book: w.Book, By: factory.Satelle, Worker: w.Me(), Revisions: w.Factory, Every: 5 * time.Millisecond, Tell: func(s string) { t.Log(s) },
		NewID: func() (string, error) { return w.NewID("tsk") },
		Author: func(a engine.Action) (engine.Author, error) {
			return engine.Author{Session: factory.NewUUID(), Agent: "writer", Family: "claude"}, nil
		},
		Runners: map[engine.Kind]engine.Runner{engine.KindAgent: agents, engine.KindCold: agents}}
	hosttest.Must(t, loop.Settle(t.Context()))
	for _, at := range []string{"sto_1 steer/", "sto_1 steer/facts", "sto_1 look/", tried + " steer/"} {
		if !slices.Contains(asked, at) {
			t.Errorf("nobody was asked at %s, but at %q", at, asked)
		}
	}
}

func TestAMachineForWorkDoesNothingThatIsLeftToAPerson(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	user, err := factory.Username()
	hosttest.Must(t, err)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "asks.toml"), "name = \"asks\"\nstart = \"first\"\n[steps.first]\ngates = [\"liked\"]\npass = \"last\"\n[steps.last]\nend = true\n")
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[gates.liked]\nperson = \"owner\"\n"+hosttest.OnlyRule)
	w.ConfigWith(fmt.Sprintf("[people]\n%q = [\"owner\"]\n[actions]\nfirst = \"orchestrator\"\n[apply]\nworkflow = \"small\"\nby = [\"owner\"]\n", user))
	person := engine.Actor{Name: user, Kind: ledger.KindPerson, Roles: []string{"owner", engine.Orchestrator}}
	_, err = w.Apply(t.Context(), factory.Caller{Actor: person}, hosttest.AsFirst)
	hosttest.Must(t, err)
	m := s.Member(w, false)
	_, err = m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, person))
	action, err := w.Book.Ask("sto_1", engine.Call{Kind: engine.CallDo, Title: "Pay", Reason: "it costs", Steps: []string{"pay"}}, person)
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Release(action, "the card", person))
	hosttest.Must(t, w.Book.Create("sto_2", engine.Created{Title: "two", Repository: "child", Workflow: "asks"}, person))
	_, err = w.Made(t.Context(), "sto_2")
	hosttest.Must(t, err)
	w.Recorded("sto_2")
	w.Begin("sto_2", factory.Worker)

	s.WithOneKey(true, m)
	for _, act := range []string{"reply", "answer", "apply"} {
		_, err := m.Commanded(act)
		hosttest.Holds(t, err, act+" is refused here: ")
	}
	by, err := m.Caller(t.Context(), "answer")
	hosttest.Must(t, err)
	hosttest.Holds(t, w.Reply(action, engine.ReplyDone, "paid", by.Actor), "is only for the operator")
	for _, yes := range []bool{true, false} {
		hosttest.Holds(t, w.Answer("sto_2", "liked", yes, "it reads well", by.Actor), "gate liked is for the person owner to answer, and orchestrator is not")
	}
	by, err = m.Caller(t.Context(), "apply")
	hosttest.Must(t, err)
	_, err = w.Apply(t.Context(), by, hosttest.AsFirst)
	hosttest.Holds(t, err, "is applied, so this is not the first one")
	fresh := w.Clone()
	_, err = fresh.Apply(t.Context(), by, hosttest.AsFirst)
	hosttest.Holds(t, err, "in person, and orchestrator is not that person")
	_, err = fresh.Apply(t.Context(), factory.Caller{Actor: person}, hosttest.AsFirst)
	hosttest.Must(t, err)
	source, err := w.Source()
	hosttest.Must(t, err)
	hosttest.Must(t, os.Remove(filepath.Join(w.Runtime("commits", source), factory.ConfigFile)))
	_, err = w.Apply(t.Context(), by, factory.Exception{As: engine.AsRepair, Reason: "it cannot be read"})
	hosttest.Holds(t, err, "in person, and orchestrator is not that person")
}
