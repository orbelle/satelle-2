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
			// Neither example installs Kaikaku or Andon. Backlog and release
			// deliberately hold rather than return a rejected presentation.
			ds := p.Diagnose(auth)
			if ds.HasErrors() || len(ds) != 3 {
				t.Fatal(ds)
			}
			for _, code := range []string{"no-return-path", "no-process-route", "no-andon"} {
				if !strings.Contains(ds.Error(), code) {
					t.Fatalf("missing %q in %v", code, ds)
				}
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
				fields := p.Gates["story-shape"].Fields
				if kernel.CheckFields(fields, nil) == nil || kernel.CheckFields(fields, map[string]string{"intent": "example", "acceptance": "- Given a when b then c"}) != nil {
					t.Fatal("story-shape did not enforce the field obligations")
				}
			} else {
				r := p.Workflows["release"].Stations
				if r["approved-prs"].Select.MaxWait != "2h" || r["integration-tests"].Extract != "code" ||
					r["integration-tests"].Failure != "merge-candidate" || p.Workflows["goal"].Prefix != "gol" {
					t.Fatalf("bad release declaration: %+v", p)
				}
			}
		})
	}
}
