package store

import "sync"

const heldMost = 128 << 20

type heldKey struct {
	factory int64
	form    string
}

type heldSet struct {
	rows map[string]StateRow
	size int
	used uint64
}

type heldRows struct {
	mu         sync.Mutex
	most, size int
	uses       uint64
	sets       map[heldKey]*heldSet
}

func (h *heldRows) last(of heldKey) map[string]StateRow {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.sets[of]
	if set == nil {
		return nil
	}
	h.uses++
	set.used = h.uses
	return set.rows
}

func (h *heldRows) keep(of heldKey, now map[string]StateRow, alone bool) {
	set := &heldSet{rows: map[string]StateRow{}}
	for version, r := range now {
		if size := len(version) + len(r.ID) + len(r.Data) + len(r.Side); set.size+size <= h.most {
			set.rows[version], set.size = r, set.size+size
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(of)
	for other := range h.sets {
		if alone && other.factory == of.factory {
			h.drop(other)
		}
	}
	for h.size+set.size > h.most {
		var oldest heldKey
		least := h.uses + 1
		for other, s := range h.sets {
			if s.used < least {
				oldest, least = other, s.used
			}
		}
		h.drop(oldest)
	}
	h.uses++
	set.used = h.uses
	if h.sets == nil {
		h.sets = map[heldKey]*heldSet{}
	}
	h.sets[of], h.size = set, h.size+set.size
}

func (h *heldRows) drop(of heldKey) {
	if set := h.sets[of]; set != nil {
		h.size -= set.size
		delete(h.sets, of)
	}
}
