package policy

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/pelletier/go-toml/v2"
)

// Story 25 AC3: the kaikaku validate station declares the weakening gate
// beside scope and validate, at substrate version 2.
func TestKaikakuAndAndonPacks(t *testing.T) {
	auth := kernel.Authority{
		"claude": {Roles: []string{"planner", "developer"}},
		"grok":   {Roles: []string{"reviewer"}},
	}
	kaikaku := loadPack(t, "kaikaku")
	ds := kaikaku.Diagnose(auth)
	if ds.HasErrors() {
		t.Fatal(ds.Errors())
	}
	if warnings := codes(ds.Warnings()); len(warnings) != 1 || warnings[0] != "no-andon" {
		t.Fatalf("kaikaku advisories: %v", ds.Warnings())
	}
	sub := kaikaku.Workflows["substrate"]
	propose := sub.Stations["propose"]
	// sto_b1a7c306 (AC4): a process story commits the generated
	// .claude/settings.json with the policy, so propose may write it (and
	// .satelle/harness/claude.manifest, under .satelle/**), and nothing else.
	if sub.Stations["apply"].Action != "apply" || sub.Start != "propose" ||
		!slices.Equal([]string{"scope", "validate", "weakening"}, sub.Stations["validate"].Gates) || sub.Version != 2 ||
		kaikaku.Gates["weakening"].Builtin != "weakening" || kaikaku.Gates["weakening"].Kind != "check" ||
		!slices.Equal(propose.Scope.Write, []string{".satelle/**", ".claude/settings.json"}) || slices.Contains(propose.Scope.Write, "**") {
		t.Fatalf("substrate route: %+v", sub.Stations)
	}
	if kaikaku.Jidoka.Correction != "substrate" || kaikaku.Jidoka.Repeat != 2 || kaikaku.Workflows["substrate"].Kind != "story" || kaikaku.Workflows["correction"].Kind != "" {
		t.Fatalf("jidoka: %+v", kaikaku.Jidoka)
	}
	if !strings.HasPrefix(kaikaku.Members["self"].Commands["validate"], "satelle validate") {
		t.Fatal(kaikaku.Members["self"].Commands)
	}
	andon := loadPack(t, "andon")
	ds = andon.Diagnose(auth)
	if ds.HasErrors() {
		t.Fatal(ds.Errors())
	}
	if warnings := codes(ds.Warnings()); len(warnings) != 1 || warnings[0] != "no-process-route" || strings.Contains(ds.Error(), "no-andon") {
		t.Fatalf("andon advisories: %v", ds)
	}
	if andon.Policies["paid-service"].Mode != "decision" || andon.Screening.Roster != "screener" || andon.Screening.Rounds != 2 {
		t.Fatalf("requests: %+v %+v", andon.Policies, andon.Screening)
	}
	// Together with jidoka-delivery the two advisories each pack leaves open cancel out.
	together := loadPack(t, "jidoka-delivery")
	for name, flow := range kaikaku.Workflows {
		together.Workflows[name] = flow
	}
	together.Jidoka = kaikaku.Jidoka
	mapsMerge(together.Gates, kaikaku.Gates)
	mapsMerge(together.Agents, kaikaku.Agents)
	mapsMerge(together.Rosters, kaikaku.Rosters)
	cmd := together.Members["self"].Commands
	for k, v := range kaikaku.Members["self"].Commands {
		cmd[k] = v
	}
	together.Constitutions = kaikaku.Constitutions
	together.Policies = andon.Policies
	together.Screening = andon.Screening
	mapsMerge(together.Agents, andon.Agents)
	mapsMerge(together.Rosters, andon.Rosters)
	ds = together.Diagnose(auth)
	if len(ds.Warnings()) != 0 {
		t.Fatalf("jidoka-delivery + kaikaku + andon advisories: %v", ds.Warnings())
	}
	// D2: jidoka-delivery's plan (outputs, tree-less agent) and pr (a rebase
	// that opens a pull request with command = "pr") are unbuilt in this build
	// and must be reported as errors by validate.
	if errs := ds.Errors(); len(errs) != 3 || !strings.Contains(errs.Error(), `station "plan" declares outputs`) ||
		!strings.Contains(errs.Error(), `agent station "plan" declares no worktree`) ||
		!strings.Contains(errs.Error(), `action "rebase" at station "pr" runs no command`) {
		t.Fatalf("expected only unbuilt delivery station errors: %v", errs)
	}
	code := together.Workflows["delivery"].Stations["code"]
	if !slices.Contains(code.Scope.Deny, ".satelle/**") || !slices.Equal(propose.Scope.Write, []string{".satelle/**", ".claude/settings.json"}) {
		t.Fatal("scopes do not confine process stories to .satelle/ (and the generated .claude/settings.json) and delivery stories away from it")
	}
}

func loadPack(t *testing.T, name string) kernel.Process {
	t.Helper()
	dir, err := fs.Sub(Packs, "packs/"+name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p.Process
}

func codes(ds kernel.Diagnostics) []string {
	var out []string
	for _, d := range ds {
		code, _, _ := strings.Cut(d.Message, ":")
		out = append(out, code)
	}
	slices.Sort(out)
	return out
}

func mapsMerge[V any](dst, src map[string]V) {
	for k, v := range src {
		dst[k] = v
	}
}

func TestEmbeddedExamples(t *testing.T) {
	auth := kernel.Authority{
		"claude": {Roles: []string{"planner", "developer"}},
		"grok":   {Roles: []string{"reviewer"}},
	}
	for _, name := range []string{"jidoka-delivery", "release-train"} {
		t.Run(name, func(t *testing.T) {
			dir, err := fs.Sub(Packs, "packs/"+name)
			if err != nil {
				t.Fatal(err)
			}
			data, err := fs.ReadFile(dir, "pack.toml")
			if err != nil {
				t.Fatal(err)
			}
			var manifest struct {
				Name, Version string
				Files         []string
			}
			if err := toml.Unmarshal(data, &manifest); err != nil || manifest.Name != name || manifest.Version == "" || len(manifest.Files) == 0 {
				t.Fatalf("manifest: %+v, %v", manifest, err)
			}
			for _, file := range manifest.Files {
				if _, err := fs.Stat(dir, file); err != nil {
					t.Fatal(err)
				}
			}
			p, err := LoadFS(dir)
			if err != nil {
				t.Fatal(err)
			}
			// Neither example installs Kaikaku (and its constitution) or Andon; every gated station
			// returns, so no-return-path never appears out of the box.
			// D2: jidoka-delivery includes stations not yet built (plan, pr),
			// which validate reports as errors; release-train's actions are
			// built (S22) and it validates clean.
			ds := p.Diagnose(auth)
			if warnings := ds.Warnings(); len(warnings) != 3 || strings.Contains(warnings.Error(), "no-return-path") {
				t.Fatal(ds)
			}
			for _, code := range []string{"no-process-route", "no-andon", "no-constitution"} {
				if !strings.Contains(ds.Warnings().Error(), code) {
					t.Fatalf("missing %q in %v", code, ds.Warnings())
				}
			}
			if name == "jidoka-delivery" {
				if errs := ds.Errors(); len(errs) != 3 || !strings.Contains(errs.Error(), "satelle attach") || !strings.Contains(errs.Error(), `action "rebase"`) {
					t.Fatalf("expected unbuilt plan/pr errors: %v", errs)
				}
			} else if errs := ds.Errors(); len(errs) != 0 {
				t.Fatalf("release-train does not validate clean: %v", errs)
			}
			// Scripts run as shipped: no placeholder is left to fill.
			scripts, _ := fs.Glob(dir, "scripts/*")
			if len(scripts) == 0 {
				t.Fatal("pack ships no script")
			}
			for _, s := range scripts {
				body, _ := fs.ReadFile(dir, s)
				if strings.Contains(string(body), "{{") {
					t.Fatalf("%s holds an unresolved placeholder", s)
				}
			}
			settings, _ := fs.ReadFile(dir, "satelle.toml")
			if !strings.Contains(string(settings), "In a factory") && !strings.Contains(string(settings), "factory") {
				t.Fatal("satelle.toml does not say where member commands go in a factory")
			}
			for _, g := range p.Gates {
				if g.Kind == "approval" && g.Role != "reviewer" {
					t.Fatalf("unexpected approver: %+v", g)
				}
			}
			if name == "jidoka-delivery" {
				code := p.Workflows["delivery"].Stations["code"]
				if !code.Worktree || !slices.Contains(code.Scope.Deny, ".satelle/**") || code.Failure != "code" || code.Rounds != 3 ||
					p.Agents["claude"].MaxParallel != 4 || !p.Agents["grok"].ReadOnly || p.Rosters["code-review"][0] != "gemini" {
					t.Fatalf("bad delivery declaration: %+v", p)
				}
				// story-shape checks the BDD story kind (kinds/story.toml).
				shape, ok := p.Shapes["story"]
				if g := p.Gates["story-shape"]; !g.Shape || g.Builtin != "fields" || !ok || shape.Criteria != "Acceptance criteria" {
					t.Fatalf("story-shape does not check the story kind: %+v %+v", g, shape)
				}
				good := map[string]string{"description": "As an operator, I want x, so that y.", "acceptance-criteria": "1. Given a, when b, then c.",
					"AC1": "Given a, when b, then c.", "category": "feature", "tags": "surface:cli"}
				if err := kernel.CheckFields(shape.Checks(good), good); err != nil {
					t.Fatalf("a BDD story failed: %v", err)
				}
				// No outcome after the final phrase: refused (observe records it).
				for name, bad := range map[string]map[string]string{
					"criterion without outcome":   {"AC1": "Given a when b then", "description": good["description"]},
					"description without outcome": {"AC1": good["AC1"], "description": "As a user I want x so that"},
				} {
					bad["acceptance-criteria"], bad["category"] = "1. x", "fix"
					if kernel.CheckFields(shape.Checks(bad), bad) == nil {
						t.Errorf("%s passed story-shape", name)
					}
				}
				old := map[string]string{"intent": "example", "acceptance": "- Given a when b then c"}
				if kernel.CheckFields(shape.Checks(old), old) == nil {
					t.Fatal("a story without description, criteria or category passed story-shape")
				}
			} else {
				r := p.Workflows["release"].Stations
				if r["approved-prs"].Select.MaxWait != "2h" || r["integration-tests"].Extract != "code" ||
					r["integration-tests"].Failure != "merge-candidate" || r["release"].Failure != "merge-candidate" || p.Workflows["goal"].Prefix != "gol" {
					t.Fatalf("bad release declaration: %+v", p)
				}
			}
		})
	}
}

// AC6 (sto_b609940b): the release-train pack's select rule names the
// workflow it selects from.
func TestReleaseTrainSelectsFromDelivery(t *testing.T) {
	dir, err := fs.Sub(Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	flow := p.Workflows["release"]
	if sel := flow.Stations[flow.Start].Select; sel.Workflow != "delivery" || sel.Kind != "story" || sel.Station != "approved" {
		t.Fatalf("release selects %+v", sel)
	}
}

// AC6: the release-train and kaikaku packs land with the applied policy's
// scripts through {scripts}, never a path into a working tree.
func TestPackLandCommandsUseScriptsPlaceholder(t *testing.T) {
	for pack, want := range map[string]string{"release-train": "sh {scripts}/land.sh {sha} {main} {remote}", "kaikaku": "sh {scripts}/land.sh"} {
		if got := loadPack(t, pack).Members["self"].Commands["land"]; got != want {
			t.Errorf("%s land = %q, want %q", pack, got, want)
		}
		prompt, err := fs.ReadFile(Packs, "packs/"+pack+"/pack.toml")
		if err != nil || !strings.Contains(string(prompt), "default: sh {scripts}/land.sh") {
			t.Errorf("%s pack.toml default land command does not use {scripts}: %v", pack, err)
		}
	}
}

func TestAC1AC5TheJidokaDeliveryPackShipsTheReviewAndFlowDefaults(t *testing.T) {
	dir, err := fs.Sub(Packs, "packs/jidoka-delivery")
	if err != nil {
		t.Fatal(err)
	}
	p, err := LoadFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	k := p.KaizenSettings()
	if k.Skill != "kaizen-review" || k.RepeatCount() != 2 || k.Workflow != "delivery" || len(p.Rosters[k.Roster]) == 0 {
		t.Fatalf("AC1: the pack's review %+v", k)
	}
	if p.OpenLimit() != 50 || p.FlowWindow() == "" || p.StaleAge() == "" {
		t.Fatalf("AC5: the pack's flow %+v", p.Flow)
	}
	if body, err := fs.ReadFile(dir, "skills/kaizen-review.md"); err != nil || !strings.Contains(string(body), "nothing changes") {
		t.Fatalf("AC1: the review skill: %v", err)
	}
	if ds := fmt.Sprint(p.Diagnose(nil).Errors()); strings.Contains(ds, "kaizen.") || strings.Contains(ds, "flow.window") || strings.Contains(ds, "flow.stale_age") || strings.Contains(ds, "flow.open_limit") {
		t.Fatalf("AC1: the pack's defaults do not validate: %v", ds)
	}
}
