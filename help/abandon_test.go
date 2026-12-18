package help

import (
	"strings"
	"testing"
)

func TestAC1AC3HelpDocumentsCandidateAbandon(t *testing.T) {
	for topic, wants := range map[string][]string{
		"commands": {"satelle candidate abandon CANDIDATE --why REASON", "least role orchestrator (or owner)", "satelle park it first"},
		"release":  {"satelle candidate abandon", "candidate refs stay for inspection", "approved station", "satelle park it first"},
		"andon":    {"candidate abandon", "satelle candidate abandon CANDIDATE --why REASON"},
	} {
		body, ok := Lookup(topic)
		if !ok {
			t.Fatalf("missing topic %s", topic)
		}
		flat := strings.Join(strings.Fields(body.Body), " ")
		for _, want := range wants {
			if !strings.Contains(flat, want) {
				t.Errorf("help %s lacks %q", topic, want)
			}
		}
	}
}
