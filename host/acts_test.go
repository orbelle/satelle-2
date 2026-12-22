package host

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestWhoMayDoWhatFromTheCommandLine(t *testing.T) {
	acts := []string{"apply", "story new", "move", "adopt", "answer", "start", "serve"}
	for _, c := range []struct {
		who  string
		call Caller
		may  []string
	}{
		{"a person", Caller{engine.Actor{Name: "ann", Kind: ledger.KindPerson}, ""}, acts},
		{"an agent that a person runs", Caller{engine.Actor{Name: "claude", Kind: ledger.KindAgent}, ""}, []string{"story new", "move", "start"}},
		{"a script of a step", Caller{satelle, ofScript}, []string{"apply", "story new"}},
		{"an agent of a step", Caller{engine.Actor{Name: ofAgent, Kind: ledger.KindAgent}, ofAgent}, nil},
	} {
		for _, act := range acts {
			if err := MayAct(c.call, act); (err == nil) != slices.Contains(c.may, act) {
				t.Errorf("%s and %s: %v", c.who, act, err)
			}
		}
	}
}

func TestACallerIsKnownByItsMarkEvenOutsideTheProcessTree(t *testing.T) {
	f := &Factory{Root: t.TempDir()}
	for _, c := range []struct{ item, session, want string }{{"", "", ""}, {"sto_1", "", ofScript}, {"sto_1", "s", ofAgent}, {"", "s", ofAgent}} {
		t.Setenv("SATELLE_ITEM", c.item)
		t.Setenv("SATELLE_SESSION", c.session)
		if got := f.inside(); got != c.want {
			t.Errorf("item %q and session %q are inside %q, and not %q", c.item, c.session, got, c.want)
		}
	}
}
