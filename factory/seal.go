package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// SealVersion is the seal this binary writes (SPEC 7.1 decision 4): seal 2
// binds the head hash to the state's header and a manifest of item
// digests, so that a replica can verify the items it holds without the
// rest. A state without State.Seal is sealed with seal 1, the digest of the
// whole state without its events, and is still read.
const SealVersion = 2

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

var coreUnheld = []string{"DriverLease", "Drivers"}

func headerAt(s *State, seq uint64) []byte {
	c := *s
	c.Sequence = seq
	return headerJSON(&c)
}

func headerJSON(s *State) []byte {
	return encodeObject(headerMembers(s))
}

func headerMembers(s *State) []member {
	c := *s
	c.Items, c.Events, c.Manifest, c.Integrity = nil, nil, nil, ""
	b, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	ms, err := ownedMembers(b)
	if err != nil {
		panic(err)
	}
	return slices.DeleteFunc(ms, func(m member) bool { return slices.Contains(unsealedMembers, m.name) })
}

func zeroAndCore(s *State, ms []member) (atZero, core []byte) {
	zero := slices.Clone(ms)
	for i := range zero {
		if zero[i].name == "Sequence" {
			zero[i].value = json.RawMessage("0")
		}
	}
	return encodeObject(zero), coreOf(s, ms)
}

func coreOf(s *State, ms []member) []byte {
	if len(s.unknown) > 0 {
		c := *s
		c.Sequence, c.DriverLease, c.Drivers = 0, nil, nil
		return headerJSON(&c)
	}
	core := make([]member, 0, len(ms))
	for _, m := range ms {
		if slices.Contains(coreUnheld, m.name) {
			continue
		}
		if m.name == "Sequence" {
			m.value = json.RawMessage("0")
		}
		core = append(core, m)
	}
	return encodeObject(core)
}

// seal2 is "sha256:" + hex(sha256("seal 2\n" || head || "\n" || header ||
// "\n" || "<id> <item digest> <stub digest>\n" per entry sorted by ID)).
func seal2(head string, header []byte, m Manifest) string {
	sum, _ := sealSorted(head, header, m, nil)
	return sum
}

func sealSorted(head string, header []byte, m Manifest, ids []string) (string, []string) {
	if sum, ok := sealOver(head, header, m, ids); ok {
		return sum, ids
	}
	ids = make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	sum, _ := sealOver(head, header, m, ids)
	return sum, ids
}

func sealOver(head string, header []byte, m Manifest, ids []string) (string, bool) {
	if len(ids) != len(m) {
		return "", false
	}
	h := sha256.New()
	h.Write([]byte("seal 2\n" + head + "\n"))
	h.Write(header)
	h.Write([]byte("\n"))
	var line []byte
	for i, id := range ids {
		e, ok := m[id]
		if !ok || i > 0 && ids[i-1] >= id {
			return "", false
		}
		line = append(line[:0], id...)
		line = append(line, ' ')
		line = append(line, e.Item...)
		line = append(line, ' ')
		line = append(line, e.Stub...)
		line = append(line, '\n')
		h.Write(line)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), true
}

type vouch struct {
	touched   []string
	integrity string
	header    []byte // the header the seal was computed over
	sums      map[string]string
	members   []member
	row       []byte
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
	atZero, nowCore := zeroAndCore(s, headerMembers(s))
	return bytes.Equal(nowCore, core) && bytes.Equal(atZero, before)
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
			if i, found := slices.BinarySearch(s.manifestIDs, id); found {
				s.manifestIDs = slices.Delete(s.manifestIDs, i, i+1)
			}
			differ = true
			continue
		case it == nil:
			differ = true
		default:
			if d := (ItemDigests{Item: ItemDigest(it), Stub: StubOf(it).Digest()}); !listed || d != was {
				s.Manifest[id] = d
				differ = true
			}
			if i, found := slices.BinarySearch(s.manifestIDs, id); !found && s.manifestIDs != nil {
				s.manifestIDs = slices.Insert(s.manifestIDs, i, id)
			}
		}
		items[id] = it
	}
	return items, ids, differ
}

// checkSeal2 checks a seal 2 state against head: each item against its
// manifest entry (naming the first that differs, by ID), the manifest
// against the items when full (a state's whole item set), and the seal
// over the header and manifest.
func checkSeal2(s *State, head string, full bool) error {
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
	if s.Integrity != seal2(head, headerJSON(s), s.Manifest) {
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
	case s.Seal != SealVersion:
		return fmt.Errorf("a partial state is verified only under seal %d; this one is sealed with seal %d", SealVersion, max(s.Seal, 1))
	case s.Sequence != head.Seq:
		return fmt.Errorf("the state at sequence %d is not at head %d", s.Sequence, head.Seq)
	}
	if err := checkSeal2(s, head.Hash, false); err != nil {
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
	if version == SealVersion {
		c.Seal = SealVersion
		c.Manifest = ManifestOf(c.Items)
		c.Integrity = seal2(head, headerJSON(&c), c.Manifest)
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
	ms, err := ownedMembers(b)
	if err != nil {
		return nil, err
	}
	var items bytes.Buffer
	items.WriteByte('{')
	err = checkedItems(s, head, func(i int, id string, raw []byte) error {
		key, err := json.Marshal(id)
		if err != nil {
			return err
		}
		if i > 0 {
			items.WriteByte(',')
		}
		items.Write(key)
		items.WriteByte(':')
		items.Write(raw)
		return nil
	})
	if err != nil {
		return nil, err
	}
	items.WriteByte('}')
	for i := range ms {
		if ms[i].name == "Items" {
			ms[i].value = items.Bytes()
			return encodeObject(ms), nil
		}
	}
	return nil, errors.New("the state has no items member")
}

func checkedItems(s *State, head string, each func(i int, id string, raw []byte) error) error {
	ids := slices.Sorted(maps.Keys(s.Items))
	for i, id := range ids {
		it := s.Items[id]
		if it == nil || it.ID != id {
			return fmt.Errorf("item %s is not stored under its ID", id)
		}
		raw, err := it.storedJSON()
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		e, listed := s.Manifest[id]
		if !listed || e.Item != "sha256:"+hex.EncodeToString(sum[:]) || e.Stub != StubOf(it).Digest() {
			return &ItemMismatch{Item: id}
		}
		if each != nil {
			if err := each(i, id, raw); err != nil {
				return err
			}
		}
	}
	if len(s.Manifest) != len(s.Items) {
		return errors.New("the manifest names items the state does not hold")
	}
	if s.Integrity != seal2(head, headerJSON(s), s.Manifest) {
		return errors.New("the header or manifest does not match the seal")
	}
	return nil
}

func AuditCommit(expected Head, events []Event, state *State) error {
	if state == nil || state.Seal != SealVersion || state.Integrity == "" {
		return CheckCommit(expected, events, state)
	}
	head, err := checkChain(expected, events, state, state.vouch == nil)
	if err != nil {
		return err
	}
	if err := checkedItems(state, head.Hash, nil); err != nil {
		return fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	return nil
}
