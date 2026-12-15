package hook

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func testPolicy(commands map[string]string, stations map[string]kernel.Station) *policy.Policy {
	p := &policy.Policy{Revision: "0123456789abcdef0123456789abcdef01234567"}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {Origin: "git@example.com:me/demo.git", Commands: commands}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Name: "delivery", Stations: stations}}
	return p
}

func TestGenerateFromStationsAndNamedCommands(t *testing.T) {
	p := testPolicy(
		map[string]string{"test": "go test -race ./...", "pr": "gh pr create --title {title} --base main", "unused": "make nothing"},
		map[string]kernel.Station{
			"code": {Commands: []string{"test"}},
			"pr":   {Commands: []string{"pr", "test"}},
		})
	r, err := Generate(p, "")
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, e := range r.Allow {
		rules = append(rules, e.Rule)
	}
	want := "Bash(go test -race ./...)|Bash(gh pr create --title * --base main)"
	if got := strings.Join(rules, "|"); got != want {
		t.Fatalf("allow = %s, want %s", got, want)
	}
	if r.Allow[0].Station != "code" || r.Allow[0].Command != "test" || r.Allow[1].Station != "pr" {
		t.Fatalf("manifest provenance: %+v", r.Allow)
	}
	for _, e := range r.Allow {
		if strings.Contains(e.Rule, "make nothing") {
			t.Fatal("a command no station names was allowed")
		}
	}
	if !strings.Contains(strings.Join(r.Deny, "\n"), "Bash(git push --force*)") {
		t.Fatal("never-list missing from deny")
	}
	for name, list := range map[string][]string{"environment": r.AutoMode.Environment, "allow": r.AutoMode.Allow,
		"soft_deny": r.AutoMode.SoftDeny, "hard_deny": r.AutoMode.HardDeny} {
		if len(list) == 0 || list[0] != "$defaults" {
			t.Fatalf("%s must lead with $defaults: %v", name, list)
		}
	}
	if !strings.Contains(strings.Join(r.AutoMode.Allow, "\n"), "At the pr station of workflow delivery: run `gh pr create --title {title} --base main`") {
		t.Fatalf("allow prose must name station and argv shape: %v", r.AutoMode.Allow)
	}
	again, _ := Generate(p, "")
	if strings.Join(again.AutoMode.Allow, "") != strings.Join(r.AutoMode.Allow, "") {
		t.Fatal("generation is not deterministic")
	}
}

func TestGenerateRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		cmds map[string]string
		st   kernel.Station
		want string
	}{
		"undeclared":       {map[string]string{}, kernel.Station{Commands: []string{"nope"}}, "station land"},
		"never-list":       {map[string]string{"x": "git push --force origin story/a"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"push-main":        {map[string]string{"x": "git push origin main"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"plus-ref":         {map[string]string{"x": "git push origin +{branch}"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"push-refs-main":   {map[string]string{"x": "git push origin refs/heads/main"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"push-refs-master": {map[string]string{"x": "git push origin refs/heads/master"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"push-head-refs":   {map[string]string{"x": "git push {remote} HEAD:refs/heads/main"}, kernel.Station{Commands: []string{"x"}}, "never-list"},
		"chained":          {map[string]string{"x": "make a && make b"}, kernel.Station{Commands: []string{"x"}}, "chains"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Generate(testPolicy(tc.cmds, map[string]kernel.Station{"land": tc.st}), "")
			if err == nil || !strings.Contains(err.Error(), "station land") || !strings.Contains(err.Error(), strings.TrimPrefix(tc.want, "station ")) {
				t.Fatalf("want error naming station land and %q, got %v", tc.want, err)
			}
		})
	}
}

func TestGenerateBounds(t *testing.T) {
	cmds := map[string]string{}
	var names []string
	for i := 0; i < MaxAllow+1; i++ {
		n := "c" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		cmds[n] = "tool " + n
		names = append(names, n)
	}
	_, err := Generate(testPolicy(cmds, map[string]kernel.Station{"big": {Commands: names}}), "")
	if err == nil || !strings.Contains(err.Error(), "station big") {
		t.Fatalf("41 entries must fail naming the station: %v", err)
	}
	_, err = Generate(testPolicy(map[string]string{"l": "tool " + strings.Repeat("a", MaxProseByte)}, map[string]kernel.Station{"long": {Commands: []string{"l"}}}), "")
	if err == nil || !strings.Contains(err.Error(), "station long") {
		t.Fatalf("oversize prose must fail naming the station: %v", err)
	}
}

// A factory's stories sit on a member other than self: its commands feed the
// permissions even when its origin is not this repository's (S07).
func TestEligibleMembersCommandsFeedPermissions(t *testing.T) {
	p := testPolicy(map[string]string{}, map[string]kernel.Station{"code": {Commands: []string{"test", "vet"}}})
	p.Workflows["delivery"] = kernel.Flow{Name: "delivery", Kind: "story", Stations: p.Workflows["delivery"].Stations}
	p.Members["satelle-2"] = kernel.Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test -race ./...", "vet": "go vet ./..."}}
	r, err := Generate(p, "git@example.com:other/repo.git")
	if err != nil || len(r.Allow) != 2 {
		t.Fatalf("expected both commands from the member: %+v %v", r.Allow, err)
	}
	p.Members["satelle-2"] = kernel.Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test ./..."}}
	if _, err := Generate(p, ""); err == nil || !strings.Contains(err.Error(), "vet") {
		t.Fatalf("an undeclared command must fail naming it: %v", err)
	}
}

// Two members that run the same workflow and define one command differently
// each get their rule; an unrelated member (another workflow) gets none.
func TestEveryEligibleTemplateGetsARule(t *testing.T) {
	p := testPolicy(map[string]string{}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	p.Workflows["delivery"] = kernel.Flow{Name: "delivery", Kind: "story", Stations: p.Workflows["delivery"].Stations}
	p.Workflows["docs"] = kernel.Flow{Name: "docs", Kind: "story"}
	p.Members["a"] = kernel.Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test ./..."}}
	p.Members["b"] = kernel.Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "npm test"}}
	p.Members["c"] = kernel.Member{DefaultWorkflow: "docs", Commands: map[string]string{"test": "make check"}}
	r, err := Generate(p, "")
	var rules []string
	for _, e := range r.Allow {
		rules = append(rules, e.Rule)
	}
	if err != nil || strings.Join(rules, ";") != "Bash(go test ./...);Bash(npm test)" {
		t.Fatalf("rules %v, %v", rules, err)
	}
	// No defaults, self empty, app able to run the sole workflow: valid.
	q := testPolicy(map[string]string{}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	q.Members["app"] = kernel.Member{Commands: map[string]string{"test": "go test ./..."}}
	if r, err := Generate(q, ""); err != nil || len(r.Allow) != 1 {
		t.Fatalf("sole-workflow placement: %+v %v", r.Allow, err)
	}
}

func TestOnlyThisRepositoriesMember(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	p.Members["app"] = kernel.Member{Origin: "git@example.com:me/app.git", Commands: map[string]string{"test": "npm test"}}
	r, err := Generate(p, "git@example.com:me/app.git")
	if err != nil || len(r.Allow) != 1 || r.Allow[0].Rule != "Bash(npm test)" {
		t.Fatalf("expected only the app member's command: %+v %v", r.Allow, err)
	}
}

func TestMatchingMemberSortingAfterSelfWins(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./...", "deploy": "make deploy"},
		map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	p.Members["zebra"] = kernel.Member{Origin: "git@example.com:me/zebra.git", Commands: map[string]string{"test": "npm test"}}
	for i := 0; i < 50; i++ { // map iteration order is random: every run must agree
		r, err := Generate(p, "git@example.com:me/zebra.git")
		if err != nil || len(r.Allow) != 1 || r.Allow[0].Rule != "Bash(npm test)" {
			t.Fatalf("run %d: expected only zebra's template: %+v %v", i, r.Allow, err)
		}
	}
	// A command only self declares must not reach the other repository.
	p.Workflows["delivery"].Stations["code"] = kernel.Station{Commands: []string{"test", "deploy"}}
	for i := 0; i < 50; i++ {
		if _, err := Generate(p, "git@example.com:me/zebra.git"); err == nil || !strings.Contains(err.Error(), "deploy") {
			t.Fatalf("run %d: self's extra command must be undeclared for zebra: %v", i, err)
		}
	}
}

func TestPushingMainIsHardDeniedAndMergingIsSoft(t *testing.T) {
	r, err := Generate(testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}}), "")
	if err != nil {
		t.Fatal(err)
	}
	soft, hard := strings.Join(r.AutoMode.SoftDeny, "\n"), strings.Join(r.AutoMode.HardDeny, "\n")
	if strings.Contains(soft, "Pushing") || !strings.Contains(soft, "Merging") {
		t.Fatalf("soft_deny speaks only about merging: %s", soft)
	}
	if !strings.Contains(hard, "Never push to main or master") || !strings.Contains(hard, "refs/heads/main") {
		t.Fatalf("hard_deny must forbid pushing main: %s", hard)
	}
}
