package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func rewriteStateFile(t *testing.T, dir string, recompute bool, edit func(*State)) {
	t.Helper()
	path := filepath.Join(dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	edit(&s)
	if recompute {
		fold := s
		fold.Events, fold.Integrity = nil, ""
		body, err := json.Marshal(&fold)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		h.Write([]byte(s.Events[len(s.Events)-1].Hash))
		h.Write(body)
		s.Integrity = "sha256:" + hex.EncodeToString(h.Sum(nil))
	}
	out, err := json.Marshal(&s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAC5LocalFileHubAcceptsARewriteWithARecomputedDigest(t *testing.T) {
	grantOwner := func(s *State) {
		s.Authority["agent"] = kernel.Principal{Person: true, Roles: []string{"owner", "operator"}}
	}
	for _, recompute := range []bool{false, true} {
		dir := filepath.Join(testutil.TempDir(t), "runtime")
		f, err := InitOwned(dir, "app", Owner{Name: "bob", OSUser: "bob"})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.AddPrincipal("bob", "agent", kernel.Principal{Roles: []string{"developer"}}); err != nil {
			t.Fatal(err)
		}
		rewriteStateFile(t, dir, recompute, grantOwner)
		s, err := Open(dir)
		if !recompute {
			if err == nil || !strings.Contains(err.Error(), "tampering") {
				t.Fatalf("AC5: a rewrite without a recomputed digest was not refused: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("AC5: the known limit changed: a rewrite with a recomputed digest is now refused (%v); update SPEC 22.5 decision 6 and help sync", err)
		}
		state, err := s.Snapshot()
		if err != nil || !state.Authority["agent"].Person || kernel.Require(state.Authority, "agent", "owner") != nil {
			t.Fatalf("AC5: the forged grant was not read back: %v", err)
		}
		if err := s.AddPrincipal("agent", "accomplice", kernel.Principal{Roles: []string{"developer"}}); err != nil {
			t.Fatalf("AC5: the forged owner could not act on the local file hub: %v", err)
		}
	}
}
