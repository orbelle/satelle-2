package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTrialVolumeSeal(t *testing.T) {
	f := newBlank(t)
	// The trial's ledgers were sealed with seal 1 and stay so until written.
	toSealOne(t, f.Dir)
	f.sealAt = 1
	if _, err := f.ApplyPolicy("bob", "", source(process(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// A ledger from before Gates and hook modes were recorded has neither.
	s.Policy.Gates, s.Policy.Hooks = nil, nil
	s.Accepted = map[string]Acceptance{"test": {}}
	// Reproduce the old on-disk policy bytes independently of trialSeal.
	p, err := json.Marshal(s.Policy)
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := bytes.Cut(p, []byte(`,"Jidoka":`))
	if !ok {
		t.Fatal("expected current policy encoding")
	}
	fold := *s
	fold.Integrity, fold.Events = "", nil
	b, err := json.Marshal(fold)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, p, append(bytes.Clone(prefix), '}'), 1)
	head := s.Events[len(s.Events)-1].Hash
	s.Integrity = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte(head), b...)))
	if err := VerifyReplica(s); err != nil {
		t.Fatal(err)
	}
	s.Policy.Jidoka.Repeat = 1
	if VerifyReplica(s) == nil {
		t.Fatal("accepted unsealed Jidoka declaration")
	}
	s.Policy.Jidoka.Repeat = 0
	s.Policy.Requests.Screening.Roster = "other"
	if VerifyReplica(s) == nil {
		t.Fatal("accepted unsealed request declarations")
	}
	s.Policy.Requests.Screening.Roster = ""
	s.Policy.Name = "changed"
	if VerifyReplica(s) == nil {
		t.Fatal("accepted changed trial policy")
	}
}

func TestConcurrentPublication(t *testing.T) {
	path := filepath.Join(testutil.TempDir(t), "out", "one")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := publishOnce(path, []byte("expected")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := publishOnce(path, []byte("unexpected")); err == nil {
		t.Fatal("replaced published bytes")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "expected" {
		t.Fatalf("published %q: %v", got, err)
	}
}

func TestTransactionalRefusal(t *testing.T) {
	f := ownedLedger(t)
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InitOwned(f.Dir, "again", Owner{Name: "bob", OSUser: "bob"}); err == nil {
		t.Fatal("recreated existing factory")
	}
	if err := f.update(func(s *State) error {
		s.Config.Name = "partial"
		return errors.New("failure")
	}); err == nil {
		t.Fatal("lost refusal")
	}
	after, err := f.Snapshot()
	if err != nil || after.Config.Name != before.Config.Name || after.Sequence != before.Sequence {
		t.Fatalf("state after rejection: %+v; %v", after, err)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, "state.json"), []byte(`{"Schema":2,"unknown":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(f.Dir); err == nil {
		t.Fatal("accepted unknown or corrupt state")
	}
}

func TestLeaseFencingUsesAuthorityClock(t *testing.T) {
	x := newLeaseFixture(t)
	a, err := x.f.Claim("claude", Claim{Item: x.ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	first := *a.Lease
	if err := fence(a, first.Owner, first.Epoch, first.Until); err == nil {
		t.Fatal("accepted expired lease")
	}
	x.clock = time.UnixMilli(first.Until - 1)
	if _, err := x.f.Claim("claude", Claim{Item: x.ids[0]}); !errors.Is(err, ErrLeased) {
		t.Fatalf("double assignment: %v", err)
	}
	x.clock = time.UnixMilli(first.Until)
	b, err := x.f.Claim("claude", Claim{Item: x.ids[0]})
	if err != nil || b.Lease.Epoch == first.Epoch {
		t.Fatalf("not reclaimed: %+v %v", b, err)
	}
	if err := fence(b, first.Owner, first.Epoch, first.Until); err == nil {
		t.Fatal("accepted previous worker generation")
	}
}

func TestAFirstEngineLedgerIsRefusedWithTheReason(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "first-engine", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string][]byte{
		"schema 3": data,
		"schema 2": []byte(`{"Schema":2,"Sequence":0,"Config":{"Name":"press","Substrate":"delivery"},"Items":{},"Requests":{},"Candidates":{},"Goals":{}}`),
		"schema 1": []byte(`{"Schema":1}`),
	} {
		dir := testutil.TempDir(t)
		path := filepath.Join(dir, "state.json")
		if err := os.WriteFile(path, text, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir); !errors.Is(err, errFirstEngine) {
			t.Errorf("%s: %v", name, err)
		}
		f := &Factory{Dir: dir}
		if _, err := f.NewStory("operator", StoryFile{Title: "x"}); !errors.Is(err, errFirstEngine) {
			t.Errorf("%s: a write answered %v", name, err)
		}
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, text) {
			t.Errorf("%s: the refused ledger changed: %v", name, err)
		}
	}
}
