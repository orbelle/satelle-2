package integration

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

// packRepo is an initialised repository on main whose .satelle/ holds the
// jidoka-delivery pack as shipped, committed and applied.
func packRepo(t *testing.T, c *cli) (repo, project string) {
	t.Helper()
	repo = filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project = filepath.Join(repo, ".satelle")
	pack, err := fs.Sub(policy.Packs, "packs/jidoka-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WalkDir(pack, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "pack.toml" {
			return err
		}
		data, err := fs.ReadFile(pack, name)
		if err == nil {
			writeFile(t, filepath.Join(project, name), string(data))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "planner,developer,intake")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	return repo, project
}

// The owner's story format: a template from the applied kind, BDD stories
// checked at intake in observe (recorded, never blocked), addressable
// criteria in the ledger and the frame, and story list filters.
func TestStoryFormatTemplateIntakeAndList(t *testing.T) {
	c := newCLI(t)
	repo, project := packRepo(t, c)

	// Before any policy declares a shape: the minimal file; other kinds are refused.
	if out := c.expect(0, repo, "story", "template"); !strings.Contains(out, "No applied policy declares a shape") || !strings.Contains(out, "## Intent") {
		t.Fatalf("minimal template: %s", out)
	}
	c.expect(2, repo, "story", "template", "goal")
	early := strings.TrimSpace(c.expect(0, repo, "story", "new", writeTemp(t, "+++\ntitle = \"Raised early\"\ncategory = \"chore\"\n+++\n## Description\nAs a dev, I want x, so that y.\n## Acceptance criteria\n1. Given a, when b, then c.\n")))

	rev := commit(t, repo, "jidoka-delivery")
	if out := c.expect(0, repo, "policy", "apply", "main"); !strings.Contains(out, "placed "+early+" at delivery/backlog") {
		t.Fatalf("apply: %s", out)
	}

	// The template comes from the applied kinds/story.toml.
	tmpl := c.expect(0, repo, "story", "template")
	for _, want := range []string{"applied policy " + rev[:12], "## Description\nAs a <role>", "## Acceptance criteria\n1. Given", "## Out of scope",
		"category = \"\"   # one of: feature, fix, chore, docs, process (required)", "addressed AC1, AC2"} {
		if !strings.Contains(tmpl, want) {
			t.Fatalf("template lacks %q:\n%s", want, tmpl)
		}
	}
	if code, _, errOut := c.exec(repo, tmpl, nil, "story", "new", "-"); code != 1 || !strings.Contains(errOut, "title is required") {
		t.Fatalf("an unfilled template was raised: %d %s", code, errOut)
	}
	// Filled in as the comments say, the template raises a story that passes story-shape.
	filled := strings.NewReplacer("title = \"\"", "title = \"Lease holder in status\"", "category = \"\"", "category = \"feature\"",
		"tags = []", "tags = [\"surface:cli\"]").Replace(tmpl)
	good := filepath.Join(repo, "stories", "lease.md")
	writeFile(t, good, filled)
	goodID := strings.TrimSpace(c.expect(0, repo, "story", "new", good))

	// A malformed story is raised and placed (observe), its fault recorded, citing AC2.
	bad := filepath.Join(repo, "stories", "bad.md")
	writeFile(t, bad, "+++\ntitle = \"Half shaped\"\ncategory = \"idea\"\ntags = [\"surface:tui\", \"priority:high\"]\n+++\n## Description\nMake it better.\n\n## Acceptance criteria\n1. Given a story, when I list, then it shows.\n2. It is fast.\n")
	badID := strings.TrimSpace(c.expect(0, repo, "story", "new", bad))

	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]factory.CheckResult{}
	refusals := map[string]int{}
	for _, e := range s.Events {
		switch e.Operation {
		case factory.OpGateResult:
			var r factory.CheckResult
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				t.Fatal(err)
			}
			results[e.Subject] = r
		case factory.OpWouldRefuse:
			refusals[e.Subject]++
		}
	}
	if r := results[goodID]; r.Gate != "story-shape" || r.Result != "pass" || refusals[goodID] != 0 {
		t.Fatalf("well-shaped story: %+v (%d would_refuse)", r, refusals[goodID])
	}
	r := results[badID]
	if r.Result != "reject" || len(r.Findings) != 1 || strings.Join(r.Findings[0].Criteria, ",") != "AC2" || refusals[badID] != 1 {
		t.Fatalf("malformed story: %+v (%d would_refuse)", r, refusals[badID])
	}
	for _, want := range []string{`field "description" must match`, `"category": "idea" is not one of`, `field "AC2" must match`} {
		if !strings.Contains(r.Findings[0].Text, want) {
			t.Errorf("finding lacks %q: %s", want, r.Findings[0].Text)
		}
	}
	if it := s.Items[goodID]; len(it.Criteria) != 2 || it.Criteria[0].ID != "AC1" || !strings.HasPrefix(it.Criteria[0].Text, "Given <a context>") {
		t.Fatalf("criteria: %+v", it.Criteria)
	}
	if s.Items[early].Station != "backlog" || len(s.Items[early].Criteria) != 1 {
		t.Fatalf("a story placed at apply was checked or not numbered: %+v", s.Items[early])
	}

	// The frame carries tags, category and the criteria count; observe advanced both stories.
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	rows := map[string]frame.Story{}
	for _, row := range fr.Stories {
		rows[row.ID] = row
	}
	if g, b := rows[goodID], rows[badID]; g.Criteria != 2 || g.Category != "feature" || strings.Join(g.Tags, ",") != "surface:cli" || g.Station != "plan" ||
		b.Criteria != 2 || b.Station != "plan" || b.WouldRefuse != 1 {
		t.Fatalf("frame rows: %+v %+v", g, b)
	}

	// story list filters by tag, category and state, from the ledger.
	list := func(args ...string) []string {
		t.Helper()
		var got []frame.Story
		if err := json.Unmarshal([]byte(c.expect(0, repo, append([]string{"story", "list", "--json"}, args...)...)), &got); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, row := range got {
			ids = append(ids, row.ID)
		}
		return ids
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{nil, []string{early, goodID, badID}},
		{[]string{"--tag", "surface:cli"}, []string{goodID}},
		{[]string{"--tag", "surface:tui", "--tag", "priority:high"}, []string{badID}},
		{[]string{"--tag", "surface:tui", "--tag", "surface:cli"}, nil},
		{[]string{"--category", "chore"}, []string{early}},
		{[]string{"--state", "queued", "--category", "feature"}, []string{goodID}},
		{[]string{"--state", "done"}, nil},
	} {
		if got := list(tt.args...); strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("story list %v: %v, want %v", tt.args, got, tt.want)
		}
	}
	text := c.expect(0, repo, "story", "list", "--tag", "surface:cli")
	if !strings.Contains(text, "ID") || !strings.Contains(text, goodID) || !strings.Contains(text, "surface:cli") || strings.Contains(text, badID) {
		t.Fatalf("story list: %s", text)
	}
	if out := c.expect(1, repo, "story", "list", "--state", "busy"); !strings.Contains(out, "unknown state") {
		t.Fatal(out)
	}
	if out := c.expect(0, repo, "help", "stories"); !strings.Contains(out, "satelle story template") || !strings.Contains(out, "AC1, AC2") {
		t.Fatal(out)
	}
}
