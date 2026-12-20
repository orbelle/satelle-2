package judge

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func kernelPrinciplesFollow(t *testing.T, name, prompt, after, before string) {
	t.Helper()
	at := strings.Index(prompt, kernel.KernelPrinciplesPrompt())
	if at < 0 || after != "" && at < strings.Index(prompt, after) || before != "" && at > strings.Index(prompt, before) {
		t.Fatalf("%s: the kernel principles are not after %q and before %q:\n%s", name, after, before, prompt)
	}
}

func TestAC1ReviewerAndAssessPromptsHoldKernelPrinciplesAfterTheConstitution(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2") {
		kernelPrinciplesFollow(t, kind, prompt, testutil.MemberConstitution, "Review skill")
	}
	p, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	it := &factory.Item{ID: "sto_1", Member: "satelle-2", Fields: map[string]string{"title": "t"}}
	prompt := assessInput(p, it, factory.Assessing{}, kernel.Gate{Skill: "assess"}, "assess text", kernel.SkillRisk{}, applied)
	kernelPrinciplesFollow(t, "assess", prompt, testutil.MemberConstitution, "Assess skill")
}

func TestAC2ReviewerAndAssessPromptsHoldKernelPrinciplesWithoutFactoryPrinciples(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, false, false)
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2") {
		kernelPrinciplesFollow(t, kind, prompt, "", "Review skill")
	}
	p, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	it := &factory.Item{ID: "sto_1", Member: "satelle-2", Fields: map[string]string{"title": "t"}}
	prompt := assessInput(p, it, factory.Assessing{}, kernel.Gate{Skill: "assess"}, "assess text", kernel.SkillRisk{}, applied)
	kernelPrinciplesFollow(t, "assess", prompt, "", "Assess skill")
}
