package hook

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1InteractiveStartContextHoldsKernelPrinciplesAfterTheConstitution(t *testing.T) {
	r := newRepo(t)
	r.applyConstitution(0, testutil.FactoryConstitution)
	l := r.memberLease("satelle-2")
	text := context(t, r.runIn(l.Worktree, "SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	assertOrder(t, text, testutil.FactoryConstitution, testutil.MemberConstitution, strings.TrimSpace(kernel.KernelPrinciplesPrompt()))
}

func TestAC2InteractiveStartContextHoldsKernelPrinciplesWithoutConstitutionOrPrinciples(t *testing.T) {
	r := newRepo(t)
	r.apply()
	text := context(t, r.run("SessionStart", "s1", map[string]any{"source": "startup"}), "SessionStart")
	if strings.Contains(text, "## Constitution") || strings.Contains(text, "## Principle:") || !strings.Contains(text, strings.TrimSpace(kernel.KernelPrinciplesPrompt())) {
		t.Fatalf("the start context of a factory without constitution or principles:\n%s", text)
	}
}
