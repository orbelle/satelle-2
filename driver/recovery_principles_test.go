package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func recoveryPrompt(t *testing.T, withConstitution bool) string {
	t.Helper()
	repo, applied := testutil.ConstitutionRepo(t, withConstitution, withConstitution)
	p, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Start: "code", Stations: map[string]kernel.Station{"code": {}}}
	it := &factory.Item{ID: "sto_1", Member: "satelle-2", Fields: map[string]string{"title": "t"}}
	return (&Recovery{Control: repo}).prompt(p, flow, it, factory.Recovery{Workflow: "recovery"}, repo)
}

func TestAC1RecoveryPromptHoldsKernelPrinciplesAfterTheConstitution(t *testing.T) {
	out := recoveryPrompt(t, true)
	at := strings.Index(out, kernel.KernelPrinciplesPrompt())
	if at < 0 || at < strings.Index(out, testutil.MemberConstitution) || at > strings.Index(out, "## Recovery story") {
		t.Fatalf("the kernel principles are not after the constitution and before the story:\n%s", out)
	}
}

func TestAC2RecoveryPromptHoldsKernelPrinciplesWithoutFactoryPrinciples(t *testing.T) {
	out := recoveryPrompt(t, false)
	if strings.Contains(out, "## Principle:") || !strings.Contains(out, kernel.KernelPrinciplesPrompt()) {
		t.Fatalf("the recovery prompt without factory principles:\n%s", out)
	}
}
