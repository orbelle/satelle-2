package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
)

// ChangeReader is a store that records, with each commit, the items it
// wrote or removed, so that a process whose cached state is behind the
// store's head (another machine committed) reads only what changed since
// its head instead of the whole state (sto_c1a132a7). LoadChanges reads, in
// one snapshot, the head, its header, the IDs of the items written or
// removed by the commits after after, and the rows of those still held. It
// returns ErrNoChanges when it cannot name them (a commit that rewrote every
// row, a record already pruned, a head kept whole): the caller loads whole.
type ChangeReader interface {
	LoadChanges(after Head) (Head, []byte, []string, []ItemRow, error)
}

// ErrNoChanges is a store that cannot name the items changed since a head.
var ErrNoChanges = errors.New("ledger: the items changed since the head are not recorded")

// caughtUp is the state at head built from s, the verified state at the
// head before (shared, never changed here), the header at head, the items
// changed since (touched) and their rows (an ID without a row was removed),
// and chain, the verified chain to head. Each row is checked against its
// digests, and the result must carry its header's seal over the header and
// the manifest, so it is the state the writer sealed. nil when it cannot be
// built: the caller loads the state whole.
func caughtUp(s *State, head Head, header []byte, touched []string, rows []ItemRow, chain []Event) *State {
	if s == nil || s.Items == nil || s.Manifest == nil || s.Seal != SealVersion || HeadOf(chain) != head || uint64(len(chain)) != head.Seq {
		return nil
	}
	var r State
	if err := r.decode(header); err != nil {
		return nil
	}
	if len(r.Events) != 0 || r.Manifest != nil || len(r.Items) != 0 || r.Seal != SealVersion || r.Sequence != head.Seq || r.HubID != s.HubID || r.Integrity == "" {
		return nil
	}
	r.Items, r.Manifest = maps.Clone(s.Items), maps.Clone(s.Manifest)
	if s.manifestIDs != nil {
		r.manifestIDs = slices.Clone(s.manifestIDs)
	}
	byID := make(map[string]ItemRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	changed := make(map[string]*Item, len(rows))
	for _, id := range touched {
		row, stored := byID[id]
		i, listed := slices.BinarySearch(r.manifestIDs, id)
		if !stored {
			delete(r.Items, id)
			delete(r.Manifest, id)
			if listed && r.manifestIDs != nil {
				r.manifestIDs = slices.Delete(r.manifestIDs, i, i+1)
			}
			continue
		}
		it := new(Item)
		d := json.NewDecoder(bytes.NewReader(row.Body))
		if err := d.Decode(it); err != nil || d.More() || it.ID != id {
			return nil
		}
		e := ItemDigests{Item: row.Item, Stub: row.Stub}
		if (ItemDigests{Item: ItemDigest(it), Stub: StubOf(it).Digest()}) != e {
			return nil
		}
		r.Items[id], r.Manifest[id], changed[id] = it, e, it
		if !listed && r.manifestIDs != nil {
			r.manifestIDs = slices.Insert(r.manifestIDs, i, id)
		}
	}
	r.Events, r.scanned, r.supersedes = chain[:head.Seq:head.Seq], s.scanned, s.supersedes
	if len(r.Manifest) != len(r.Items) || seal2(head.Hash, headerJSON(&r), r.Manifest) != r.Integrity {
		return nil
	}
	if validateFold(&r, changed) != nil {
		return nil
	}
	return &r
}
