package factory_test

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func candidateAttention(t *testing.T, f *factory.Factory, id string) (frame.Attention, bool) {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range frame.AttentionOf(frame.Build(s, frame.Settings{}), time.Now()) {
		if a.ID == id {
			return a, true
		}
	}
	return frame.Attention{}, false
}

func TestAC2AClosedCandidateLeavesTheAttentionCheck(t *testing.T) {
	f, id, _ := factory.HeldLandedCandidate(t)
	a, ok := candidateAttention(t, f, id)
	if !ok || a.Kind != frame.AttentionCandidate {
		t.Fatalf("AC2: the held landed candidate is not in the attention check: %+v", a)
	}
	if !strings.Contains(a.Command, "satelle candidate close "+id+" --why REASON") {
		t.Fatalf("AC2: the held landed candidate's command names no close: %q", a.Command)
	}
	if _, err := f.CloseCandidate("orc", id, "the change is already live"); err != nil {
		t.Fatal(err)
	}
	if a, ok := candidateAttention(t, f, id); ok {
		t.Fatalf("AC2: the closed candidate is still in the attention check: %+v", a)
	}
}
