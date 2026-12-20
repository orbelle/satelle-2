package hub

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// AC2: a lease credential's request.ask is checked against the item and
// epoch the request is filed under (Ask.Item, and Ask.Epoch or the
// command's epoch), never the command's Item, which Apply ignores.
func TestScopePermitAsk(t *testing.T) {
	s := Scope{Item: "X", Epoch: 2}
	for name, c := range map[string]Command{
		"ask on its item and epoch":      {Op: "request.ask", Epoch: 2, Ask: &factory.AskFile{Item: "X", Epoch: 2}},
		"ask taking the command's epoch": {Op: "request.ask", Epoch: 2, Ask: &factory.AskFile{Item: "X"}},
	} {
		if err := s.Permit(c); err != nil {
			t.Errorf("AC2: %s: %v", name, err)
		}
	}
	for name, c := range map[string]Command{
		"no request":                     {Op: "request.ask", Item: "X", Epoch: 2},
		"request naming no item":         {Op: "request.ask", Item: "X", Epoch: 2, Ask: &factory.AskFile{Epoch: 2}},
		"request on another item":        {Op: "request.ask", Item: "X", Epoch: 2, Ask: &factory.AskFile{Item: "Y", Epoch: 2}},
		"request at another epoch":       {Op: "request.ask", Item: "X", Epoch: 2, Ask: &factory.AskFile{Item: "X", Epoch: 3}},
		"request with no epoch anywhere": {Op: "request.ask", Ask: &factory.AskFile{Item: "X"}},
	} {
		if err := s.Permit(c); !errors.Is(err, ErrScoped) {
			t.Errorf("AC2: %s: %v, want ErrScoped", name, err)
		}
	}
}

func TestAC1ALeaseCredentialMayAttachARecordToItsOwnItemAndEpoch(t *testing.T) {
	s := Scope{Item: "X", Epoch: 2}
	if err := s.Permit(Command{Op: OpRecordAttach, Item: "X", Epoch: 2}); err != nil {
		t.Fatalf("AC1: a session's satelle attach is refused under its lease credential: %v", err)
	}
	for name, c := range map[string]Command{
		"another item":  {Op: OpRecordAttach, Item: "Y", Epoch: 2},
		"another epoch": {Op: OpRecordAttach, Item: "X", Epoch: 3},
		"no epoch":      {Op: OpRecordAttach, Item: "X"},
	} {
		if err := s.Permit(c); !errors.Is(err, ErrScoped) {
			t.Errorf("AC1: record.attach on %s: %v, want ErrScoped", name, err)
		}
	}
}
