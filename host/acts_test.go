package host

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAPersonMayDoEveryActAndAnAgentOrScriptOnlyItsPart(t *testing.T) {
	acts := []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "answer", "seen", "explain", "setting", "start", "serve",
		"message write", "message receive", "message take", "message sent", "message delivered", "message failed", "raise"}
	for _, c := range []struct {
		who  string
		call Caller
		may  []string
	}{
		{"a person", Caller{Actor: engine.Actor{Name: "ann", Kind: ledger.KindPerson}}, acts},
		{"an orchestrator's agent", Caller{Actor: engine.Actor{Name: "claude", Kind: ledger.KindAgent}}, []string{"message tell", "message answer", "message decline", "trial", "apply", "story new", "request", "story revise", "story tag", "story contributor", "move", "adopt", "setting", "start", "serve",
			"message write", "message receive", "message take", "message sent", "message delivered", "message failed", "raise"}},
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
	for _, item := range []string{"sto_1", ""} {
		file, _, err := f.registered(ofScript, item)
		must(t, err)
		must(t, register(file))
		if inside, got, _, err := f.inside(); err != nil || inside != ofScript || got != item {
			t.Errorf("it is inside %q of %q, and not of %q: %v", inside, got, item, err)
		}
		must(t, os.Remove(file))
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
		if got, item, proven, err := f.inside(); err != nil || proven || got != c.want || item != c.item {
			t.Errorf("item %q and session %q are inside %q, and not %q", c.item, c.session, got, c.want)
		}
	}
}
