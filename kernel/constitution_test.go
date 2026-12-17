package kernel

import (
	"strings"
	"testing"
)

// Story sto_5c430ce3 (SPEC 22.2 decision 4): ConstitutionPrompt is the one
// constitution section of every driven prompt.

func constitutions() map[string]Constitution {
	return map[string]Constitution{
		"constitution.md": {File: ".satelle/constitution.md", Title: "Press", Summary: "The factory.", Text: "FACTORY-TEXT"},
		"members/satelle-2/constitution.md": {File: ".satelle/members/satelle-2/constitution.md", Member: "satelle-2",
			Title: "satelle-2", Text: "# satelle-2\n\nMEMBER-TEXT"},
		"members/satelle-2-infra/constitution.md": {File: ".satelle/members/satelle-2-infra/constitution.md", Member: "satelle-2-infra",
			Title: "satelle-2-infra", Text: "# satelle-2-infra\n\nINFRA-TEXT"},
	}
}

// AC1, AC3: the factory's constitution, then the member's, each under a
// heading naming its file, inside one Constitution section.
func TestConstitutionPromptComposesFactoryThenMember(t *testing.T) {
	p := Process{Constitutions: constitutions()}
	got := p.ConstitutionPrompt("satelle-2")
	want := "## Constitution\n\n" +
		"The factory's constitution, then member satelle-2's, at the applied policy: what the repository is, its boundaries and its standing rules.\n" +
		"\n### .satelle/constitution.md\n\nTitle: Press\nSummary: The factory.\n\nFACTORY-TEXT\n" +
		"\n### .satelle/members/satelle-2/constitution.md\n\nTitle: satelle-2\n\n# satelle-2\n\nMEMBER-TEXT\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if p.ConstitutionPrompt("satelle-2") != got {
		t.Fatal("the section is not deterministic")
	}
}

// AC4: a member with none of its own gets the factory's only, with no
// empty heading; with no constitution at all there is no section; a file
// with nothing to say, or unreadable front matter, gets no heading.
func TestConstitutionPromptLeavesOutWhatIsMissing(t *testing.T) {
	cs := constitutions()
	p := Process{Constitutions: cs}
	for _, member := range []string{"", "self", "undeclared"} {
		got := p.ConstitutionPrompt(member)
		if !strings.Contains(got, "FACTORY-TEXT") || strings.Contains(got, "members/") || strings.Count(got, "### ") != 1 ||
			!strings.Contains(got, "The factory's constitution, at the applied policy") {
			t.Fatalf("member %q:\n%s", member, got)
		}
	}
	if got := (Process{}).ConstitutionPrompt("satelle-2"); got != "" {
		t.Fatalf("no constitution, yet a section:\n%s", got)
	}
	delete(cs, "constitution.md")
	if got := p.ConstitutionPrompt("satelle-2"); strings.Contains(got, ".satelle/constitution.md") ||
		!strings.Contains(got, "Member satelle-2's constitution") || !strings.Contains(got, "MEMBER-TEXT") {
		t.Fatalf("member only:\n%s", got)
	}
	cs["constitution.md"] = Constitution{File: ".satelle/constitution.md"}
	cs["members/satelle-2/constitution.md"] = Constitution{File: ".satelle/members/satelle-2/constitution.md", Member: "satelle-2", Invalid: "bad"}
	if got := p.ConstitutionPrompt("satelle-2"); got != "" {
		t.Fatalf("empty and unreadable constitutions, yet a section:\n%s", got)
	}
}

// AC6: a story of satelle-2 never gets satelle-2-infra's constitution,
// and the other way round.
func TestConstitutionPromptNeverCarriesAnotherMembers(t *testing.T) {
	p := Process{Constitutions: constitutions()}
	if got := p.ConstitutionPrompt("satelle-2"); strings.Contains(got, "INFRA-TEXT") || strings.Contains(got, "satelle-2-infra") {
		t.Fatalf("satelle-2 got infra's:\n%s", got)
	}
	got := p.ConstitutionPrompt("satelle-2-infra")
	if !strings.Contains(got, "INFRA-TEXT") || strings.Contains(got, "MEMBER-TEXT") || strings.Contains(got, "members/satelle-2/") {
		t.Fatalf("satelle-2-infra:\n%s", got)
	}
}

func TestAC8ANegativeHookContextLimitIsAnError(t *testing.T) {
	p := Process{Repository: Repository{Name: "f", Hooks: map[string]Hook{"claude": {ContextLimitBytes: -1}, "grok": {ContextLimitBytes: 9000}}}}
	var found []string
	for _, d := range p.declarations() {
		if strings.Contains(d.Location, "context_limit_bytes") {
			found = append(found, d.Location+" "+string(d.Severity))
		}
	}
	if len(found) != 1 || !strings.HasPrefix(found[0], "hooks.claude.context_limit_bytes ") || !strings.Contains(found[0], string(SeverityError)) {
		t.Fatalf("context limit diagnostics: %v", found)
	}
}
