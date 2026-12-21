package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
)

const SealVersion = 3

func SealHasManifest(version int) bool { return version == 2 || version == 3 }

// ItemDigests is one manifest entry: the digest of an item as stored and
// the digest of its stub.
type ItemDigests struct{ Item, Stub string }

// Manifest maps every item ID to its digests (State.Manifest).
type Manifest map[string]ItemDigests

// Stub is what a replica holds of an item outside its active set (SPEC 7.1
// decision 1): its ID, kind, the station it is at or finished at, its title
// and whether it is done or cancelled.
type Stub struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Station  string `json:"station"`
	Title    string `json:"title"`
	Finished string `json:"finished"`
}

// StubOf is it's stub. A done item's station is its route's final station
// (empty without a route), as the frame shows it; any other item's is the
// one it holds. Finished is "cancelled", "done" or empty, cancelled first
// as the frame reads it.
func StubOf(it *Item) Stub {
	st := Stub{ID: it.ID, Kind: it.Kind, Station: it.Station, Title: it.Fields["title"]}
	if st.Title == "" && it.Kind == "" { // a v2 compiled item names its intent
		st.Title = it.Fields["intent"]
	}
	if it.Done {
		st.Station = ""
		if n := len(it.Route); n > 0 {
			st.Station = it.Route[n-1]
		}
	}
	switch {
	case it.Cancelled:
		st.Finished = "cancelled"
	case it.Done:
		st.Finished = "done"
	}
	return st
}

// Digest is "sha256:" + hex(sha256(JSON of the stub)).
func (st Stub) Digest() string { return sha256Of(st) }

// ItemDigest is "sha256:" + hex(sha256(JSON of the item as stored)).
func ItemDigest(it *Item) string {
	b, err := it.storedJSON()
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func sha256Of(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // JSON data types only
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ManifestOf is the manifest of items: every item's digests.
func ManifestOf(items map[string]*Item) Manifest {
	m := make(Manifest, len(items))
	for id, it := range items {
		m[id] = ItemDigests{Item: ItemDigest(it), Stub: StubOf(it).Digest()}
	}
	return m
}

// CheckItem refuses an item whose digest is not its manifest entry.
func (m Manifest) CheckItem(it *Item) error {
	e, ok := m[it.ID]
	switch {
	case !ok:
		return fmt.Errorf("item %s is not in the manifest", it.ID)
	case ItemDigest(it) != e.Item:
		return fmt.Errorf("item %s does not match its manifest digest", it.ID)
	case StubOf(it).Digest() != e.Stub:
		return fmt.Errorf("item %s does not match its manifest stub digest", it.ID)
	}
	return nil
}

// CheckStub refuses a stub whose digest is not its manifest entry.
func (m Manifest) CheckStub(st Stub) error {
	e, ok := m[st.ID]
	switch {
	case !ok:
		return fmt.Errorf("stub %s is not in the manifest", st.ID)
	case st.Digest() != e.Stub:
		return fmt.Errorf("stub %s does not match its manifest stub digest", st.ID)
	}
	return nil
}

var unsealedMembers = []string{"Items", "Events", "Integrity", "Manifest"}

func headerAt(s *State, seq uint64) []byte {
	c := *s
	c.Sequence = seq
	return headerJSON(&c)
}

func coreHeader(s *State) []byte {
	c := *s
	c.Sequence, c.DriverLease, c.Drivers = 0, nil, nil
	return headerJSON(&c)
}

func headerJSON(s *State) []byte {
	c := *s
	c.Items, c.Events, c.Manifest, c.Integrity = nil, nil, nil, ""
	b, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	ms, err := objectMembers(b)
	if err != nil {
		panic(err)
	}
	return encodeObject(slices.DeleteFunc(ms, func(m member) bool { return slices.Contains(unsealedMembers, m.name) }))
}

func seal2(head string, header []byte, m Manifest) string {
	ids := slices.Sorted(maps.Keys(m))
	h := sha256.New()
	h.Write([]byte("seal 2\n" + head + "\n"))
	h.Write(header)
	h.Write([]byte("\n"))
	var line []byte
	for _, id := range ids {
		line = entryLine(line[:0], id, m[id])
		h.Write(line)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func entryLine(line []byte, id string, e ItemDigests) []byte {
	line = append(line, id...)
	line = append(line, ' ')
	line = append(line, e.Item...)
	line = append(line, ' ')
	line = append(line, e.Stub...)
	return append(line, '\n')
}

func sealOf(version int, head string, header []byte, m Manifest) string {
	if version == 2 {
		return seal2(head, header, m)
	}
	return newSealTree(m).seal(head, header)
}

const (
	sealLeaves      = 4096
	sealGroupLeaves = 64
	sealGroups      = sealLeaves / sealGroupLeaves
)

var emptyLeaf = sha256.Sum256(nil)

type sealTree struct {
	ids   [sealLeaves][]string
	leaf  [sealLeaves][sha256.Size]byte
	group [sealGroups][sha256.Size]byte
}

func leafOf(id string) int {
	h := fnv.New32a()
	h.Write([]byte(id))
	return int(h.Sum32() % sealLeaves)
}

func newSealTree(m Manifest) *sealTree {
	t := new(sealTree)
	for id := range m {
		l := leafOf(id)
		t.ids[l] = append(t.ids[l], id)
	}
	var line []byte
	for l := range t.ids {
		slices.Sort(t.ids[l])
		line = t.hashLeaf(l, m, line)
	}
	for g := range t.group {
		t.hashGroup(g)
	}
	return t
}

func (t *sealTree) hashLeaf(l int, m Manifest, line []byte) []byte {
	if len(t.ids[l]) == 0 {
		t.leaf[l] = emptyLeaf
		return line
	}
	h := sha256.New()
	for _, id := range t.ids[l] {
		line = entryLine(line[:0], id, m[id])
		h.Write(line)
	}
	h.Sum(t.leaf[l][:0])
	return line
}

func (t *sealTree) hashGroup(g int) {
	h := sha256.New()
	for l := g * sealGroupLeaves; l < (g+1)*sealGroupLeaves; l++ {
		h.Write(t.leaf[l][:])
	}
	h.Sum(t.group[g][:0])
}

func (t *sealTree) update(m Manifest, ids []string) {
	var leaves []int
	for _, id := range ids {
		l := leafOf(id)
		i, held := slices.BinarySearch(t.ids[l], id)
		_, listed := m[id]
		switch {
		case listed && !held:
			t.ids[l] = slices.Insert(t.ids[l], i, id)
		case !listed && held:
			t.ids[l] = slices.Delete(t.ids[l], i, i+1)
		}
		leaves = append(leaves, l)
	}
	slices.Sort(leaves)
	leaves = slices.Compact(leaves)
	var line []byte
	group := -1
	for _, l := range leaves {
		line = t.hashLeaf(l, m, line)
		if g := l / sealGroupLeaves; g != group {
			if group >= 0 {
				t.hashGroup(group)
			}
			group = g
		}
	}
	if group >= 0 {
		t.hashGroup(group)
	}
}

func (t *sealTree) seal(head string, header []byte) string {
	h := sha256.New()
	h.Write([]byte("seal 3\n" + head + "\n"))
	h.Write(header)
	h.Write([]byte("\n"))
	for g := range t.group {
		h.Write(t.group[g][:])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

type vouch struct {
	touched   []string
	integrity string
	header    []byte // the header the seal was computed over
}

func checkVouched(s *State) error {
	if len(s.Manifest) != len(s.Items) {
		return errors.New("the manifest does not list exactly the state's items")
	}
	for _, id := range s.vouch.touched {
		it, held := s.Items[id]
		if !held {
			if _, listed := s.Manifest[id]; listed {
				return fmt.Errorf("the manifest names item %s, which the state does not hold", id)
			}
			continue
		}
		if it == nil || it.ID != id {
			return fmt.Errorf("item %s is not stored under its ID", id)
		}
		if err := s.Manifest.CheckItem(it); err != nil {
			return err
		}
	}
	if s.Integrity != s.vouch.integrity {
		return errors.New("the header or manifest does not match the seal")
	}
	return nil
}

func (s *State) touch(id string) { s.marked = append(s.marked, id) }

func (s *State) unchangedSince(head Head, before, core []byte) bool {
	if uint64(len(s.Events)) != head.Seq || s.Sequence != head.Seq || len(s.Manifest) != len(s.Items) {
		return false
	}
	for _, id := range s.marked {
		it, held := s.Items[id]
		was, listed := s.Manifest[id]
		if held != listed || held && (it == nil || (ItemDigests{Item: ItemDigest(it), Stub: StubOf(it).Digest()}) != was) {
			return false
		}
	}
	return bytes.Equal(coreHeader(s), core) && bytes.Equal(headerAt(s, 0), before)
}

func (s *State) retouch(events []Event) (map[string]*Item, []string, bool) {
	items := map[string]*Item{}
	seen := map[string]bool{}
	var ids []string
	differ := false
	named := slices.Clone(s.marked)
	for _, e := range events {
		named = append(named, e.Subject)
	}
	for _, id := range named {
		if seen[id] {
			continue
		}
		seen[id] = true
		it, held := s.Items[id]
		was, listed := s.Manifest[id]
		if !held && !listed {
			continue
		}
		ids = append(ids, id)
		switch {
		case !held:
			delete(s.Manifest, id)
			differ = true
			continue
		case it == nil:
			differ = true
		default:
			if d := (ItemDigests{Item: ItemDigest(it), Stub: StubOf(it).Digest()}); !listed || d != was {
				s.Manifest[id] = d
				differ = true
			}
		}
		items[id] = it
	}
	return items, ids, differ
}

func checkManifestSeal(s *State, head string, full bool) error {
	ids := make([]string, 0, len(s.Items))
	for id := range s.Items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		it := s.Items[id]
		if it == nil || it.ID != id {
			return fmt.Errorf("item %s is not stored under its ID", id)
		}
		if err := s.Manifest.CheckItem(it); err != nil {
			return err
		}
	}
	if full && len(s.Manifest) != len(s.Items) {
		for id := range s.Manifest {
			if s.Items[id] == nil {
				return fmt.Errorf("the manifest names item %s, which the state does not hold", id)
			}
		}
	}
	if s.Integrity != sealOf(s.Seal, head, headerJSON(s), s.Manifest) {
		return errors.New("the header or manifest does not match the seal")
	}
	return nil
}

// VerifyPartial checks what a replica holds of a state at head (SPEC 7.1
// decision 4): s's header, manifest and seal, and a subset of its items in
// s.Items (its events are not read), and stubs of others. It refuses a
// header or manifest that does not match the seal, an item whose digest is
// not its manifest entry and a stub whose stub digest is not.
func VerifyPartial(head Head, s *State, stubs []Stub) error {
	switch {
	case s == nil || s.HubID == "" || s.Integrity == "":
		return errors.New("missing sealed hub snapshot")
	case !SealHasManifest(s.Seal):
		return fmt.Errorf("a partial state is verified only under seal 2 or %d; this one is sealed with seal %d", SealVersion, max(s.Seal, 1))
	case s.Sequence != head.Seq:
		return fmt.Errorf("the state at sequence %d is not at head %d", s.Sequence, head.Seq)
	}
	if err := checkManifestSeal(s, head.Hash, false); err != nil {
		return fmt.Errorf("partial state: %w", err)
	}
	for _, st := range stubs {
		if err := s.Manifest.CheckStub(st); err != nil {
			return fmt.Errorf("partial state: %w", err)
		}
	}
	return nil
}

func Resealed(s *State, version int) *State {
	c := *s
	if max(s.Seal, 1) == version {
		return &c
	}
	_, head := s.Head()
	c.Manifest, c.Integrity, c.Seal = nil, "", 0
	if SealHasManifest(version) {
		c.Seal = version
		c.Manifest = ManifestOf(c.Items)
		c.Integrity = sealOf(version, head, headerJSON(&c), c.Manifest)
		return &c
	}
	c.Integrity = integrityAt(&c, head)
	return &c
}

type ItemMismatch struct{ Item string }

func (e *ItemMismatch) Error() string {
	return fmt.Sprintf("item %s does not match its manifest entry: the transaction wrote it without naming or marking it", e.Item)
}

func EncodeCommit(expected Head, events []Event, state *State) ([]byte, error) {
	if state == nil || state.Seal != SealVersion || state.Integrity == "" {
		if err := CheckCommit(expected, events, state); err != nil {
			return nil, err
		}
		return json.Marshal(state)
	}
	head, err := checkChain(expected, events, state, state.vouch == nil)
	if err != nil {
		return nil, err
	}
	body, err := encodeChecked(state, head.Hash)
	if err != nil {
		return nil, fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	return body, nil
}

func encodeChecked(s *State, head string) ([]byte, error) {
	c := *s
	c.Items = nil
	b, err := json.Marshal(&c)
	if err != nil {
		return nil, err
	}
	ms, err := objectMembers(b)
	if err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(s.Items))
	var items bytes.Buffer
	items.WriteByte('{')
	for i, id := range ids {
		it := s.Items[id]
		if it == nil || it.ID != id {
			return nil, fmt.Errorf("item %s is not stored under its ID", id)
		}
		raw, err := it.storedJSON()
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(raw)
		e, listed := s.Manifest[id]
		if !listed || e.Item != "sha256:"+hex.EncodeToString(sum[:]) || e.Stub != StubOf(it).Digest() {
			return nil, &ItemMismatch{Item: id}
		}
		key, err := json.Marshal(id)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			items.WriteByte(',')
		}
		items.Write(key)
		items.WriteByte(':')
		items.Write(raw)
	}
	items.WriteByte('}')
	if len(s.Manifest) != len(s.Items) {
		return nil, errors.New("the manifest names items the state does not hold")
	}
	if s.Integrity != sealOf(s.Seal, head, headerJSON(s), s.Manifest) {
		return nil, errors.New("the header or manifest does not match the seal")
	}
	for i := range ms {
		if ms[i].name == "Items" {
			ms[i].value = items.Bytes()
			return encodeObject(ms), nil
		}
	}
	return nil, errors.New("the state has no items member")
}
