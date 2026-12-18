package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// storyShape is the jidoka-delivery pack's story kind: every section the
// round trip must keep.
var storyShape = kernel.Shape{
	Criteria: "Acceptance criteria",
	Sections: []kernel.Section{
		{Heading: "Description", Required: true},
		{Heading: "Acceptance criteria", Required: true},
		{Heading: "Out of scope"},
	},
}

const fullBody = "## Description\nAs an owner, I want old stories archived, so that the directory stays small.\n\n" +
	"## Acceptance criteria\n1. Given a done story, when I archive, then its file is deleted.\n" +
	"2. Given a queued story, when I archive, then its file stays\n   and a line says why.\n\n" +
	"## Out of scope\nCommitting the removal."

// archiveRepo is a control checkout (repo/.satelle/satelle.toml, ledger in
// .satelle/runtime) with a delivery workflow and the story shape applied.
type archiveRepo struct {
	t             *testing.T
	f             *factory.Factory
	repo, project string
}

func newArchiveRepo(t *testing.T) *archiveRepo {
	t.Helper()
	return newStoryRepo(t, nil)
}

func newStoryRepo(t *testing.T, stories *kernel.StorySettings) *archiveRepo {
	t.Helper()
	repo := testutil.TempDir(t)
	project := filepath.Join(repo, ".satelle")
	runtime := filepath.Join(project, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"app\"\n[members.self]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	applyStoryPolicy(t, f, stories, strings.Repeat("a1", 20))
	return &archiveRepo{t: t, f: f, repo: repo, project: project}
}

func applyStoryPolicy(t *testing.T, f *factory.Factory, stories *kernel.StorySettings, revision string) {
	t.Helper()
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}, Shapes: map[string]kernel.Shape{"story": storyShape}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Stories = stories
		return p, revision, nil
	}); err != nil {
		t.Fatal(err)
	}
}

// raise writes a story file at rel and raises it from there; withID writes
// the minted id back as story new does.
func (r *archiveRepo) raise(rel, front, body string, withID bool) string {
	r.t.Helper()
	data := []byte("+++\n" + front + "+++\n" + body + "\n")
	st, err := factory.ParseStory(data)
	if err != nil {
		r.t.Fatal(err)
	}
	st.Source = rel
	res, err := r.f.NewStory("bob", st)
	if err != nil {
		r.t.Fatal(err)
	}
	if res.Item != nil && res.Item.AwaitsConfirmation() {
		confirmed(r.t, r.f, res.ID)
	}
	if withID {
		if data, err = factory.WithID(data, res.ID); err != nil {
			r.t.Fatal(err)
		}
	}
	r.write(rel, string(data))
	return res.ID
}

func (r *archiveRepo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *archiveRepo) exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(r.repo, filepath.FromSlash(rel)))
	return err == nil
}

func (r *archiveRepo) cancel(id string) {
	r.t.Helper()
	if err := r.f.CancelStory("bob", id, "obsolete", ""); err != nil {
		r.t.Fatal(err)
	}
}

func (r *archiveRepo) ledgerBytes() string {
	r.t.Helper()
	var all strings.Builder
	entries, err := os.ReadDir(r.f.Dir)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			data, _ := os.ReadFile(filepath.Join(r.f.Dir, e.Name()))
			all.WriteString(e.Name() + "\n" + string(data))
		}
	}
	return all.String()
}

// stories is a ledger with a story in every case archive meets.
func (r *archiveRepo) stories() map[string]string {
	ids := map[string]string{}
	// Done (a bootstrap story recorded as landed), its file carrying its id.
	ids["done"] = r.raise(".satelle/stories/done.md", "title = \"Landed\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"abc1234\"\n", "## Intent\nOld.", true)
	// Cancelled, its file carrying no id: held by the recorded digest.
	ids["cancelled"] = r.raise(".satelle/stories/cancelled.md", "title = \"Dropped\"\ncategory = \"feature\"\n", fullBody, false)
	r.cancel(ids["cancelled"])
	// Cancelled, raised from outside the stories directory.
	ids["elsewhere"] = r.raise("docs/elsewhere.md", "title = \"Elsewhere\"\n", "## Description\nAs a, I want b, so that c.", true)
	r.cancel(ids["elsewhere"])
	// Active, at the start station (backlog).
	ids["queued"] = r.raise(".satelle/stories/queued.md", "title = \"Queued\"\n", "## Description\nAs a, I want q, so that r.", true)
	// Cancelled, but its path now holds another, unraised story.
	ids["replaced"] = r.raise(".satelle/stories/replaced.md", "title = \"Replaced\"\n", "## Description\nOld text.", false)
	r.cancel(ids["replaced"])
	r.write(".satelle/stories/replaced.md", "+++\ntitle = \"Another\"\n+++\n## Description\nNew text.\n")
	// Cancelled, its id-less file edited after raising.
	ids["edited"] = r.raise(".satelle/stories/edited.md", "title = \"Edited\"\n", "## Description\nFirst draft.", false)
	r.cancel(ids["edited"])
	r.write(".satelle/stories/edited.md", "+++\ntitle = \"Edited\"\n+++\n## Description\nSecond draft.\n")
	// Cancelled, but its path now holds the queued story's id.
	ids["moved"] = r.raise(".satelle/stories/moved.md", "title = \"Moved\"\n", "## Description\nM.", true)
	r.cancel(ids["moved"])
	r.write(".satelle/stories/moved.md", "+++\nid = \""+ids["queued"]+"\"\ntitle = \"Queued\"\n+++\n")
	// A file no story was raised from.
	r.write(".satelle/stories/unraised.md", "+++\ntitle = \"Not raised\"\n+++\n")
	return ids
}

// AC1, AC2 and AC3: archive deletes the files of done and cancelled stories
// that still hold their story, one line each (ID, state, path), and writes
// nothing to the ledger; --dry-run prints the same lines and deletes
// nothing; every other file stays with one line saying why.
func TestStoryArchive(t *testing.T) {
	r := newArchiveRepo(t)
	ids := r.stories()
	g := globals{dir: r.f.Dir}
	before := r.ledgerBytes()

	dry, err := stdout(t, func() error { return storyArchive([]string{"--dry-run"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".satelle/stories/done.md", ".satelle/stories/cancelled.md", "docs/elsewhere.md"} {
		if !r.exists(rel) {
			t.Fatalf("AC2: dry run deleted %s", rel)
		}
	}
	if !strings.HasSuffix(dry, "dry run: 3 story files would be archived; nothing was deleted\n") {
		t.Fatalf("AC2: dry run summary:\n%s", dry)
	}

	out, err := stdout(t, func() error { return storyArchive(nil, g) })
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	dryLines := strings.Split(strings.TrimSpace(dry), "\n")
	if !slices.Equal(lines[:len(lines)-1], dryLines[:len(dryLines)-1]) {
		t.Fatalf("AC2: the dry run printed other lines:\n%s\n---\n%s", dry, out)
	}
	want := []string{
		ids["cancelled"] + " cancelled .satelle/stories/cancelled.md",
		ids["done"] + " done .satelle/stories/done.md",
		"keep .satelle/stories/edited.md: no longer holds the story raised from it as " + ids["edited"] + " (its content changed)",
		"keep .satelle/stories/moved.md: now holds story " + ids["queued"] + ", not " + ids["moved"],
		"keep .satelle/stories/queued.md: " + ids["queued"] + " is queued at backlog; only done or cancelled stories are archived",
		"keep .satelle/stories/replaced.md: no longer holds the story raised from it as " + ids["replaced"] + " (its content changed)",
		"keep .satelle/stories/unraised.md: no ledger item: no story was raised from this path and the file carries no id",
		ids["elsewhere"] + " cancelled docs/elsewhere.md",
	}
	slices.Sort(want)
	got := slices.Clone(lines[:len(lines)-1])
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("AC1/AC3 lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(lines[len(lines)-1], "archived 3 story files") {
		t.Fatalf("summary: %s", lines[len(lines)-1])
	}
	for rel, kept := range map[string]bool{
		".satelle/stories/done.md": false, ".satelle/stories/cancelled.md": false, "docs/elsewhere.md": false,
		".satelle/stories/queued.md": true, ".satelle/stories/replaced.md": true, ".satelle/stories/edited.md": true,
		".satelle/stories/moved.md": true, ".satelle/stories/unraised.md": true,
	} {
		if r.exists(rel) != kept {
			t.Errorf("AC1/AC3: %s exists=%v, want %v", rel, !kept, kept)
		}
	}
	if r.ledgerBytes() != before {
		t.Fatal("AC1: archive wrote to the ledger")
	}
	// Run again: nothing left to archive.
	again, err := stdout(t, func() error { return storyArchive(nil, g) })
	if err != nil || !strings.HasSuffix(again, "archived 0 story files\n") {
		t.Fatalf("second run: %v\n%s", err, again)
	}
}

// AC4: named IDs limit archive to those stories, with the same checks; an
// unfinished or unknown ID is refused, naming its state, deleting nothing.
func TestStoryArchiveNamedIDs(t *testing.T) {
	r := newArchiveRepo(t)
	ids := r.stories()
	g := globals{dir: r.f.Dir}

	out, err := stdout(t, func() error { return storyArchive([]string{ids["done"], "--dry-run", ids["replaced"]}, g) })
	if err != nil {
		t.Fatal(err)
	}
	if want := ids["done"] + " done .satelle/stories/done.md\nkeep .satelle/stories/replaced.md: no longer holds the story raised from it as " +
		ids["replaced"] + " (its content changed)\ndry run: 1 story files would be archived; nothing was deleted\n"; out != want {
		t.Fatalf("AC4 dry run:\n%s\nwant:\n%s", out, want)
	}

	for _, id := range []string{ids["queued"], "sto_00000000"} {
		out, err := stdout(t, func() error { return storyArchive([]string{ids["cancelled"], id}, g) })
		if !errors.Is(err, errRefused) || out != "" {
			t.Fatalf("AC4: %s was not refused: %v\n%s", id, err, out)
		}
		if id == ids["queued"] && !strings.Contains(err.Error(), ids["queued"]+" is queued at backlog") {
			t.Fatalf("AC4: the refusal does not name the state: %v", err)
		}
	}
	if !r.exists(".satelle/stories/cancelled.md") {
		t.Fatal("AC4: a refused archive deleted a file")
	}

	out, err = stdout(t, func() error { return storyArchive([]string{ids["cancelled"]}, g) })
	if err != nil || out != ids["cancelled"]+" cancelled .satelle/stories/cancelled.md\narchived 1 story files; the ledger holds them (satelle story export ID writes one out again); commit the removal\n" {
		t.Fatalf("AC4: %v\n%s", err, out)
	}
	if r.exists(".satelle/stories/cancelled.md") || !r.exists(".satelle/stories/done.md") {
		t.Fatal("AC4: archive went beyond the named story")
	}
	// A named story with no file left says so, by its ID.
	out, err = stdout(t, func() error { return storyArchive([]string{ids["cancelled"]}, g) })
	if want := "keep " + ids["cancelled"] + ": nothing to archive: its file .satelle/stories/cancelled.md is not in the working tree\narchived 0 story files\n"; err != nil || out != want {
		t.Fatalf("AC4 again: %v\n%s\nwant:\n%s", err, out, want)
	}

	// A named story whose file is still there but no longer parses, or is
	// not a regular file, gets one line for that file and no second line
	// claiming the file is missing.
	r.write(".satelle/stories/edited.md", "+++\nnot toml\n")
	out, err = stdout(t, func() error { return storyArchive([]string{ids["edited"]}, g) })
	if err != nil || strings.Count(out, "\n") != 2 || !strings.HasPrefix(out, "keep .satelle/stories/edited.md: does not parse as a story: ") ||
		strings.Contains(out, "not in the working tree") {
		t.Fatalf("AC3/AC4 unparseable: %v\n%s", err, out)
	}
	moved := filepath.Join(r.repo, ".satelle", "stories", "moved.md")
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(moved, 0o700); err != nil {
		t.Fatal(err)
	}
	out, err = stdout(t, func() error { return storyArchive([]string{ids["moved"]}, g) })
	if want := "keep .satelle/stories/moved.md: not a regular file\narchived 0 story files\n"; err != nil || out != want {
		t.Fatalf("AC3/AC4 not a regular file: %v\n%s\nwant:\n%s", err, out, want)
	}
}

// AC5: export writes the story file from the ledger (front matter and every
// section of the story kind, criteria numbered), and it parses back to the
// item's fields and criteria; --out writes a new file only.
func TestStoryExportRoundTrip(t *testing.T) {
	r := newArchiveRepo(t)
	front := "title = \"Archive stories\"\nworkflow = \"delivery\"\ncategory = \"feature\"\ntags = [\"stories\", \"surface:cli\"]\n"
	id := r.raise(".satelle/stories/full.md", front, fullBody, true)
	r.cancel(id)
	g := globals{dir: r.f.Dir}
	if _, err := stdout(t, func() error { return storyArchive(nil, g) }); err != nil || r.exists(".satelle/stories/full.md") {
		t.Fatalf("archive: %v", err)
	}

	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	if len(it.Criteria) != 2 {
		t.Fatalf("criteria were not numbered at placement: %+v", it.Criteria)
	}
	out, err := stdout(t, func() error { return storyExport([]string{id}, g) })
	if err != nil {
		t.Fatal(err)
	}
	back, err := factory.ParseStory([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if back.ID != id || back.Title != "Archive stories" || back.Member != "self" || back.Workflow != "delivery" ||
		back.Category != "feature" || !slices.Equal(back.Tags, []string{"stories", "surface:cli"}) {
		t.Fatalf("front matter: %+v\n%s", back, out)
	}
	for _, sec := range storyShape.Sections {
		if back.Sections[kernel.SectionField(sec.Heading)] == "" || !strings.Contains(out, "## "+sec.Heading+"\n") {
			t.Fatalf("section %q missing:\n%s", sec.Heading, out)
		}
	}
	if !strings.Contains(out, "\n1. Given a done story") || !strings.Contains(out, "\n2. Given a queued story") {
		t.Fatalf("criteria are not numbered:\n%s", out)
	}
	if !reflect.DeepEqual(back.Fields(), it.Fields) {
		t.Fatalf("fields:\n%v\nwant\n%v", back.Fields(), it.Fields)
	}
	if got := factory.Criteria(storyShape, back.Fields()); !reflect.DeepEqual(got, it.Criteria) {
		t.Fatalf("criteria: %+v, want %+v", got, it.Criteria)
	}
	// The exported file is the story as raised: it holds it by id and by digest.
	back.ID = ""
	if back.Holds(it) != nil || !back.HasDigest(it.SourceDigest) {
		t.Fatal("the exported file does not hold the story it came from")
	}

	// An item with no body (a jidoka correction story) gets each field as
	// its section, the criteria numbered from the item.
	bodyless := &factory.Item{ID: "sto_0000beef", Kind: "story", Member: "self", Workflow: "delivery", Category: "process",
		Tags: []string{"jidoka"}, Fields: map[string]string{"title": "Correct process", "origin": "jidoka",
			"description": "As an owner, I want x, so that y.", "acceptance-criteria": "1. Given a, when b, then c.\n2. Given d, when e, then f.",
			"out-of-scope": "Nothing.", "evidence": "sto_1 event 4", "signature": "abc"}}
	bodyless.Criteria = factory.Criteria(storyShape, bodyless.Fields)
	s.Items[bodyless.ID] = bodyless
	data, err := exportStory(s, bodyless.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := "## Description\nAs an owner, I want x, so that y.\n\n## Acceptance criteria\n1. Given a, when b, then c.\n2. Given d, when e, then f.\n\n" +
		"## Out of scope\nNothing.\n\n## Evidence\nsto_1 event 4\n\n## Signature\nabc\n"; !strings.HasSuffix(string(data), want) {
		t.Fatalf("bodyless export:\n%s", data)
	}
	parsed, err := factory.ParseStory(data)
	if err != nil {
		t.Fatal(err)
	}
	fields := parsed.Fields()
	delete(fields, "body")
	if !reflect.DeepEqual(fields, bodyless.Fields) || !reflect.DeepEqual(factory.Criteria(storyShape, fields), bodyless.Criteria) {
		t.Fatalf("bodyless round trip: %v", fields)
	}

	// A story never placed under the shape holds no criteria (a bootstrap
	// story recorded as done, one cancelled in backlog, one raised before
	// the shape was applied): it exports from its body, which keeps the
	// criteria text, and is not refused for criteria it never had.
	landed := r.raise(".satelle/stories/landed.md", "title = \"Landed\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"abc1234\"\n", fullBody, true)
	raised, err := factory.ParseStory([]byte("+++\ntitle = \"Unplaced\"\n+++\n" + fullBody + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	unplaced := &factory.Item{ID: "sto_0000cafe", Kind: "story", Member: "self", Workflow: "delivery", Fields: raised.Fields()}
	if s, err = r.f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	s.Items[unplaced.ID] = unplaced
	for _, sid := range []string{landed, unplaced.ID} {
		if len(s.Items[sid].Criteria) != 0 {
			t.Fatalf("%s holds criteria; the case needs an unplaced story", sid)
		}
		data, err := exportStory(s, sid)
		if err != nil {
			t.Fatalf("AC5 unplaced %s: %v", sid, err)
		}
		if !strings.Contains(string(data), "## Acceptance criteria\n1. Given a done story") {
			t.Fatalf("AC5 unplaced %s lost its criteria:\n%s", sid, data)
		}
	}

	// --out writes a new file, and never overwrites one.
	dest := filepath.Join(r.repo, ".satelle", "stories", "full.md")
	if _, err := stdout(t, func() error { return storyExport([]string{id, "--out", dest}, g) }); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(dest); string(data) != out {
		t.Fatalf("--out wrote:\n%s", data)
	}
	if _, err := stdout(t, func() error { return storyExport([]string{id, "--out", dest}, g) }); !errors.Is(err, errRefused) {
		t.Fatalf("an existing file was overwritten: %v", err)
	}
	for _, args := range [][]string{nil, {"--out", dest}, {id, "extra"}} {
		if err := storyExport(args, g); err == nil || err.Error() != exportUsage {
			t.Fatalf("export %v: %v", args, err)
		}
	}
	if _, err := stdout(t, func() error { return storyExport([]string{"sto_00000000"}, g) }); !errors.Is(err, errRefused) {
		t.Fatalf("unknown story: %v", err)
	}
}

// AC6: a new story written at an archived file's path is refused at
// intake, naming the archived item and saying to use a new file name.
func TestArchivedPathIsNotRaisedAgain(t *testing.T) {
	r := newArchiveRepo(t)
	ids := r.stories()
	g := globals{dir: r.f.Dir}
	if _, err := stdout(t, func() error { return storyArchive(nil, g) }); err != nil || r.exists(".satelle/stories/done.md") {
		t.Fatalf("archive: %v", err)
	}
	r.write(".satelle/stories/done.md", "+++\ntitle = \"A new story\"\n+++\n## Description\nAs a, I want new, so that n.\n")
	_, err := stdout(t, func() error {
		return storyNew(context.Background(), r.f.Dir, r.project, "bob", filepath.Join(r.repo, ".satelle", "stories", "done.md"), "")
	})
	if !errors.Is(err, errRefused) {
		t.Fatalf("AC6: raised again: %v", err)
	}
	for _, want := range []string{".satelle/stories/done.md was already raised as " + ids["done"], "(done; its file may have been archived",
		"satelle story export " + ids["done"], "use a new file name"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC6: refusal lacks %q: %v", want, err)
		}
	}
}

// AC7: doctor's advisory counts finished stories' files and names satelle
// story archive; help stories describes archive and export and what the
// tracked directory holds.
func TestDoctorAdvisoryAndHelp(t *testing.T) {
	r := newArchiveRepo(t)
	r.stories()
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	line := archiveAdvisory(finishedStoryFiles(s, r.project))
	if !strings.Contains(line, "advisory: 3 done or cancelled stories' files") || !strings.Contains(line, "satelle story archive") {
		t.Fatalf("advisory: %q", line)
	}
	if _, err := stdout(t, func() error { return storyArchive(nil, globals{dir: r.f.Dir}) }); err != nil {
		t.Fatal(err)
	}
	if line := archiveAdvisory(finishedStoryFiles(s, r.project)); line != "" {
		t.Fatalf("advisory after archive: %q", line)
	}
	topic, _ := help.Lookup("stories")
	for _, want := range []string{"satelle story archive [--dry-run] [--raised] [ID...]", "satelle story export ID [--out FILE]",
		"holds active and backlog stories", "satelle doctor"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("help stories lacks %q", want)
		}
	}
	commands, _ := help.Lookup("commands")
	for _, want := range []string{"satelle story archive [--dry-run] [--raised] [ID...]", "satelle story export ID [--out FILE]"} {
		if !strings.Contains(commands.Body, want) {
			t.Errorf("help commands lacks %q", want)
		}
	}
}
