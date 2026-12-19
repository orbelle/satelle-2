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
