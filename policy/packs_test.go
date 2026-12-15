package policy

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/pelletier/go-toml/v2"
)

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
			// Neither example installs Kaikaku or Andon; every gated station
			// returns, so no-return-path never appears out of the box.
			ds := p.Diagnose(auth)
			if ds.HasErrors() || len(ds) != 2 || strings.Contains(ds.Error(), "no-return-path") {
				t.Fatal(ds)
			}
			for _, code := range []string{"no-process-route", "no-andon"} {
				if !strings.Contains(ds.Error(), code) {
					t.Fatalf("missing %q in %v", code, ds)
				}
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
