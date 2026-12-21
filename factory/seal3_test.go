package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func sealTwoChain(t *testing.T, events []Event) []Event {
	t.Helper()
	var out []Event
	for _, e := range events {
		if e.Operation == OpSeal {
			var ev map[string]any
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			if v, ok := ev["seal"]; ok && v == float64(SealVersion) {
				ev["seal"] = 2
			}
			e.Evidence = mustJSON(ev)
		}
		out = ledgerAppend(out, e)
	}
	return out
}

func ledgerAppend(events []Event, e Event) []Event {
	s := State{Events: events}
	s.append(e)
	return s.Events
}

func toSealTwo(t *testing.T, dir string) {
	t.Helper()
	s, err := ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Events = sealTwoChain(t, s.Events)
	two := Resealed(s, 2)
	b, err := jsonMarshal(two)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func seal3ByHand(head string, header []byte, m Manifest) string {
	var leaves [4096][]string
	for id := range m {
		h := fnv.New32a()
		h.Write([]byte(id))
		l := h.Sum32() % 4096
		leaves[l] = append(leaves[l], id)
	}
	root := sha256.New()
	root.Write([]byte("seal 3\n" + head + "\n"))
	root.Write(header)
	root.Write([]byte("\n"))
	for g := range 64 {
		group := sha256.New()
		for l := g * 64; l < (g+1)*64; l++ {
			ids := slices.Sorted(slices.Values(leaves[l]))
			leaf := sha256.New()
			for _, id := range ids {
				fmt.Fprintf(leaf, "%s %s %s\n", id, m[id].Item, m[id].Stub)
			}
			group.Write(leaf.Sum(nil))
		}
		root.Write(group.Sum(nil))
	}
	return "sha256:" + hex.EncodeToString(root.Sum(nil))
}

func TestSeal3Bytes(t *testing.T) {
	s, head := sealFixture()
	if s.Seal != 3 {
		t.Fatalf("the fixture is sealed with seal %d", s.Seal)
	}
	header := `{"Schema":3,"Blank":true,"HubID":"hub_fixture","Sequence":7,"Config":{"Name":"","Flow":{"Start":"","Required":null,"Stations":null},"Repositories":null,"Own":"","Policies":null,"Delivery":null,"LeaseSeconds":0},"Authority":null,"Requests":{},"Candidates":{},"Goals":{},"Seal":3}`
	if got := string(headerJSON(s)); got != header {
		t.Fatalf("header:\n got %s\nwant %s", got, header)
	}
	want := seal3ByHand(head, []byte(header), ManifestOf(s.Items))
	if got := integrityAt(s, head); got != want {
		t.Fatalf("seal 3: %s, want %s", got, want)
	}
	const pinned = "sha256:46252850fb4432a89b0a5ae4e275199062341644f0c99cb127953a6476be0e0b"
	if want != pinned {
		t.Fatalf("seal 3 of the fixture is %s, pinned %s", want, pinned)
	}
	sealInPlace(s, head)
	if s.Integrity != want || string(headerJSON(s)) != header || len(s.Manifest) != 3 {
		t.Fatalf("sealed: %s, %+v", s.Integrity, s.Manifest)
	}
}

func sealedFactoryOf(t *testing.T, items int) (*State, []string) {
	t.Helper()
	s, err := ownedState("sized", Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("the acceptance criteria of a story as its file states them. ", 30)
	ids := make([]string, items)
	for i := range items {
		ids[i] = fmt.Sprintf("sto_%08x", i)
		s.Items[ids[i]] = &Item{ID: ids[i], Kind: "story", Fields: map[string]string{"title": "story " + ids[i], "body": body}}
	}
	s.record("bob", "story.new", ids[0], "", mustJSON(map[string]any{"title": "story " + ids[0]}))
	s.Seal = SealVersion
	sealed := sealedState(s)
	s.Manifest, s.Integrity, s.tree = sealed.Manifest, sealed.Integrity, sealed.tree
	return s, ids
}

func sealOneItemCommit(t *testing.T, s *State, id string, i int) *State {
	t.Helper()
	before, core := headerAt(s, 0), coreHeader(s)
	s.marked = nil
	s.Items[id].Fields["renewed"] = fmt.Sprint(i)
	s.record("bob", "story.renew", id, "", mustJSON(map[string]any{"i": i}))
	next, err := sealedChange(s, s.Events[len(s.Events)-1:], before, core)
	if err != nil || next == nil {
		t.Fatalf("the seal of a one-item commit: %v", err)
	}
	s.Integrity = next.Integrity
	return next
}

func TestAC1AOneItemCommitRehashesOneLeafAndOneGroupAt800And20000Items(t *testing.T) {
	for _, n := range []int{800, 20_000} {
		s, ids := sealedFactoryOf(t, n)
		id := ids[n/2]
		leaves, groups := s.tree.leaf, s.tree.group
		next := sealOneItemCommit(t, s, id, 1)
		changedLeaves, changedGroups := 0, 0
		for l := range leaves {
			if leaves[l] != s.tree.leaf[l] {
				changedLeaves++
			}
		}
		for g := range groups {
			if groups[g] != s.tree.group[g] {
				changedGroups++
			}
		}
		if changedLeaves != 1 || changedGroups != 1 {
			t.Fatalf("AC1: a commit touching one item of %d rehashed %d leaves and %d groups, want 1 and 1", n, changedLeaves, changedGroups)
		}
		if want := seal3ByHand(HeadOf(s.Events).Hash, headerJSON(next), next.Manifest); next.Integrity != want {
			t.Fatalf("AC1: the seal of a one-item commit of %d items is %s, the whole seal %s", n, next.Integrity, want)
		}
	}
}

func TestAC2ASeal3ChainVerifiedFromGenesisOrACheckpointDetectsAnAlteredItemEventOrOrder(t *testing.T) {
	x := newLeaseFixture(t)
	checkpoint := x.state()
	if checkpoint.Seal != 3 {
		t.Fatalf("AC2: the fixture is sealed with seal %d", checkpoint.Seal)
	}
	if _, err := x.f.Claim("claude", Claim{Item: x.ids[0]}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"three", "four"} {
		if _, err := x.f.NewStory("bob", StoryFile{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.f.CancelStory("bob", x.ids[1], "not needed", ""); err != nil {
		t.Fatal(err)
	}
	full := x.state()
	at, head := HeadOf(checkpoint.Events), HeadOf(full.Events)
	tail := full.Events[at.Seq:]
	if len(tail) < 4 {
		t.Fatalf("AC2: %d events after the checkpoint", len(tail))
	}
	item := x.ids[0]
	copyOf := func(s *State) *State {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		var c State
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		return &c
	}
	stored := func(s *State) *State {
		c := copyOf(s)
		c.Events = nil
		return c
	}
	if err := VerifyReplica(full); err != nil {
		t.Fatalf("AC2: the chain does not verify from genesis: %v", err)
	}
	if err := CheckSealed(at, stored(checkpoint)); err != nil {
		t.Fatalf("AC2: the checkpoint: %v", err)
	}
	if err := VerifyOnto(at, tail); err != nil {
		t.Fatalf("AC2: the events after the checkpoint: %v", err)
	}
	if err := CheckSealed(head, stored(full)); err != nil {
		t.Fatalf("AC2: the head after the checkpoint: %v", err)
	}
	mid := int(at.Seq) + len(tail)/2
	for name, c := range map[string]struct {
		alter func(*State)
		names string
	}{
		"item":     {func(s *State) { s.Items[item].Fields["title"] = "altered" }, item},
		"manifest": {func(s *State) { e := s.Manifest[item]; e.Item = hexSum([]byte("x")); s.Manifest[item] = e }, item},
		"item and manifest": {func(s *State) {
			s.Items[item].Fields["title"] = "altered"
			s.Manifest[item] = ItemDigests{Item: ItemDigest(s.Items[item]), Stub: StubOf(s.Items[item]).Digest()}
		}, ""},
		"header": {func(s *State) { s.Config.Name = "altered" }, ""},
		"event":  {func(s *State) { s.Events[mid].Evidence = `{"altered":true}` }, ""},
		"order":  {func(s *State) { s.Events[mid], s.Events[mid+1] = s.Events[mid+1], s.Events[mid] }, ""},
	} {
		altered := copyOf(full)
		c.alter(altered)
		if err := VerifyReplica(altered); err == nil || c.names != "" && !strings.Contains(err.Error(), c.names) {
			t.Errorf("AC2: from genesis, an altered %s: %v", name, err)
		}
		headErr := CheckSealed(head, stored(altered))
		tailErr := VerifyOnto(at, altered.Events[at.Seq:])
		if headErr == nil && tailErr == nil {
			t.Errorf("AC2: from the checkpoint at %d, an altered %s is accepted", at.Seq, name)
		}
		if headErr != nil && c.names != "" && !strings.Contains(headErr.Error(), c.names) {
			t.Errorf("AC2: from the checkpoint, an altered %s is refused without naming %s: %v", name, c.names, headErr)
		}
	}
	partial := stored(full)
	partial.Items = map[string]*Item{item: partial.Items[item]}
	if err := VerifyPartial(head, partial, []Stub{StubOf(full.Items[x.ids[1]])}); err != nil {
		t.Fatalf("AC2: a replica's checkpoint: %v", err)
	}
	partial.Items[item].Fields["title"] = "altered"
	if err := VerifyPartial(head, partial, nil); err == nil || !strings.Contains(err.Error(), item) {
		t.Fatalf("AC2: a replica's checkpoint with an altered item: %v", err)
	}
}

func TestAC3ASeal2LedgerMovesToSeal3AtARecordedPositionOnItsFirstCommit(t *testing.T) {
	x := newLeaseFixture(t)
	toSealTwo(t, x.f.Dir)
	before := x.state()
	if before.Seal != 2 || sealedWith(before) != 2 || VerifyReplica(before) != nil {
		t.Fatalf("AC3: the fixture: seal %d, chain seal %d, %v", before.Seal, sealedWith(before), VerifyReplica(before))
	}
	if _, err := x.f.NewStory("bob", StoryFile{Title: "three"}); err != nil {
		t.Fatal(err)
	}
	after := x.state()
	added := after.Events[before.Sequence:]
	if len(added) < 2 || added[0].Operation != OpSeal || added[0].Evidence != `{"seal":3}` || added[0].Sequence != before.Sequence+1 || added[1].Operation != "story.new" {
		t.Fatalf("AC3: the first commit of this build is %+v, want store.seal {\"seal\":3} at %d first", added, before.Sequence+1)
	}
	if after.Seal != 3 || sealedWith(after) != 3 || after.Integrity != integrityOf(after) || VerifyReplica(after) != nil {
		t.Fatalf("AC3: after the first commit: seal %d, chain seal %d", after.Seal, sealedWith(after))
	}
	if _, err := x.f.NewStory("bob", StoryFile{Title: "four"}); err != nil {
		t.Fatal(err)
	}
	if n := countOps(x.state(), OpSeal); n != countOps(before, OpSeal)+1 {
		t.Fatalf("AC3: %d store.seal events, want one more than the seal 2 ledger's %d", n, countOps(before, OpSeal))
	}
	path := filepath.Join(x.f.Dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(data), `"Seal":3`, `"Seal":2`, 1)
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(x.f.Dir); err == nil || !strings.Contains(err.Error(), "the chain records seal 3") {
		t.Fatalf("AC3: a seal 3 ledger claiming seal 2 is read: %v", err)
	}
}

func TestAC3AHeldSeal2LedgerMovesToSeal3OnItsFirstCommitAndThenSealsIncrementally(t *testing.T) {
	_, store, ids := flatLedgerIn(t, 1000)
	store.mu.Lock()
	store.events = sealTwoChain(t, store.events)
	var header State
	if err := json.Unmarshal(store.header, &header); err != nil {
		t.Fatal(err)
	}
	header.Seal = 2
	full := header
	full.Items = map[string]*Item{}
	for id, b := range store.items {
		var it Item
		if err := json.Unmarshal(b, &it); err != nil {
			t.Fatal(err)
		}
		full.Items[id] = &it
	}
	header.Integrity = seal2(HeadOf(store.events).Hash, headerJSON(&full), store.digests)
	hb, err := json.Marshal(&header)
	if err != nil {
		t.Fatal(err)
	}
	store.header = hb
	store.mu.Unlock()
	f := &Factory{Store: NewCachedLedger(store)}
	s, err := f.Snapshot()
	if err != nil || s.Seal != 2 {
		t.Fatalf("AC3: the held seal 2 ledger: seal %d, %v", s.Seal, err)
	}
	seq := s.Sequence
	for i := range 3 {
		err := f.update(func(s *State) error {
			s.Items[ids[0]].Fields["renewed"] = fmt.Sprint(i)
			s.record("bob", "story.renew", ids[0], "", mustJSON(map[string]any{"i": i}))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	after, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if after.Seal != 3 || after.Events[seq].Operation != OpSeal || after.Events[seq].Evidence != `{"seal":3}` || countOps(after, OpSeal) != countOps(s, OpSeal)+1 {
		t.Fatalf("AC3: the held ledger after three commits: seal %d, event %d %s %s", after.Seal, seq+1, after.Events[seq].Operation, after.Events[seq].Evidence)
	}
	if err := VerifyReplica(after); err != nil {
		t.Fatalf("AC3: the held ledger after moving to seal 3: %v", err)
	}
	if _, stored, err := store.LoadHead(); err != nil || stored.Seal != 3 {
		t.Fatalf("AC3: the store holds seal %d: %v", stored.Seal, err)
	}
}
