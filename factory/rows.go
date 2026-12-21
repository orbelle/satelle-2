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

// ItemRow is one item of a sealed state as a hosted store keeps it, in a
// row of its own: the item's stored JSON and its manifest entry. A nil Body
// is an item the commit removed from the state.
type ItemRow struct {
	ID         string
	Body       []byte
	Item, Stub string
}

// Rows is a sealed state split as a hosted store keeps it, so that a commit
// writes what changed and not the whole state: the header (the state
// without its items and its manifest), and item rows. All marks rows that
// are every item of the state (the store replaces its rows with them);
// otherwise they are only the items the commit changed or removed, and the
// store keeps its other rows. The manifest is the rows' digests: the seal
// over the header and the manifest still covers the whole state.
type Rows struct {
	Header []byte
	Items  []ItemRow
	All    bool
}

// Bytes is the size of the header and the item bodies.
func (r *Rows) Bytes() int {
	n := len(r.Header)
	for _, it := range r.Items {
		n += len(it.Body)
	}
	return n
}

// EncodeRows checks a commit as EncodeCommit does and splits its state into
// rows. A state sealed incrementally by its transaction (the items it
// touched re-digested into the manifest, the seal recomputed over the
// header and that manifest) is checked over the items it touched, and only
// those are returned; any other state is checked whole and returned whole.
func EncodeRows(expected Head, events []Event, state *State) (*Rows, error) {
	if state == nil || state.vouch == nil || state.Seal != SealVersion || state.Integrity == "" {
		return encodeAllRows(expected, events, state)
	}
	head, err := checkChain(expected, events, state, false)
	if err != nil {
		return nil, err
	}
	fail := func(err error) error {
		return fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	if len(state.Manifest) != len(state.Items) {
		return nil, fail(errors.New("the manifest does not list exactly the state's items"))
	}
	header := state.vouch.row
	if header == nil || state.Integrity != state.vouch.integrity {
		var sealed []byte
		if header, sealed, err = headerRowAndSealed(state); err != nil {
			return nil, err
		}
		if state.Integrity != state.vouch.integrity || !bytes.Equal(sealed, state.vouch.header) {
			return nil, fail(errors.New("the header or manifest does not match the seal"))
		}
	}
	rows := make([]ItemRow, 0, len(state.vouch.touched))
	for _, id := range state.vouch.touched {
		it, held := state.Items[id]
		if !held {
			if _, listed := state.Manifest[id]; listed {
				return nil, fail(fmt.Errorf("the manifest names item %s, which the state does not hold", id))
			}
			rows = append(rows, ItemRow{ID: id})
			continue
		}
		row, err := itemRow(id, it, state.Manifest)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return &Rows{Header: header, Items: rows}, nil
}

func encodeAllRows(expected Head, events []Event, state *State) (*Rows, error) {
	if state == nil || state.Seal != SealVersion || state.Integrity == "" {
		if err := CheckCommit(expected, events, state); err != nil {
			return nil, err
		}
		return splitState(state, false)
	}
	head, err := checkChain(expected, events, state, true)
	if err != nil {
		return nil, err
	}
	rows, err := splitState(state, true)
	if err != nil {
		var mismatch *ItemMismatch
		if errors.As(err, &mismatch) {
			return nil, err
		}
		return nil, fmt.Errorf("commit: the state is not sealed to head %d: %w", head.Seq, err)
	}
	if len(state.Manifest) != len(state.Items) {
		return nil, fmt.Errorf("commit: the state is not sealed to head %d: the manifest names items the state does not hold", head.Seq)
	}
	if state.Integrity != seal2(head.Hash, headerJSON(state), state.Manifest) {
		return nil, fmt.Errorf("commit: the state is not sealed to head %d: the header or manifest does not match the seal", head.Seq)
	}
	return rows, nil
}

// SplitState is a stored state split into rows, every item, unchecked: a
// state kept whole by an earlier layout, moved into rows as it is. Under
// seal 2 each row carries the item's entry of the stored manifest (so a
// state altered before the move still fails verification after it, and an
// item the manifest does not list carries no digest); under seal 1 the
// item's own digests.
func SplitState(s *State) (*Rows, error) {
	if s == nil {
		return nil, errors.New("no state")
	}
	rows := &Rows{All: true}
	var err error
	if rows.Header, err = headerRow(s); err != nil {
		return nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it == nil {
			return nil, fmt.Errorf("item %s is null", id)
		}
		body, err := it.storedJSON()
		if err != nil {
			return nil, err
		}
		row := ItemRow{ID: id, Body: body}
		if s.Seal == SealVersion {
			e := s.Manifest[id]
			row.Item, row.Stub = e.Item, e.Stub
		} else {
			sum := sha256.Sum256(body)
			row.Item, row.Stub = "sha256:"+hex.EncodeToString(sum[:]), StubOf(it).Digest()
		}
		rows.Items = append(rows.Items, row)
	}
	return rows, nil
}

// splitState is every item of s as rows; checked, each item's stored JSON
// must match its manifest entry.
func splitState(s *State, checked bool) (*Rows, error) {
	rows := &Rows{All: true, Items: make([]ItemRow, 0, len(s.Items))}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it == nil || it.ID != id {
			return nil, fmt.Errorf("item %s is not stored under its ID", id)
		}
		var row ItemRow
		var err error
		if checked {
			row, err = itemRow(id, it, s.Manifest)
		} else {
			var body []byte
			if body, err = it.storedJSON(); err == nil {
				sum := sha256.Sum256(body)
				row = ItemRow{ID: id, Body: body, Item: "sha256:" + hex.EncodeToString(sum[:]), Stub: StubOf(it).Digest()}
			}
		}
		if err != nil {
			return nil, err
		}
		rows.Items = append(rows.Items, row)
	}
	var err error
	if rows.Header, err = headerRow(s); err != nil {
		return nil, err
	}
	return rows, nil
}

// itemRow is it's row, its stored JSON checked against its manifest entry.
func itemRow(id string, it *Item, m Manifest) (ItemRow, error) {
	if it == nil || it.ID != id {
		return ItemRow{}, fmt.Errorf("item %s is not stored under its ID", id)
	}
	body, err := it.storedJSON()
	if err != nil {
		return ItemRow{}, err
	}
	sum := sha256.Sum256(body)
	e, listed := m[id]
	if !listed || e.Item != "sha256:"+hex.EncodeToString(sum[:]) || e.Stub != StubOf(it).Digest() {
		return ItemRow{}, &ItemMismatch{Item: id}
	}
	return ItemRow{ID: id, Body: body, Item: e.Item, Stub: e.Stub}, nil
}

// headerRow is the state as stored without its items and its manifest: an
// empty Items member stands for the items held in rows (null when the
// state has no item map).
func headerRow(s *State) ([]byte, error) {
	c := *s
	c.Events, c.Manifest = nil, nil
	if c.Items != nil {
		c.Items = map[string]*Item{}
	}
	return json.Marshal(&c)
}

func headerRowAndSealed(s *State) (row, sealed []byte, err error) {
	if row, err = headerRow(s); err != nil {
		return nil, nil, err
	}
	if len(s.unknown) > 0 {
		return row, headerJSON(s), nil
	}
	ms, err := ownedMembers(row)
	if err != nil {
		return nil, nil, err
	}
	return row, encodeObject(slices.DeleteFunc(ms, func(m member) bool { return slices.Contains(unsealedMembers, m.name) })), nil
}

// DecodeRows assembles a stored state from its header and every item row:
// under seal 2 the manifest is the rows' digests. It verifies nothing; the
// caller checks the state against its head (CheckSealed).
func DecodeRows(header []byte, rows []ItemRow) (*State, error) {
	var s State
	if err := s.decode(header); err != nil {
		return nil, fmt.Errorf("the header: %w", err)
	}
	if len(s.Events) != 0 || s.Manifest != nil || len(s.Items) != 0 {
		return nil, errors.New("the header holds events, items or a manifest")
	}
	if s.Items == nil && len(rows) > 0 {
		return nil, errors.New("the header has no item map, but items are stored")
	}
	if s.Seal == SealVersion {
		s.Manifest = make(Manifest, len(rows))
	}
	for _, r := range rows {
		it := new(Item)
		dec := json.NewDecoder(bytes.NewReader(r.Body))
		if err := dec.Decode(it); err != nil {
			return nil, fmt.Errorf("item %s: %w", r.ID, err)
		}
		if dec.More() {
			return nil, fmt.Errorf("item %s: %w", r.ID, errTrailingData)
		}
		if _, dup := s.Items[r.ID]; dup {
			return nil, fmt.Errorf("item %s is stored twice", r.ID)
		}
		s.Items[r.ID] = it
		if s.Manifest != nil {
			s.Manifest[r.ID] = ItemDigests{Item: r.Item, Stub: r.Stub}
		}
	}
	return &s, nil
}
