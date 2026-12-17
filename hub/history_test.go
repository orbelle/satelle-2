package hub

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC4AtAndPositionCheckOnAReducedHistoryAnswerAsOnTheFullChain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	if !reduced.Reduced() || len(reduced.Events) != 0 {
		t.Fatal("AC4: the reduced history holds the chain")
	}
	if at := At(full); at != At(reduced) || at.Head.Seq != full.Sequence || at.Head.Hash != full.Events[len(full.Events)-1].Hash {
		t.Fatalf("AC4: positions full %+v reduced %+v", At(full), At(reduced))
	}
	mid := full.Events[len(full.Events)/2]
	positions := []Position{
		At(full),
		{full.HubID, Head{mid.Sequence, mid.Hash}},
		{full.HubID, Head{1, full.Events[0].Hash}},
		{full.HubID, Head{}},
		{full.HubID, Head{mid.Sequence, full.Events[0].Hash}},
		{full.HubID, Head{full.Sequence + 1, mid.Hash}},
		{full.HubID, Head{0, mid.Hash}},
		{"another-hub", Head{mid.Sequence, mid.Hash}},
	}
	want := []error{nil, nil, nil, nil, ErrDiverged, ErrDiverged, ErrDiverged, ErrDiverged}
	for i, p := range positions {
		a, b := p.Check(full), p.Check(reduced)
		if !errors.Is(a, want[i]) || !errors.Is(b, want[i]) || (a == nil) != (b == nil) {
			t.Fatalf("AC4: %+v: full %v reduced %v, want %v", p, a, b, want[i])
		}
	}
}
