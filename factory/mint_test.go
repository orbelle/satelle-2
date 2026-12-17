package factory

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/ledger"
)

// Story IDs are minted by the ledger only: a file's id names a story the
// ledger already holds, or it is refused and nothing is recorded.
func TestStoryIDsAreMinted(t *testing.T) {
	f := ownedLedger(t)

	// AC1: a story file with no id line gets a minted id.
	r, err := f.NewStory("bob", StoryFile{Title: "minted", Source: "stories/minted.md"})
	if err != nil {
		t.Fatal(err)
	}
	if prefix, ok := ledger.ParseID(r.ID); !ok || prefix != "sto" {
		t.Fatalf("AC1: minted %q", r.ID)
	}

	// Items of other kinds share the ledger's ID space: a request.
	request := "req_0000abcd"
	if err := f.update(func(s *State) error {
		s.Items[request] = &Item{ID: request, Kind: RequestKind, Fields: map[string]string{"title": "a request"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	before := ledgerBytes(t, f)

	// AC2: an id the ledger does not hold is refused, nothing recorded.
	absent := "sto_b1a7c301"
	if r.ID == absent {
		absent = "sto_b1a7c302"
	}
	_, err = f.NewStory("bob", StoryFile{ID: absent, Title: "chosen", Source: "stories/chosen.md"})
	if !errors.Is(err, ErrIDNotMinted) || !strings.Contains(err.Error(), "minted by Satelle") || !strings.Contains(err.Error(), "remove the id line") {
		t.Fatalf("AC2: %v", err)
	}

	// AC3: an id the ledger holds is refused as already raised, naming it.
	_, err = f.NewStory("bob", StoryFile{ID: r.ID, Title: "minted again", Source: "stories/other.md"})
	if err == nil || errors.Is(err, ErrIDNotMinted) || !strings.Contains(err.Error(), "already raised") ||
		!strings.Contains(err.Error(), r.ID) || !strings.Contains(err.Error(), `"minted"`) {
		t.Fatalf("AC3: %v", err)
	}

	// AC4: an id not of the form sto_<8 lowercase hex> is refused alike,
	// whether it reaches NewStory or is caught when the file is parsed.
	for _, id := range []string{"sto_B1A7C301", "sto_b1a7c30", "sto_b1a7c3011", "improve-01", "abc_b1a7c301", "sto-b1a7c301"} {
		if _, err := f.NewStory("bob", StoryFile{ID: id, Title: "malformed " + id}); !errors.Is(err, ErrIDNotMinted) {
			t.Errorf("AC4: NewStory %q: %v", id, err)
		}
		if _, err := ParseStory([]byte("+++\nid = \"" + id + "\"\ntitle = \"x\"\n+++\n")); id != "abc_b1a7c301" && !errors.Is(err, ErrIDNotMinted) {
			t.Errorf("AC4: ParseStory %q: %v", id, err)
		}
	}
	// AC4: a well-formed id the ledger holds for another kind, or under a
	// prefix other than the story prefix, is no story id: refused alike,
	// not reported as an already-raised story.
	if _, err := f.NewStory("bob", StoryFile{ID: request, Title: "impersonates a request"}); !errors.Is(err, ErrIDNotMinted) {
		t.Errorf("AC4: non-story item id %s: %v", request, err)
	}
	if _, err := ParseStory([]byte("+++\nid = \"\"\ntitle = \"x\"\n+++\n")); !errors.Is(err, ErrIDNotMinted) {
		t.Errorf("AC4: empty id: %v", err)
	}

	if ledgerBytes(t, f) != before {
		t.Fatal("AC2/AC3/AC4: a refused story changed the ledger")
	}
}
