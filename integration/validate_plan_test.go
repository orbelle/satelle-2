package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestValidatePlanPreviewsItemMigrations(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	copyPolicy(t, "delivery", project)
	flow := filepath.Join(project, "workflows", "delivery.toml")
	writeFile(t, flow, runnableDeliveryTOML)
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	commit(t, repo, "delivery")
	c.expect(0, repo, "policy", "apply", "main")
	first := raise(t, c, repo, "Show the holder", "")
	second := raise(t, c, repo, "Show the station", "")
	if st := station(t, c, repo, first); st != "code" {
		t.Fatalf("intake left %s at %s, not code", first, st)
	}
	c.expect(0, repo, "park", second, "--why", "hold it while the policy changes")
	if h := snapshotOf(t, project).Items[second].Hold; h == nil || h.Obligation != factory.Parked {
		t.Fatalf("%s is not parked: %+v", second, h)
	}

	if out := c.expect(0, repo, "validate", "--plan"); !strings.Contains(out, "No item migrations") || !strings.Contains(out, "valid:") {
		t.Fatalf("unchanged policy:\n%s", out)
	}

	original := read(t, flow)
	writeFile(t, flow, strings.Replace(original, "rounds = 2, next", "rounds = 4, next", 1))
	if out := c.expect(2, repo, "validate", "--plan"); !strings.Contains(out, "policy apply would be refused") ||
		!strings.Contains(out, "workflow delivery changed without a version increase") || strings.Contains(out, "valid:") {
		t.Fatalf("changed workflow without a version bump:\n%s", out)
	}

	renamed := strings.Replace(original, "version = 1", "version = 2", 1)
	renamed = strings.ReplaceAll(renamed, `"code"`, `"implement"`)
	renamed = strings.Replace(renamed, `category = "implement"`, `category = "code"`, 1)
	renamed = strings.Replace(renamed, "[stations.code]", "[stations.implement]", 1)
	writeFile(t, flow, renamed)
	for _, args := range [][]string{{"validate", "--plan"}, nil} {
		if args == nil {
			commit(t, repo, "rename code without a map")
			args = []string{"validate", "--rev", "HEAD", "--plan"}
		}
		out := c.expect(2, repo, args...)
		if !strings.Contains(out, "policy apply would be refused") || !(strings.Contains(out, first+" is at delivery/code") || strings.Contains(out, second+" is at delivery/code")) ||
			!strings.Contains(out, "[migrate.from.1] stations = { code = ") || strings.Contains(out, "valid:") {
			t.Fatalf("%v without a migration map:\n%s", args, out)
		}
	}
	if !strings.Contains(c.expect(0, repo, "validate"), "valid:") {
		t.Fatal("plain validate (no --plan) changed")
	}

	writeFile(t, flow, renamed+"\n[migrate.from.1]\nstations = { code = \"implement\" }\n")
	for _, args := range [][]string{{"validate", "--plan"}, nil} {
		if args == nil {
			commit(t, repo, "map code to implement")
			args = []string{"validate", "--rev", "HEAD", "--plan"}
		}
		out := c.expect(0, repo, args...)
		for _, id := range []string{first, second} {
			if !strings.Contains(out, "would migrate "+id+" delivery/code -> implement") {
				t.Fatalf("%v does not preview %s:\n%s", args, id, out)
			}
		}
	}
	if station(t, c, repo, first) != "code" || station(t, c, repo, second) != "code" {
		t.Fatal("validate --plan moved an item")
	}
	if out := c.expect(0, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "migrated "+first+" delivery/code -> implement") ||
		!strings.Contains(out, "migrated "+second+" delivery/code -> implement") {
		t.Fatal(out)
	}
	if h := snapshotOf(t, project).Items[second].Hold; h == nil || h.Obligation != factory.Parked {
		t.Fatalf("the migrated %s is no longer parked: %+v", second, h)
	}
}
