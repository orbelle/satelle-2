package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sealFixture is a small state with an active, a done and a cancelled
// item, at a fixed head.
func sealFixture() (*State, string) {
	s := &State{Schema: Schema, Blank: true, HubID: "hub_fixture", Sequence: 7, Seal: SealVersion,
		Items: map[string]*Item{
			"sto_b": {ID: "sto_b", Kind: "story", Station: "code", Fields: map[string]string{"title": "Open"}},
			"sto_a": {ID: "sto_a", Kind: "story", Station: "approved", Done: true, Route: []string{"code", "done"},
				Fields: map[string]string{"title": "Shipped"}},
			"sto_c": {ID: "sto_c", Kind: "story", Station: "code", Cancelled: true, Fields: map[string]string{"title": "Dropped"}},
		},
		Requests: map[string]*Request{}, Candidates: map[string]*Candidate{}, Goals: map[string]*Goal{}}
	return s, "sha256:" + strings.Repeat("ab", 32)
}

func hexSum(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// AC1: the item and stub digests, the manifest and seal 2, with the bytes
// fixed for a small state.
func TestSeal2Bytes(t *testing.T) {
	s, head := sealFixture()
	// The stubs: a done item at its route's final station, a cancelled one
	// at its own, an active one at its own.
	stubs := map[string]string{
		"sto_a": `{"id":"sto_a","kind":"story","station":"done","title":"Shipped","finished":"done"}`,
		"sto_b": `{"id":"sto_b","kind":"story","station":"code","title":"Open","finished":""}`,
		"sto_c": `{"id":"sto_c","kind":"story","station":"code","title":"Dropped","finished":"cancelled"}`,
	}
	m := ManifestOf(s.Items)
	if len(m) != len(s.Items) {
		t.Fatalf("manifest %v", m)
	}
	var lines strings.Builder
	for _, id := range []string{"sto_a", "sto_b", "sto_c"} {
		if got := string(mustJSON(StubOf(s.Items[id]))); got != stubs[id] {
			t.Fatalf("stub %s:\n got %s\nwant %s", id, got, stubs[id])
		}
		stored, err := json.Marshal(s.Items[id]) // the item as stored
		if err != nil {
			t.Fatal(err)
		}
		want := ItemDigests{Item: hexSum(stored), Stub: hexSum([]byte(stubs[id]))}
		if m[id] != want {
			t.Fatalf("manifest %s: %+v, want %+v", id, m[id], want)
		}
		fmt.Fprintf(&lines, "%s %s %s\n", id, want.Item, want.Stub)
	}
	header := `{"Schema":3,"Blank":true,"HubID":"hub_fixture","Sequence":7,"Config":{"Name":"","Flow":{"Start":"","Required":null,"Stations":null},"Repositories":null,"Own":"","Policies":null,"Delivery":null,"LeaseSeconds":0},"Authority":null,"Requests":{},"Candidates":{},"Goals":{},"Seal":2}`
	if got := string(headerJSON(s)); got != header {
		t.Fatalf("header:\n got %s\nwant %s", got, header)
	}
	want := hexSum([]byte("seal 2\n" + head + "\n" + header + "\n" + lines.String()))
	if got := integrityAt(s, head); got != want {
		t.Fatalf("seal 2: %s, want %s", got, want)
	}
	// The bytes are fixed: any change to the encoding changes this digest.
	const pinned = "sha256:c5249a37a08cb9cf15bcb48b808384cd839c1d5e988f1748653b8a56f32c42f7"
	if want != pinned {
		t.Fatalf("seal 2 of the fixture is %s, pinned %s", want, pinned)
	}
	// A stored manifest and integrity do not enter the header.
	sealInPlace(s, head)
	if s.Integrity != want || string(headerJSON(s)) != header || len(s.Manifest) != 3 {
		t.Fatalf("sealed: %s, %+v", s.Integrity, s.Manifest)
	}
}

// toSealOne rewrites dir's ledger as a binary before seal 2 wrote it: its
// store.seal event without a version, no seal 2 upgrade event, no Seal or
// Manifest, and the seal 1 digest.
func toSealOne(t *testing.T, dir string) {
	t.Helper()
	s, err := ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	var kept []Event
	for _, e := range s.Events {
		if e.Operation == OpSeal {
			var ev map[string]any
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			if _, first := ev["covers"]; !first {
				continue
			}
			delete(ev, "seal")
			e.Evidence = mustJSON(ev)
		}
		kept = append(kept, e)
	}
	s.Events = nil
	for _, e := range kept {
		s.append(e)
	}
	s.Seal, s.Manifest = 0, nil
	s.Integrity = integrityOf(s)
	b, err := jsonMarshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// AC2: a new ledger is sealed with seal 2 from its first store.seal.
func TestNewLedgerIsSealedWithSeal2(t *testing.T) {
	s, err := ownedLedger(t).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seals := 0
	for _, e := range s.Events {
		if e.Operation == OpSeal {
			seals++
			if !strings.Contains(e.Evidence, `"seal":2`) {
				t.Fatalf("store.seal %s", e.Evidence)
			}
		}
	}
	if seals != 1 || s.Seal != SealVersion || s.Integrity != integrityOf(s) || len(s.Manifest) != len(s.Items) {
		t.Fatalf("%d seals, seal %d", seals, s.Seal)
	}
}

// AC2: a seal 1 ledger is read under seal 1 until its first write, which
// records store.seal {"seal":2} in the same transaction and seals the new
// state with seal 2.
func TestSeal1LedgerIsUpgradedOnFirstWrite(t *testing.T) {
	x := newLeaseFixture(t)
	toSealOne(t, x.f.Dir)
	before := x.state() // read under seal 1, as today
	if before.Seal != 0 || before.Manifest != nil || sealedWith(before) != 1 {
		t.Fatalf("fixture: seal %d, chain seal %d", before.Seal, sealedWith(before))
	}
	// Seal 1 is still checked: a changed item is refused.
	path := filepath.Join(x.f.Dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"title":"one"`), []byte(`"title":"uno"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(x.f.Dir); err == nil || !strings.Contains(err.Error(), "tampering") {
		t.Fatalf("seal 1 accepted a changed item: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := x.f.NewStory("bob", StoryFile{Title: "three"}); err != nil {
		t.Fatal(err)
	}
	after := x.state()
	added := after.Events[before.Sequence:]
	if len(added) < 2 || added[0].Operation != OpSeal || added[0].Evidence != `{"seal":2}` || added[1].Operation != "story.new" {
		t.Fatalf("the first write committed %+v", added)
	}
	if after.Seal != SealVersion || len(after.Manifest) != len(after.Items) || after.Integrity != integrityOf(after) {
		t.Fatalf("after: seal %d, %d manifest entries for %d items", after.Seal, len(after.Manifest), len(after.Items))
	}
	// The next write records no further seal.
	if _, err := x.f.NewStory("bob", StoryFile{Title: "four"}); err != nil {
		t.Fatal(err)
	}
	if n := countOps(x.state(), OpSeal); n != 2 {
		t.Fatalf("%d store.seal events, want the first and the upgrade", n)
	}
}

func countOps(s *State, op string) int {
	n := 0
	for _, e := range s.Events {
		if e.Operation == op {
			n++
		}
	}
	return n
}

// AC3: an item's fields, the header or the manifest changed outside
// Satelle is refused as tampering under either seal, naming the item when
// it is one.
func TestTamperingIsRefusedUnderEitherSeal(t *testing.T) {
	for _, version := range []int{1, 2} {
		x := newLeaseFixture(t)
		if version == 1 {
			toSealOne(t, x.f.Dir)
		}
		item := x.ids[0]
		path := filepath.Join(x.f.Dir, "state.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		type change struct{ from, to, names string }
		changes := map[string]change{
			"item field": {`"title":"one"`, `"title":"uno"`, item},
			"header":     {`"Roles":["developer"]`, `"Roles":["developer","owner"]`, ""},
			"policy":     {`"Revision":"` + polA, `"Revision":"` + tipB, ""},
			"integrity":  {`"Integrity":"sha256:`, `"Integrity":"sha256:0`, ""},
		}
		if version == 2 {
			m := x.state().Manifest
			changes["manifest item digest"] = change{m[item].Item, hexSum([]byte("other")), item}
			changes["manifest stub digest"] = change{m[item].Stub, hexSum([]byte("other")), item}
			changes["manifest entry added"] = change{`"Manifest":{`, `"Manifest":{"sto_zzz":{"Item":"x","Stub":"y"},`, "sto_zzz"}
			changes["seal version"] = change{`"Seal":2`, `"Seal":1`, ""}
			changes["seal dropped"] = change{`,"Seal":2`, ``, ""}
		}
		for name, c := range changes {
			tampered := bytes.Replace(data, []byte(c.from), []byte(c.to), 1)
			if bytes.Equal(tampered, data) {
				t.Fatalf("seal %d %s: fixture lacks %s", version, name, c.from)
			}
			if err := os.WriteFile(path, tampered, 0o600); err != nil {
				t.Fatal(err)
			}
			// Seal 1 has no item digests: only seal 2 names the item.
			_, err := Open(x.f.Dir)
			if err == nil || !strings.Contains(err.Error(), "tampering") || version == 2 && c.names != "" && !strings.Contains(err.Error(), c.names) {
				t.Fatalf("seal %d %s: %v", version, name, err)
			}
			if _, err := x.f.NewStory("bob", StoryFile{Title: "after " + name}); err == nil {
				t.Fatalf("seal %d %s: wrote over a changed state", version, name)
			}
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(x.f.Dir); err != nil {
			t.Fatalf("seal %d: the original no longer opens: %v", version, err)
		}
	}
}

// AC3, AC5: CheckSealed, which a hosted store runs on its head row when it
// loads a factory, refuses a seal 2 state whose stored manifest was changed,
// emptied, dropped or extended, an unknown seal and a nil item, naming the
// item whose digest no longer matches.
func TestCheckSealedRefusesATamperedManifest(t *testing.T) {
	x := newLeaseFixture(t)
	full := x.state()
	head := HeadOf(full.Events)
	item := x.ids[0]
	stored := func() *State {
		b, err := json.Marshal(sealedState(full))
		if err != nil {
			t.Fatal(err)
		}
		var s State
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return &s
	}
	if err := CheckSealed(head, stored()); err != nil {
		t.Fatalf("the untouched head row: %v", err)
	}
	cases := map[string]struct {
		alter func(*State)
		names string
	}{
		"manifest item digest": {func(s *State) {
			e := s.Manifest[item]
			e.Item = hexSum([]byte("other"))
			s.Manifest[item] = e
		}, item},
		"manifest stub digest": {func(s *State) {
			e := s.Manifest[item]
			e.Stub = hexSum([]byte("other"))
			s.Manifest[item] = e
		}, item},
		"manifest entry added":   {func(s *State) { s.Manifest["sto_zzz"] = ItemDigests{Item: "x", Stub: "y"} }, "sto_zzz"},
		"manifest entry removed": {func(s *State) { delete(s.Manifest, item) }, item},
		"manifest emptied":       {func(s *State) { s.Manifest = Manifest{} }, ""},
		"manifest dropped":       {func(s *State) { s.Manifest = nil }, ""},
		"unknown seal":           {func(s *State) { s.Seal = 7 }, "seal 7"},
		"seal 1 claimed":         {func(s *State) { s.Seal = 0 }, ""},
		"nil item":               {func(s *State) { s.Items[item] = nil }, item},
		"item field":             {func(s *State) { s.Items[item].Fields["title"] = "uno" }, item},
	}
	for name, c := range cases {
		s := stored()
		c.alter(s)
		err := CheckSealed(head, s)
		if err == nil || c.names != "" && !strings.Contains(err.Error(), c.names) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// AC4: VerifyPartial accepts a subset of items and stubs of the others
// against the header, manifest and seal, and refuses each kind of change.
func TestVerifyPartial(t *testing.T) {
	x := newLeaseFixture(t)
	if err := x.f.CancelStory("bob", x.ids[1], "not needed", ""); err != nil {
		t.Fatal(err)
	}
	full := x.state()
	head := HeadOf(full.Events)
	held, other := x.ids[0], x.ids[1]
	partial := func() (*State, []Stub) {
		p := *full
		p.Events = nil
		var it Item // a deep copy, as a replica holds it
		if err := json.Unmarshal([]byte(mustJSON(full.Items[held])), &it); err != nil {
			t.Fatal(err)
		}
		p.Items = map[string]*Item{held: &it}
		return &p, []Stub{StubOf(full.Items[other])}
	}
	p, stubs := partial()
	if stubs[0].Finished != "cancelled" {
		t.Fatalf("stub %+v", stubs[0])
	}
	if err := VerifyPartial(head, p, stubs); err != nil {
		t.Fatalf("a held subset was refused: %v", err)
	}
	if err := VerifyPartial(head, p, nil); err != nil {
		t.Fatalf("a subset without stubs was refused: %v", err)
	}
	for name, c := range map[string]struct {
		spoil func(p *State, stubs []Stub)
		want  string
	}{
		"item field":     {func(p *State, _ []Stub) { p.Items[held].Fields["title"] = "changed" }, held + " does not match its manifest digest"},
		"item not held":  {func(p *State, _ []Stub) { p.Items["sto_zzz"] = &Item{ID: "sto_zzz"} }, "sto_zzz is not in the manifest"},
		"stub title":     {func(_ *State, s []Stub) { s[0].Title = "changed" }, "stub " + other + " does not match"},
		"stub finished":  {func(_ *State, s []Stub) { s[0].Finished = "" }, "stub " + other + " does not match"},
		"header":         {func(p *State, _ []Stub) { p.Config.Name = "changed" }, "header or manifest does not match the seal"},
		"authority":      {func(p *State, _ []Stub) { p.Authority = nil }, "header or manifest does not match the seal"},
		"manifest":       {func(p *State, _ []Stub) { p.Manifest = Manifest{held: p.Manifest[held]} }, "header or manifest does not match the seal"},
		"seal":           {func(p *State, _ []Stub) { p.Integrity = hexSum(nil) }, "header or manifest does not match the seal"},
		"sequence":       {func(p *State, _ []Stub) { p.Sequence-- }, "not at head"},
		"seal 1":         {func(p *State, _ []Stub) { p.Seal = 0 }, "only under seal 2"},
		"missing digest": {func(p *State, _ []Stub) { p.Integrity = "" }, "missing sealed"},
	} {
		p, stubs := partial()
		p.Manifest = Manifest(cloneMap(p.Manifest))
		c.spoil(p, stubs)
		if err := VerifyPartial(head, p, stubs); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v, want %q", name, err, c.want)
		}
	}
	// The full state verifies as a replica too, and its manifest holds the
	// cancelled item's stub.
	if err := VerifyReplica(full); err != nil {
		t.Fatal(err)
	}
	if err := full.Manifest.CheckStub(StubOf(full.Items[other])); err != nil {
		t.Fatal(err)
	}
}

func cloneMap[K comparable, V any](m map[K]V) map[K]V {
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// AC6: this factory's ledger copied as a fixture: one renewal committed
// under seal 1 and under seal 2, the times reported in the test log, and
// the stored state grown only by the manifest (and the seal version).
// SATELLE_LEDGER_FIXTURE names the ledger (a factory's
// .satelle/runtime/state.json); it is copied, never written. Without it the
// fixture is a ledger of the same shape built here.
func TestSealCostOnThisFactory(t *testing.T) {
	src := os.Getenv("SATELLE_LEDGER_FIXTURE")
	if src == "" {
		src = factoryShapedLedger(t, 148)
	}
	t.Logf("fixture %s", src)
	dirs := map[int]string{1: t.TempDir(), 2: t.TempDir()}
	for _, dir := range dirs {
		copyFile(t, src, filepath.Join(dir, "state.json"))
		if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		toSealOne(t, dir) // as the factory's ledger was before this change
	}
	s, err := (&Factory{Dir: dirs[1]}).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&Factory{Dir: dirs[2]}).Snapshot(); err != nil { // warm both alike
		t.Fatal(err)
	}
	var lease *Lease
	var id string
	for _, it := range s.Items {
		if it.Lease != nil && it.Kind != "" && (lease == nil || it.ID < id) {
			id, lease = it.ID, it.Lease
		}
	}
	if lease == nil {
		t.Fatal("the fixture holds no lease to renew")
	}
	at := time.UnixMilli(lease.Until - 1000).UTC()
	clock := func() time.Time { return at }
	stored := map[int]*State{}
	took := map[int][]time.Duration{}
	for _, version := range []int{1, 2} {
		f := &Factory{Dir: dirs[version], Clock: clock, EventClock: clock, sealAt: version}
		for range 2 { // the first renewal (seal 2: with the upgrade), then a steady one
			start := time.Now()
			if _, err := f.Renew(lease.Owner, id, lease.Epoch); err != nil {
				t.Fatal(err)
			}
			took[version] = append(took[version], time.Since(start))
		}
		raw, err := ReadSnapshot(dirs[version])
		if err != nil {
			t.Fatal(err)
		}
		stored[version] = raw
	}
	one, two := stored[1], stored[2]
	if one.Seal != 0 || one.Manifest != nil || two.Seal != SealVersion || len(two.Manifest) != len(two.Items) {
		t.Fatalf("seal 1 state: seal %d; seal 2 state: seal %d, %d entries", one.Seal, two.Seal, len(two.Manifest))
	}
	// Beside its chain (one store.seal more), the seal 2 state differs from
	// the seal 1 state only by its seal version, manifest and digest.
	a, b := sealedBytes(one), sealedBytes(two)
	strip := *two
	strip.Seal, strip.Manifest, strip.Integrity, strip.Sequence = 0, nil, one.Integrity, one.Sequence
	if !bytes.Equal(sealedBytes(&strip), a) {
		t.Fatal("the seal 2 state differs from the seal 1 state beyond its seal and manifest")
	}
	manifest := mustJSON(two.Manifest)
	t.Logf("fixture %d items, %d events, state without events %d bytes (seal 1) and %d (seal 2): grown %d bytes, the manifest %d of them",
		len(one.Items), len(one.Events), len(a), len(b), len(b)-len(a), len(manifest))
	t.Logf("one renewal: seal 1 %v then %v; seal 2 %v (with the upgrade) then %v",
		took[1][0], took[1][1], took[2][0], took[2][1])
	// The seal alone, over the same state.
	const n = 5
	var d1, d2 time.Duration
	head := HeadOf(two.Events).Hash
	for range n {
		start := time.Now()
		integrityAt(&strip, head)
		d1 += time.Since(start)
		start = time.Now()
		integrityAt(two, head)
		d2 += time.Since(start)
	}
	t.Logf("the seal over the state: seal 1 %v, seal 2 %v (mean of %d)", d1/n, d2/n, n)
}

func factoryShapedLedger(t *testing.T, stories int) string {
	t.Helper()
	x := newLeaseFixture(t)
	for i := len(x.ids); i < stories; i++ {
		r, err := x.f.NewStory("bob", StoryFile{Title: fmt.Sprintf("Story %03d of a factory-shaped ledger", i)})
		if err != nil {
			t.Fatal(err)
		}
		x.ids = append(x.ids, r.ID)
	}
	if _, err := x.f.Claim("claude", Claim{Item: x.ids[0]}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(x.f.Dir, "state.json")
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
