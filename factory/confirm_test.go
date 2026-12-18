package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestStoryConfirmAC3AnAgentHoldingALeaseDoesNotConfirm(t *testing.T) {
	f := taggedLedger(t)
	for name, roles := range map[string][]string{"coder": {"developer", OrchestratorRole}, "scout": {IntakeRole}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	worked := raiseTagged(t, f, "worked")
	r, err := f.NewStory("scout", StoryFile{Title: "unconfirmed",
		Body: "## Description\nAs an operator, I want an unconfirmed story.\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot(t, f).Items[r.ID].AwaitsConfirmation() {
		t.Fatalf("AC3: %s raised by an intake agent is not unconfirmed", r.ID)
	}
	if _, err := f.Claim("coder", Claim{Item: worked}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("coder", r.ID); err == nil || !strings.Contains(err.Error(), "holds the lease of "+worked) {
		t.Fatalf("AC3: an agent holding a live lease confirmed %s: %v", r.ID, err)
	}
	s := snapshot(t, f)
	if it := s.Items[r.ID]; !it.AwaitsConfirmation() || it.Station != "" {
		t.Fatalf("AC3: %+v", it)
	}
	for _, e := range s.Events {
		if e.Operation == OpStoryConfirm && e.Subject == r.ID {
			t.Fatalf("AC3: a refused confirm recorded %+v", e)
		}
	}
}

func raiseConfirmed(f *Factory, actor string, st StoryFile) (Result, error) {
	r, err := f.NewStory(actor, st)
	if err != nil || r.Item == nil || !r.Item.AwaitsConfirmation() || st.Origin == OriginImprovement {
		return r, err
	}
	s, err := f.Snapshot()
	if err != nil {
		return r, err
	}
	if p, ok := s.Authority[actor]; !ok || !Confirms(p) {
		return r, nil
	}
	return f.ConfirmStory(actor, r.ID)
}
