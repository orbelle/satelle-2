package host

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAPersonMayDoEveryActAndAnAgentOrScriptOnlyItsPart(t *testing.T) {
	acts := []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "seen", "explain", "setting", "start", "serve",
		"message write", "message ask", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hand-back", "lead", "hold", "reply", "action pass", "action take-back", "finding settle", "machine changed", "exception begin", "exception end"}
	for _, c := range []struct {
		who  string
		call Caller
		may  []string
	}{
		{"a person", Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindPerson}}, acts},
		{"an orchestrator's agent", Caller{Actor: engine.Actor{Name: "claude", Kind: ledger.KindAgent}}, []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "setting", "start", "serve",
			"message write", "message ask", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hand-back", "lead", "hold", "reply", "action pass", "action take-back", "finding settle", "machine changed", "exception end"}},
		{"the agent of a step that acts as the orchestrator", Caller{Actor: engine.Actor{Name: "steward", Kind: ledger.KindAgent, StandsIn: &engine.StandsIn{Item: "sto_1"}}, Inside: ofAgent},
			[]string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "setting", "start",
				"message write", "message read", "message receive", "message take", "message sent", "message delivered", "message failed", "raise", "hold", "reply", "action pass", "action take-back", "finding settle", "machine changed", "exception end"}},
		{"a script of a step", Caller{Actor: satelle, Inside: ofScript}, []string{"apply", "story new", "request", "story revise",
			"message receive", "message take", "message sent", "message delivered", "message failed"}},
		{"a script of a step that allows trials", Caller{Actor: satelle, Inside: ofScript, Trials: true}, []string{"trial", "move", "apply", "story new", "request", "story revise",
			"message receive", "message take", "message sent", "message delivered", "message failed"}},
		{"a script of a trial", Caller{Actor: satelle, Inside: ofScript, OfTrial: true}, []string{"story new", "request", "story revise"}},
		{"a script of a gate", Caller{Actor: satelle, Inside: ofGate}, nil},
		{"a script of a gate at such a step", Caller{Actor: satelle, Inside: ofGate, Trials: true}, nil},
		{"an agent of a step", Caller{Actor: engine.Actor{Name: ofAgent, Kind: ledger.KindAgent}, Inside: ofAgent}, []string{"raise"}},
		{"an agent at such a step", Caller{Actor: engine.Actor{Name: ofAgent, Kind: ledger.KindAgent}, Inside: ofAgent, Trials: true}, []string{"raise"}},
	} {
		if err := MayAct(c.call, "finding new"); (err == nil) != (c.call.Inside == ofAgent) {
			t.Errorf("%s and finding new: %v", c.who, err)
		}
		for _, act := range acts {
			if err := MayAct(c.call, act); (err == nil) != slices.Contains(c.may, act) {
				t.Errorf("%s and %s: %v", c.who, act, err)
			}
		}
	}
}

func TestAConfigurationThatCannotBeReadIsNoMissingRole(t *testing.T) {
	w := newTrial(t)
	_, err := w.Caller(t.Context(), "answer")
	holds(t, err, "nothing is applied yet")
	w.apply()
	source, _ := w.source()
	must(t, os.Remove(filepath.Join(w.runtime("commits", source), configFile)))
	_, err = w.Caller(t.Context(), "answer")
	holds(t, err, configFile)
	if by, err := w.Caller(t.Context(), "apply"); err != nil || by.Kind != ledger.KindPerson {
		t.Errorf("a person cannot apply the repair: %v", err)
	}
}

func TestTheItemOfACallerIsReadFromWhatItsKeeperRegistered(t *testing.T) {
	f := &Factory{Root: t.TempDir()}
	for _, name := range []string{"SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Setenv(name, "")
	}
	for _, kind := range []string{ofScript, ofAgent} {
		for _, item := range []string{"sto_1", ""} {
			file, _, err := f.registered(kind, item)
			must(t, err)
			must(t, register(file))
			want := file
			if item == "" {
				want = ""
			}
			if inside, got, run, err := f.inside(); err != nil || inside != kind || got != item || run != want {
				t.Errorf("it is inside %q of %q, proven by %q, and not %s of %q, proven by %q: %v", inside, got, run, kind, item, want, err)
			}
			must(t, os.Remove(file))
		}
	}
}

func TestACallerIsKnownByItsMarkEvenOutsideTheProcessTree(t *testing.T) {
	f := &Factory{Root: t.TempDir()}
	for _, c := range []struct{ item, gate, session, want string }{
		{"", "", "", ""}, {"sto_1", "", "", ofScript}, {"sto_1", "g", "", ofGate}, {"sto_1", "g", "s", ofAgent}, {"", "", "s", ofAgent},
	} {
		t.Setenv("SATELLE_ITEM", c.item)
		t.Setenv("SATELLE_GATE", c.gate)
		t.Setenv("SATELLE_SESSION", c.session)
		if got, item, run, err := f.inside(); err != nil || run != "" || got != c.want || item != c.item {
			t.Errorf("item %q and session %q are inside %q, and not %q", c.item, c.session, got, c.want)
		}
	}
}

func TestOnlyTheAgentOfAStepWithTheKeyIsTakenForTheOrchestrator(t *testing.T) {
	w := newTrial(t)
	w.edit(configFile, "[machine]\n", "[session]\ngone_after = \"1h\"\nyields_after = \"1h\"\n[machine]\n")
	write(t, filepath.Join(w.Root, folder, "workflows/steering.toml"), `name = "steering"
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
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"steer\"\nworkflow = \"steering\"\n\n[depends]")
	git(t, w.Root, "add", "--all")
	w.allows("look", "")
	must(t, w.Book.Create("sto_1", engine.Created{Title: "steer", Category: "steer", Repository: "child"}, ann))
	source, err := w.source()
	must(t, err)
	file := filepath.Join(t.TempDir(), "story.toml")
	write(t, file, "title = \"Try\"\ncategory = \"steer\"\nrepository = \"child\"\n")
	tried, _, err := w.NewTrial(t.Context(), file, source, Caller{Actor: ann})
	must(t, err)
	outside, err := w.Raise(engine.Raising{Kind: engine.KindBlocker, Wrong: "No quill", Mends: "a quill"}, 0, engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)

	var asked []string
	var mu sync.Mutex
	taken := func(what string, want bool) {
		by, err := w.caller()
		if err != nil || by.Orchestrates() != want || (MayAct(by, "move") == nil) != want || MayAct(by, "raise") != nil && by.Inside == ofAgent {
			t.Errorf("%s is taken for %+v: %v", what, by, err)
		}
	}
	runs := runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
		mu.Lock()
		defer mu.Unlock()
		what := a.Item + " " + a.Step + "/" + a.Gate
		asked = append(asked, what)
		for name, value := range map[string]string{"SATELLE_ITEM": a.Item, "SATELLE_STEP": a.Step, "SATELLE_GATE": a.Gate, "SATELLE_SESSION": a.Session} {
			t.Setenv(name, value)
		}
		taken(what+" that only says so", false)
		file, _, err := w.registered(ofAgent, a.Item)
		if err != nil {
			return engine.Report{}, err
		}
		if err := register(file); err != nil {
			return engine.Report{}, err
		}
		defer os.Remove(file)
		taken(what, what == "sto_1 steer/")
		t.Setenv("SATELLE_SESSION", newUUID())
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
	agents := w.runner(runs)
	loop := engine.Loop{Book: w.Book, By: satelle, Worker: w.me(), Revisions: w.Factory, Every: 5 * time.Millisecond, Tell: func(s string) { t.Log(s) },
		NewID: func() (string, error) { return w.NewID("tsk") },
		Author: func(a engine.Action) (engine.Author, error) {
			return engine.Author{Session: newUUID(), Agent: "writer", Family: "claude"}, nil
		},
		Runners: map[engine.Kind]engine.Runner{engine.KindAgent: agents, engine.KindCold: agents}}
	must(t, loop.Settle(t.Context()))
	for _, at := range []string{"sto_1 steer/", "sto_1 steer/facts", "sto_1 look/", tried + " steer/"} {
		if !slices.Contains(asked, at) {
			t.Errorf("nobody was asked at %s, but at %q", at, asked)
		}
	}
}
