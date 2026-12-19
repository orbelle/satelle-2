package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func newBlank(t *testing.T) *Factory {
	t.Helper()
	f, err := InitOwned(testutil.TempDir(t), "app", Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// setSourceDigest records sum as the item's digest, as an older binary did.
func setSourceDigest(t *testing.T, f *Factory, id, sum string) {
	t.Helper()
	if err := f.update(func(s *State) error { s.touch(id); s.Items[id].SourceDigest = sum; return nil }); err != nil {
		t.Fatal(err)
	}
}

// legacyStory is integration/testdata/pre-s09/legacy.md: raised by the
// pre-S09 binary (be7e329), whose ledger recorded the format 1 digest below.
const legacyStory = "+++\ntitle = \"Legacy story raised before S09\"\norigin = \"bootstrap\"\n+++\n## Intent\nOperators can see which agent holds each story.\n\n## Acceptance\n- Given a leased story, when I run satelle status, then holder, station and epoch are shown.\n\n## Notes\nKept in the body; not a field before S09.\n"

const (
	legacyDigest = "4ce9e8208564bb4bcd62776c2d9e01c0ab98068ad91a439cfee943e244a68c5d"
	// The format 2 digest of the same file, pinned so that a change to
	// StoryFile can never silently change a story's identity again.
	formatTwoDigest = "77dd636c8ead356b679716a4bec5932a41a43fc170cef83d3ec7679d78d335f4"
)

func TestDigestIsVersionedAndRecognisesFormatOne(t *testing.T) {
	st, err := ParseStory([]byte(legacyStory))
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Digest(); got != formatTwoDigest {
		t.Fatalf("format 2 digest changed: %s", got)
	}
	if !st.HasDigest(legacyDigest) || !st.HasDigest(formatTwoDigest) || st.HasDigest("") || st.HasDigest("00") {
		t.Fatal("HasDigest does not recognise exactly the two formats")
	}
	// The written-back ID and the source are not content.
	withID, err := WithID([]byte(legacyStory), "sto_7af4bb7c")
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseStory(withID)
	if err != nil || !again.HasDigest(legacyDigest) || again.Digest() != formatTwoDigest {
		t.Fatalf("id changed the content: %v", err)
	}
	// A labelled story did not exist before format 2: no legacy match.
	labelled := st
	labelled.Category = "fix"
	if labelled.HasDigest(legacyDigest) || labelled.Digest() == formatTwoDigest {
		t.Fatal("a labelled story matched an unlabelled one")
	}
	// AC2: a story with a risk did not exist before format 2 either, so a
	// risk alone is a change of content: no legacy match.
	risky := st
	risky.Risk = "high"
	if risky.HasDigest(legacyDigest) || risky.HasDigest(formatTwoDigest) {
		t.Fatal("a story with a risk matched one without")
	}
	changed := st
	changed.Body = strings.Replace(st.Body, "holder, station", "holder", 1)
	if changed.HasDigest(legacyDigest) || changed.HasDigest(formatTwoDigest) {
		t.Fatal("changed content kept its digest")
	}
}

// A file raised before format 2 is still refused as a duplicate by content,
// from another path or stdin, and leaves the ledger as it was.
func TestFormatOneStoryStaysRaisedOnce(t *testing.T) {
	f := newBlank(t)
	st, err := ParseStory([]byte(legacyStory))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = "stories/legacy.md"
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	setSourceDigest(t, f, r.ID, legacyDigest) // as the pre-S09 binary recorded it
	for _, source := range []string{"copy.md", "-"} {
		dup := st
		dup.Source = source
		if _, err := f.NewStory("bob", dup); err == nil || !strings.Contains(err.Error(), "already raised") {
			t.Fatalf("%s: a format 1 story was raised again: %v", source, err)
		}
	}
}

// AC2: a story that differs from a format 1 story only by its risk is a
// different story: it is raised, not refused as a duplicate.
func TestRiskyStoryIsNotAFormatOneDuplicate(t *testing.T) {
	f := newBlank(t)
	st, err := ParseStory([]byte(legacyStory))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = "stories/legacy.md"
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	setSourceDigest(t, f, r.ID, legacyDigest)
	risky := st
	risky.Source = "stories/risky.md"
	risky.Risk = "high"
	if _, err := f.NewStory("bob", risky); err != nil {
		t.Fatalf("a story with a risk was refused as a format 1 duplicate: %v", err)
	}
}

// Legacy Markdown never fails to parse for its headings: a section named
// like a front-matter key stays body text, and a repeated heading gathers
// its occurrences. Intent and Acceptance are read as before.
func TestLegacyHeadingsNeverFailParse(t *testing.T) {
	text := "+++\ntitle = \"x\"\n+++\n## Intent\nI.\n## Acceptance\n- Given a when b then c\n## Notes\none\n## Tags\nnot metadata\n## Notes\ntwo\n## Intent\nagain\n"
	st, err := ParseStory([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if st.Tags != nil || st.Sections["tags"] != "" || st.Sections["notes"] != "one\n\ntwo" || st.Sections["intent"] != "I.\n\nagain" ||
		st.Sections["acceptance"] != "- Given a when b then c" || !strings.Contains(st.Body, "## Tags\nnot metadata") {
		t.Fatalf("parsed %#v", st)
	}
	if f := st.Fields(); f["title"] != "x" || f["tags"] != "" {
		t.Fatalf("a heading shadowed metadata: %v", f)
	}
}
