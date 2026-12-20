package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1APendingApplyRefusedAtTheHubReachesTheJoinedDriverAsARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		err       error
		refused   bool
		unchanged bool
		gone      bool
	}{
		"already applied": {err: factory.RefusedPending(factory.ErrPolicyUnchanged), refused: true, unchanged: true},
		"refused":         {err: factory.RefusedPending(errors.New("bad policy")), refused: true},
		"nothing pending": {err: fmt.Errorf("apply: %w", factory.ErrNoPendingApply), gone: true},
	} {
		b, err := json.Marshal(Result{Refused: refusedPending(tc.err)})
		if err != nil {
			t.Fatal(err)
		}
		var r Result
		if err := json.Unmarshal(b, &r); err != nil || r.Refused == nil {
			t.Fatalf("%s: no refusal crossed the wire: %v", name, err)
		}
		got := r.Refused.Err()
		if errors.Is(got, factory.ErrPendingRefused) != tc.refused || errors.Is(got, factory.ErrPolicyUnchanged) != tc.unchanged ||
			errors.Is(got, factory.ErrNoPendingApply) != tc.gone {
			t.Fatalf("%s: the joined driver sees %v", name, got)
		}
	}
	if refusedPending(errors.New("the gates still run")) != nil || refusedPending(nil) != nil {
		t.Fatal("a wait or a success is reported as a refusal")
	}
}
