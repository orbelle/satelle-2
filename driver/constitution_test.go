package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Story sto_5c430ce3 (SPEC 22.2 decision 4): the performer's prompt
// carries the composed constitution from the applied policy.

// performerPrompt builds the code station's prompt for a story of member,
// with the policy loaded at the applied revision of repo.
func performerPrompt(t *testing.T, repo, applied, member string) string {
	t.Helper()
	pol, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Skill: "coder", Worktree: true}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: member, Station: "code",
		Fields: map[string]string{"title": "Holder", "description": "As an operator, I want x."}}
	return Brief{Factory: "press", Policy: pol, Control: repo, Item: it, Station: "code", Worktree: "/wt/sto_12345678", Situation: Fresh}.Prompt()
}

// AC1, AC3, AC5, AC6: a story of satelle-2 gets the factory's
// constitution then satelle-2's, before the principles and the skill,
// built by kernel.ConstitutionPrompt; never the unapplied edits on the
// process branch or in the working tree, and never satelle-2-infra's.
func TestPerformerPromptCarriesTheComposedConstitution(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	out := performerPrompt(t, repo, applied, "satelle-2")
	factoryAt, memberAt := strings.Index(out, testutil.FactoryConstitution), strings.Index(out, testutil.MemberConstitution)
	principle, skill := strings.Index(out, "## Principle: small-steps"), strings.Index(out, "## Skill: coder")
	if factoryAt < 0 || memberAt < factoryAt || principle < memberAt || skill < principle {
		t.Fatalf("not factory, member, principle, skill in order:\n%s", out)
	}
	pol, _ := policy.Load(repo, applied)
	if !strings.Contains(out, pol.ConstitutionPrompt("satelle-2")) || strings.Count(out, "## Constitution") != 1 {
		t.Fatalf("the prompt's constitution is not the shared section:\n%s", out)
	}
	for _, never := range []string{testutil.UnappliedEdit, testutil.InfraConstitution, "satelle-2-infra"} {
		if strings.Contains(out, never) {
			t.Fatalf("the prompt carries %q:\n%s", never, out)
		}
	}
	// AC6 the other way round.
	infra := performerPrompt(t, repo, applied, "satelle-2-infra")
	if !strings.Contains(infra, testutil.InfraConstitution) || strings.Contains(infra, testutil.MemberConstitution) ||
		strings.Contains(infra, "members/satelle-2/") || !strings.Contains(infra, testutil.FactoryConstitution) {
		t.Fatalf("satelle-2-infra's prompt:\n%s", infra)
	}
}

// AC4: a member with none of its own gets the factory's only, with no
// empty heading; with no constitution at all no section appears.
func TestPerformerPromptWithoutAMembersConstitution(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, false)
	out := performerPrompt(t, repo, applied, "satelle-2")
	if !strings.Contains(out, testutil.FactoryConstitution) || strings.Contains(out, "members/") || strings.Count(out, "### .satelle/") != 1 {
		t.Fatalf("factory's only:\n%s", out)
	}
	repo, applied = testutil.ConstitutionRepo(t, false, false)
	out = performerPrompt(t, repo, applied, "satelle-2")
	if strings.Contains(out, "Constitution") || strings.Contains(out, "constitution.md") || strings.Contains(out, testutil.UnappliedEdit) {
		t.Fatalf("no constitution, yet a section:\n%s", out)
	}
}
