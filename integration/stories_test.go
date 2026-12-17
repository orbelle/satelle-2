package integration

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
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
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "planner,developer,intake")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	return repo, project
}

// The owner's story format: a template from the applied kind, BDD stories
// checked at intake in observe (recorded, never blocked), addressable
// criteria in the ledger and the frame, and story list filters.
func TestStoryFormatTemplateIntakeAndList(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project := packRepo(t, c)

	// Before any policy declares a shape: the minimal file; other kinds are refused.
	if out := c.expect(0, repo, "story", "template"); !strings.Contains(out, "No applied policy declares a shape") || strings.Contains(out, "\n## ") ||
		strings.Contains(strings.ToLower(out), "given") {
		t.Fatalf("the template without a shape prescribes sections: %s", out)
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
	writeFile(t, bad, "+++\ntitle = \"Half shaped\"\ncategory = \"idea\"\ntags = [\"surface:tui\", \"priority:high\"]\n+++\n## Description\nMake it better.\n\n## Acceptance criteria\n1. Given a story, when I list, then it shows.\n2. It is fast.\n3. Given a story, when I list, then\n")
	badID := strings.TrimSpace(c.expect(0, repo, "story", "new", bad))

	// Legacy Markdown with extra headings is raised and placed; the pack's
	// shape reports what it lacks, in observe, and blocks nothing.
	legacy := strings.TrimSpace(c.expect(0, repo, "story", "new", writeTemp(t, legacyMarkdown)))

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
	if r.Result != "reject" || len(r.Findings) != 1 || strings.Join(r.Findings[0].Criteria, ",") != "AC2,AC3" || refusals[badID] != 1 {
		t.Fatalf("malformed story: %+v (%d would_refuse)", r, refusals[badID])
	}
	for _, want := range []string{`field "description" must match`, `"category": "idea" is not one of`, `field "AC2" must match`} {
		if !strings.Contains(r.Findings[0].Text, want) {
			t.Errorf("finding lacks %q: %s", want, r.Findings[0].Text)
		}
	}
	if r := results[legacy]; r.Result != "reject" || refusals[legacy] != 1 || s.Items[legacy].Station != "code" || !strings.Contains(r.Findings[0].Text, `"description" is required`) {
		t.Fatalf("legacy story under the pack: %+v (%d would_refuse)", r, refusals[legacy])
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
	if g, b := rows[goodID], rows[badID]; g.Criteria != 2 || g.Category != "feature" || strings.Join(g.Tags, ",") != "surface:cli" || g.Station != "code" ||
		b.Criteria != 3 || b.Station != "code" || b.WouldRefuse != 1 {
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
		{nil, []string{early, goodID, badID, legacy}},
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

// legacyMarkdown is a valid pre-S09 story with headings S09 must tolerate: a
// section named like a front-matter key and a repeated section.
const legacyMarkdown = "+++\ntitle = \"Legacy headings\"\n+++\n## Intent\nOperators see holders.\n\n## Acceptance\n- Given a leased story, when I run status, then the holder is shown.\n\n## Notes\nfirst\n\n## Tags\nnot metadata\n\n## Notes\nsecond\n"

// Under the policy stories had before S09 (intent and acceptance fields), legacy
// Markdown with extra headings still raises, places and passes its gate.
func TestLegacyMarkdownUnderTheOldPolicy(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@example.com:app.git\"\n")
	writeFile(t, filepath.Join(project, "gates.toml"), "[gates]\nstory-shape = { kind = \"check\", builtin = \"fields\", fields = [\n  { field = \"intent\", op = \"present\" }, { field = \"acceptance\", op = \"matches\", value = \"(?m)^- Given .+ when .+ then \" } ] }\n")
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"backlog\"\n[stations]\nbacklog = { gates = [\"story-shape\"], return = \"backlog\", rounds = 2, next = \"done\" }\ndone = { terminal = true }\n")
	commit(t, repo, "old policy")
	c.expect(0, repo, "policy", "apply", "main")
	id := strings.TrimSpace(c.expect(0, repo, "story", "new", writeTemp(t, legacyMarkdown)))
	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	if it.Station != "done" || it.Fields["notes"] != "first\n\nsecond" || it.Fields["tags"] != "" || len(it.Tags) != 0 {
		t.Fatalf("legacy story: %+v", it)
	}
	for _, e := range s.Events {
		if e.Operation == factory.OpWouldRefuse {
			t.Fatalf("legacy story refused under the old policy: %+v", e)
		}
	}
	// Malformed TOML and an invalid identity are still refused.
	c.expect(1, repo, "story", "new", writeTemp(t, "+++\ntitle = x\n+++\n"))
	c.expect(1, repo, "story", "new", writeTemp(t, "+++\ntitle = \"x\"\nid = \"nope\"\n+++\n"))
}

// A ledger written by the pre-S09 binary (testdata/pre-s09, story raised from
// stories/legacy.md with the format 1 digest): the same content is still a
// duplicate, refused with the ledger byte for byte unchanged, and story done
// still writes back into the unchanged, ID-less file.
func TestPreS09LedgerKeepsStoryIdentity(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	runtime := filepath.Join(repo, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, ".satelle", "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@example.com:app.git\"\n")
	writeFile(t, filepath.Join(runtime, "state.json"), mustRead(t, filepath.Join("testdata", "pre-s09", "state.json")))
	writeFile(t, filepath.Join(runtime, "lock"), "") // the store's lock file, as init leaves it
	story := mustRead(t, filepath.Join("testdata", "pre-s09", "legacy.md"))
	writeFile(t, filepath.Join(repo, "stories", "legacy.md"), story)
	writeFile(t, filepath.Join(repo, "stories", "copy.md"), story)

	// The first command imports state.json into ledger.db; the ledger it
	// holds is the file's, unchanged by a refused duplicate. The file
	// predates the integrity digest, which the import seals it with.
	unsealed := func() string {
		s, err := factory.ReadSnapshot(runtime)
		if err != nil {
			t.Fatal(err)
		}
		s.Integrity = ""
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	want := unsealed()
	for _, args := range [][]string{{"story", "new", "stories/copy.md"}, {"story", "new", "-"}} {
		code, out, errOut := c.exec(repo, story, nil, append([]string{"-actor", "bob"}, args...)...)
		if code != 2 || !strings.Contains(out+errOut, "already raised") {
			t.Fatalf("%v: %d %s%s", args, code, out, errOut)
		}
		if _, err := os.Stat(filepath.Join(runtime, factory.LedgerDB)); err != nil {
			t.Fatalf("%v: state.json was not imported: %v", args, err)
		}
		if unsealed() != want {
			t.Fatalf("%v: a refused duplicate changed the ledger", args)
		}
	}
	if mustRead(t, filepath.Join(repo, "stories", "copy.md")) != story {
		t.Fatal("the refused copy was written to")
	}
	out := c.expect(0, repo, "-actor", "bob", "story", "done", "sto_7af4bb7c", "--revision", "abc1234")
	if strings.Contains(out, "warning") {
		t.Fatalf("done did not write back: %s", out)
	}
	if got := mustRead(t, filepath.Join(repo, "stories", "legacy.md")); !strings.Contains(got, "state = \"done\"\nrevision = \"abc1234\"\n+++") {
		t.Fatalf("written back: %s", got)
	}
}

// Category routing through the CLI: satelle.toml routes categories to
// workflows on a member, satelle policy apply and satelle story new place by
// it from the applied policy, and validate reports a bad route.
func TestStoriesRouteByCategory(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project := packRepo(t, c)
	writeFile(t, filepath.Join(project, "workflows", "docs.toml"), strings.Replace(runnableDeliveryTOML, `name = "delivery"`, `name = "docs"`, 1))
	settingsPath := filepath.Join(project, "satelle.toml")
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	settings := string(data) + "\n[members.self.workflows]\nfeature = \"delivery\"\ndocs = \"docs\"\n"
	writeFile(t, settingsPath, settings)
	n := 0
	story := func(category, workflow string) string {
		n++
		front := "title = \"" + category + workflow + strconv.Itoa(n) + "\"\ncategory = \"" + category + "\"\n"
		if workflow != "" {
			front += "workflow = \"" + workflow + "\"\n"
		}
		return writeTemp(t, "+++\n"+front+"+++\n## Description\nAs a dev, I want x, so that y.\n## Acceptance criteria\n1. Given a, when b, then c.\n")
	}
	// AC1: an unplaced docs story is placed on docs at policy apply.
	early := strings.TrimSpace(c.expect(0, repo, "story", "new", story("docs", "")))
	c.expect(0, repo, "validate")
	commit(t, repo, "route by category")
	if out := c.expect(0, repo, "policy", "apply", "main"); !strings.Contains(out, "placed "+early+" at docs/backlog") {
		t.Fatalf("apply: %s", out)
	}
	// AC5: the working tree's satelle.toml is edited after apply; routing
	// still follows the applied policy in the ledger.
	writeFile(t, settingsPath, strings.Replace(settings, "docs = \"docs\"", "docs = \"delivery\"", 1))
	docs := strings.TrimSpace(c.expect(0, repo, "story", "new", story("docs", "")))          // AC1
	fix := strings.TrimSpace(c.expect(0, repo, "story", "new", story("fix", "")))            // AC2
	named := strings.TrimSpace(c.expect(0, repo, "story", "new", story("docs", "delivery"))) // AC3
	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{early: "docs", docs: "docs", fix: "delivery", named: "delivery"} {
		if got := s.Items[id].Workflow; got != want {
			t.Errorf("%s placed on %q, want %q", id, got, want)
		}
	}
	// AC4: validate points at the bad route.
	writeFile(t, settingsPath, strings.Replace(settings, "docs = \"docs\"", "docs = \"nowhere\"\nidea = \"docs\"", 1))
	out := c.expect(2, repo, "validate")
	for _, want := range []string{`members.self.workflows.docs`, `undeclared workflow "nowhere"`, `members.self.workflows.idea`, `category "idea" is not declared`} {
		if !strings.Contains(out, want) {
			t.Fatalf("validate lacks %q: %s", want, out)
		}
	}
	// AC6: the help topics document routing and its precedence.
	for _, topic := range []string{"stories", "workflows"} {
		if out := c.expect(0, repo, "help", topic); !strings.Contains(out, "members.<m>.workflows") {
			t.Fatalf("help %s lacks category routing: %s", topic, out)
		}
	}
}

// story new mints every new story id: an id line is accepted only for a
// story the ledger already has.
func TestStoryNewMintsEveryID(t *testing.T) {
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	runtime := filepath.Join(repo, ".satelle", "runtime")

	// AC1: no id line: a new id is minted, written back and the story raised.
	minted := filepath.Join(repo, "stories", "minted.md")
	writeFile(t, minted, "+++\ntitle = \"Minted\"\n+++\n## Intent\nminted\n")
	id := strings.TrimSpace(c.expect(0, repo, "story", "new", minted))
	if !strings.HasPrefix(mustRead(t, minted), "+++\nid = \""+id+"\"\n") {
		t.Fatalf("AC1: id %q not written back: %s", id, mustRead(t, minted))
	}
	if s, err := factory.ReadSnapshot(runtime); err != nil || s.Items[id] == nil {
		t.Fatalf("AC1: %s not raised: %v", id, err)
	}
	ledgerBytes := mustRead(t, filepath.Join(runtime, "state.json"))

	// AC2 and AC4: an id the ledger lacks, or a malformed one, exits 1 with
	// the same message; neither the ledger nor the file changes.
	absent := "sto_b1a7c301"
	if id == absent {
		absent = "sto_b1a7c302"
	}
	for _, chosen := range []string{absent, "sto_B1A7C301", "sto_b1a7c30", "improve-01", "xyz_b1a7c301", ""} {
		text := "+++\nid = \"" + chosen + "\"\ntitle = \"Chosen " + chosen + "\"\n+++\n## Intent\nchosen\n"
		path := writeTemp(t, text)
		out := c.expect(1, repo, "story", "new", path)
		if !strings.Contains(out, "ids are minted by Satelle") || !strings.Contains(out, "remove the id line") {
			t.Fatalf("AC2/AC4 %q: %s", chosen, out)
		}
		if mustRead(t, filepath.Join(runtime, "state.json")) != ledgerBytes || mustRead(t, path) != text {
			t.Fatalf("AC2/AC4 %q: a refused story was recorded or its file edited", chosen)
		}
	}

	// AC3: an id the ledger has is refused as today (exit 2), naming the item.
	again := writeTemp(t, "+++\nid = \""+id+"\"\ntitle = \"Another\"\n+++\n## Intent\nanother\n")
	if out := c.expect(2, repo, "story", "new", again); !strings.Contains(out, "already raised") || !strings.Contains(out, id) || !strings.Contains(out, `"Minted"`) {
		t.Fatalf("AC3: %s", out)
	}
	if mustRead(t, filepath.Join(runtime, "state.json")) != ledgerBytes {
		t.Fatal("AC3: a refused duplicate changed the ledger")
	}

	// AC5: satelle help stories states that ids are minted.
	if out := c.expect(0, repo, "help", "stories"); !strings.Contains(out, "ids are minted by Satelle") {
		t.Fatalf("AC5: %s", out)
	}
}
