package kernel

import (
	"strings"
	"testing"
)

func TestMemberChecksNeedAGitHubOriginAndDistinctWorkflowNames(t *testing.T) {
	for origin, want := range map[string]string{
		"git@github.com:orbelle/satelle-2.git":     "orbelle/satelle-2",
		"https://github.com/orbelle/satelle-2.git": "orbelle/satelle-2",
		"ssh://git@github.com/orbelle/infra":       "orbelle/infra",
		"git@example.com:app.git":                  "",
		"https://github.com/orbelle":               "",
	} {
		got, ok := Member{Origin: origin}.GitHubRepo()
		if got != want || ok != (want != "") {
			t.Fatalf("%s: %q %v", origin, got, ok)
		}
	}
	if ds := diagnoseMemberChecks("m", Member{Origin: "git@github.com:o/r.git", Checks: []string{"Regression", "Release"}}); len(ds) != 0 {
		t.Fatalf("valid checks: %+v", ds)
	}
	ds := diagnoseMemberChecks("m", Member{Origin: "git@example.com:app.git", Checks: []string{"Regression", "Regression", " "}})
	if len(ds) != 3 || !strings.Contains(ds[0].Message, "GitHub origin") || ds[1].Location != "members.m.checks" {
		t.Fatalf("invalid checks: %+v", ds)
	}
}

func TestAC1MemberProgramsAreBaseNamesOwnedByOneMember(t *testing.T) {
	if ds := diagnoseMemberPrograms("infra", Member{Programs: []string{"fly", "flyctl"}}); len(ds) != 0 {
		t.Fatalf("valid programs: %+v", ds)
	}
	ds := diagnoseMemberPrograms("infra", Member{Programs: []string{"fly", "fly", "/usr/bin/fly", "fly deploy", ""}})
	if len(ds) != 4 || ds[0].Location != "members.infra.programs[1]" || !strings.Contains(ds[1].Message, "invalid program") {
		t.Fatalf("invalid programs: %+v", ds)
	}
	var p Process
	p.Members = map[string]Member{"infra": {Programs: []string{"fly"}}, "app": {Programs: []string{"fly", "npm"}}, "self": {}}
	shared := p.diagnoseSharedPrograms()
	if len(shared) != 1 || !strings.Contains(shared[0].Message, `program "fly" is declared by members app and infra`) {
		t.Fatalf("shared program: %+v", shared)
	}
	if owner, ok := p.ProgramOwner("npm"); !ok || owner != "app" {
		t.Fatalf("owner of npm: %q %v", owner, ok)
	}
	if _, ok := p.ProgramOwner("go"); ok {
		t.Fatal("an undeclared program has an owner")
	}
}
