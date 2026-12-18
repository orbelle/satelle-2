package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

// seal2 is "sha256:" + hex(sha256("seal 2\n" || head || "\n" || header ||
// "\n" || "<id> <item digest> <stub digest>\n" per entry sorted by ID)).
func seal2(head string, header []byte, m Manifest) string {
	h := sha256.New()
	h.Write([]byte("seal 2\n" + head + "\n"))
	h.Write(header)
	h.Write([]byte("\n"))
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var line bytes.Buffer
	for _, id := range ids {
		line.Reset()
		fmt.Fprintf(&line, "%s %s %s\n", id, m[id].Item, m[id].Stub)
		h.Write(line.Bytes())
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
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
