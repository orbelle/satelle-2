package driver

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	remote "github.com/orbelle/satelle/v2/pool"
)

type lapseRefusingLedger struct {
	Ledger
	refuse error
	causes []string
}

func (l *lapseRefusingLedger) Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error) {
	l.causes = append(l.causes, cause)
	if cause == factory.LapseBlocked {
		return false, l.refuse
	}
	return false, nil
}

func TestAC2ABlockedHoldFallsBackToAnEndedLapseOnlyWhenTheLedgerDoesNotKnowTheCause(t *testing.T) {
	cases := []struct {
		name     string
		refuse   error
		fallback bool
	}{
		{"a local ledger that does not know the cause", fmt.Errorf("%w %q", factory.ErrUnknownLapseCause, factory.LapseBlocked), true},
		{"a hub that does not know the cause", remote.RemoteError{StatusCode: http.StatusBadRequest, Message: fmt.Sprintf("%s %q", factory.ErrUnknownLapseCause, factory.LapseBlocked)}, true},
		{"a fence", fmt.Errorf("%w: sto_x epoch 2 is not a dispatched lease", factory.ErrFenced), false},
		{"a hub that is unreachable", fmt.Errorf("%w: connection refused", hub.ErrUnreachable), false},
		{"a hub that is down", fmt.Errorf("%w: %w", hub.ErrUnreachable, remote.RemoteError{StatusCode: http.StatusServiceUnavailable, Message: "unknown lapse cause \"blocked\""}), false},
		{"a hub that forbids it", remote.RemoteError{StatusCode: http.StatusForbidden, Message: "principal lacks role driver"}, false},
		{"a hub in conflict", remote.RemoteError{StatusCode: http.StatusConflict, Message: "stale head"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := &lapseRefusingLedger{refuse: c.refuse}
			d := &Driver{Control: t.TempDir(), Log: &bytes.Buffer{}, Factory: l}
			d.abandoner("sto_x", 2, 1)(factory.LapseBlocked, "the worktree is blocked", map[string]any{"paths": []string{"README.md"}})
			want := []string{factory.LapseBlocked}
			if c.fallback {
				want = append(want, factory.LapseEnded)
			}
			if fmt.Sprint(l.causes) != fmt.Sprint(want) {
				t.Fatalf("AC2: %s: lapses %v, want %v\n%s", c.name, l.causes, want, d.Log)
			}
		})
	}
}
