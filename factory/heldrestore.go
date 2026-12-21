package factory

import (
	"bytes"
	"encoding/json"
	"slices"
)

// ItemRowReader is a store that keeps the state as a header and item rows
// (Rows) and reads, in one snapshot, its head, its header and the rows of
// the items named: what a held state needs to drop a transaction's changes
// without reading every item again.
type ItemRowReader interface {
	LoadItemRows(ids []string) (Head, []byte, []ItemRow, error)
}

// NoopAuditor samples the no-op commands (an update that returned
// errUnchanged) whose held state is digested again, at the store's
// whole-state audit rate on a counter of its own, and counts the mismatches
// that check finds. A store that does not sample checks every no-op.
type NoopAuditor interface {
	AuditNoop() bool
	NoopMismatch()
}

// auditsNoop reports whether this no-op's held state is digested again.
func auditsNoop(store LedgerStore) bool {
	if a, ok := store.(NoopAuditor); ok {
		return a.AuditNoop()
	}
	return true
}

func noopMismatch(store LedgerStore) {
	if a, ok := store.(NoopAuditor); ok {
		a.NoopMismatch()
	}
}

// AuditNoop samples as the cached store does; one that does not sample
// checks every no-op.
func (c *CachedLedger) AuditNoop() bool { return auditsNoop(c.Store) }

func (c *CachedLedger) NoopMismatch() { noopMismatch(c.Store) }

// restoreHeld is the held state s back at head after a transaction that
// changed it and committed nothing (refused after a change, or its client
// gone): the header and the rows of the items the transaction named (its
// marks and the subjects of its events) are read again, every other item
// is kept, and the result must carry the head's seal (integrity, the seal
// the state held when it was lent) over the header and the manifest, each
// re-read item checked against its row's digests, and every other held item
// digested again against the manifest, so a change the transaction made to
// an item it never named is not kept. nil when it cannot be restored: the
// next transaction loads the state whole.
func restoreHeld(store LedgerStore, s *State, head Head, integrity string, chain []Event) *State {
	rr, ok := store.(ItemRowReader)
	if !ok || s == nil || s.Items == nil || s.Manifest == nil || integrity == "" || uint64(len(chain)) < head.Seq {
		return nil
	}
	touched := slices.Clone(s.marked)
	if uint64(len(s.Events)) > head.Seq {
		for _, e := range s.Events[head.Seq:] {
			touched = append(touched, e.Subject)
		}
	}
	slices.Sort(touched)
	touched = slices.Compact(touched)
	at, header, rows, err := rr.LoadItemRows(touched)
	if err != nil || at != head {
		return nil
	}
	var r State
	dec := json.NewDecoder(bytes.NewReader(header))
	if err := dec.Decode(&r); err != nil || dec.More() {
		return nil
	}
	if len(r.Events) != 0 || r.Manifest != nil || len(r.Items) != 0 || r.Seal != SealVersion || r.Integrity != integrity || r.Sequence != head.Seq {
		return nil
	}
	r.Items, r.Manifest, r.manifestIDs = s.Items, s.Manifest, s.manifestIDs
	r.Events, r.scanned, r.supersedes = chain[:head.Seq:head.Seq], s.scanned, s.supersedes
	byID := make(map[string]ItemRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, id := range touched {
		row, stored := byID[id]
		i, listed := slices.BinarySearch(r.manifestIDs, id)
		if !stored {
			delete(r.Items, id)
			delete(r.Manifest, id)
			if listed {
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
		r.Items[id], r.Manifest[id] = it, e
		if !listed && r.manifestIDs != nil {
			r.manifestIDs = slices.Insert(r.manifestIDs, i, id)
		}
	}
	if len(r.Manifest) != len(r.Items) || seal2(head.Hash, headerJSON(&r), r.Manifest) != integrity {
		return nil
	}
	// A transaction may have changed an item it never named (refused before
	// it recorded an event on it): every held item is digested again against
	// the manifest (no rows read), and any mismatch loads the state whole.
	if checkSeal2(&r, head.Hash, true) != nil {
		return nil
	}
	return &r
}
