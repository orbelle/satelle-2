package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// AC2, AC3: satelle validate --plan (on the working tree and with --rev)
// previews what policy apply would do to the items in flight: every
// migration a [migrate.from.N] map makes (item, workflow, old and new
// station), or the error that would refuse the apply (a removed station
// without a map, a changed workflow without a higher version), and it
// writes nothing.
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
	copyPack(t, "jidoka-delivery", project)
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
	// AC2: one item is active, the other parked by a person; the preview
	// covers both.
	c.expect(0, repo, "park", second, "--why", "hold it while the policy changes")
	if h := snapshotOf(t, project).Items[second].Hold; h == nil || h.Obligation != factory.Parked {
		t.Fatalf("%s is not parked: %+v", second, h)
	}

	if out := c.expect(0, repo, "validate", "--plan"); !strings.Contains(out, "No item migrations") || !strings.Contains(out, "valid:") {
		t.Fatalf("unchanged policy:\n%s", out)
	}

	// AC3: a changed workflow without a version bump is refused by apply,
	// so validate --plan reports it.
	original := read(t, flow)
	writeFile(t, flow, strings.Replace(original, "rounds = 2, next", "rounds = 4, next", 1))
	if out := c.expect(2, repo, "validate", "--plan"); !strings.Contains(out, "policy apply would be refused") ||
		!strings.Contains(out, "workflow delivery changed without a version increase") || strings.Contains(out, "valid:") {
		t.Fatalf("changed workflow without a version bump:\n%s", out)
	}

	// AC3: a removed station under an active item, with no migration map.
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

	// AC2: with the map, every move is previewed and nothing is written.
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
