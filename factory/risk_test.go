package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// AC2, AC7: a story file may declare risk low, medium or high; the item
// carries it, the export keeps it, and any other value is refused by
// satelle story new (ParseStory, and NewStory at the hub).
func TestStoryRiskKey(t *testing.T) {
	st, err := ParseStory([]byte("+++\ntitle = \"Risky\"\nmember = \"satelle-2\"\nrisk = \"high\"\n+++\n## Intent\nx\n"))
	if err != nil || st.Risk != "high" {
		t.Fatalf("parsed %+v %v", st, err)
	}
	if again, err := ParseStory(st.Render()); err != nil || again.Risk != "high" {
		t.Fatalf("render round trip: %+v %v", again, err)
	}
	plain := st
	plain.Risk = ""
	if plain.Digest() == st.Digest() {
		t.Fatal("risk is not part of the story's content")
	}
	// A story without risk keeps the digest it had before the key existed.
	if strings.Contains(string(mustJSON(storyContent{Format: DigestFormat})), "risk") {
		t.Fatal("an empty risk changes the digest representation")
	}

	// AC7: any other value is refused, whatever its case.
	for _, bad := range []string{"extreme", "High", "none"} {
		_, err := ParseStory([]byte("+++\ntitle = \"x\"\nrisk = \"" + bad + "\"\n+++\n"))
		if err == nil || !strings.Contains(err.Error(), "risk") {
			t.Errorf("risk %q: %v", bad, err)
		}
	}

	f := ownedLedger(t)
	if _, err := f.NewStory("bob", StoryFile{Title: "bad", Member: "satelle-2", Risk: "extreme"}); err == nil || !strings.Contains(err.Error(), "risk") {
		t.Fatalf("NewStory accepted risk extreme: %v", err)
	}
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[r.ID]
	if it.Risk != "high" || !strings.Contains(s.Events[len(s.Events)-1].Evidence, `"risk":"high"`) {
		t.Fatalf("item risk %q, event %s", it.Risk, s.Events[len(s.Events)-1].Evidence)
	}
	if out := StoryFromItem(it, kernel.Shape{}); out.Risk != "high" {
		t.Fatalf("export lost the risk: %+v", out)
	}
}
