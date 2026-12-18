package replica

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

var errHubMoved = errors.New("the hub moved while the replica fetched an item")

type divergence struct {
	error
	at hub.Position
}

func (d divergence) Unwrap() error { return d.error }

func diverged(err error) error { return divergence{error: err} }

func emptyState() *factory.State {
	return factory.Held(&factory.State{}, nil, nil, nil, nil)
}

func rowOf(e factory.Event) factory.IndexRow {
	return factory.IndexRow{Sequence: e.Sequence, Hash: e.Hash, Operation: e.Operation, Item: e.Subject, Actor: e.Actor, At: e.At}
}

func (r *remote) fold(ctx context.Context, c *hub.Client, old *factory.State, fresh []factory.Event, a *hub.ActiveFold) (*factory.State, error) {
	index := slices.Clone(old.IndexSince(0))
	base := uint64(len(index))
	index = slices.Grow(index, len(fresh))
	for _, e := range fresh {
		index = append(index, rowOf(e))
	}
	bodies := map[uint64]factory.Event{}
	for _, e := range old.HeldEvents() {
		bodies[e.Sequence] = e
	}
	for _, e := range fresh {
		bodies[e.Sequence] = e
	}
	header := *a.State
	keep := func(seq uint64) bool {
		return header.Items[index[seq-1].Item] != nil
	}
	pinned := map[uint64]bool{}
	for _, seq := range a.Pinned {
		pinned[seq] = true
	}
	provisional := factory.Held(&header, a.Stubs, index, nil, a.Pinned)
	fetched := map[string]bool{}
	fetch := func(id string) error {
		if fetched[id] {
			return nil
		}
		fetched[id] = true
		rep, err := c.Item(ctx, id, provisional.Sequence)
		if err != nil {
			if errors.Is(err, hub.ErrDiverged) {
				return diverged(err)
			}
			return err
		}
		if rep.Hub == header.HubID && rep.Head.Seq > provisional.Sequence {
			return errHubMoved
		}
		if err := rep.CheckItem(id, header.HubID, header.Manifest, provisional); err != nil {
			return diverged(err)
		}
		for _, wire := range rep.Events {
			e := wire.Event(wire.Hash)
			bodies[e.Sequence] = e
		}
		return nil
	}
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range header.Items {
			if !yield(id) {
				return
			}
		}
	}) {
		if it := old.Items[id]; it != nil && !it.Stubbed() {
			continue
		}
		for _, row := range old.ItemIndex(id) {
			if _, ok := bodies[row.Sequence]; !ok {
				if err := fetch(id); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	for _, seq := range a.Pinned {
		if _, ok := bodies[seq]; ok || seq > base {
			continue
		}
		id := index[seq-1].Item
		if _, known := header.Manifest[id]; !known {
			return nil, fmt.Errorf("the hub pins event %d, which this replica does not hold; run satelle pull --reset", seq)
		}
		if err := fetch(id); err != nil {
			return nil, err
		}
	}
	held := make([]factory.Event, 0, len(bodies))
	for seq, e := range bodies {
		if keep(seq) || pinned[seq] {
			held = append(held, e)
		}
	}
	slices.SortFunc(held, func(x, y factory.Event) int { return cmp.Compare(x.Sequence, y.Sequence) })
	for _, row := range index {
		if keep(row.Sequence) || pinned[row.Sequence] {
			if _, ok := bodies[row.Sequence]; !ok {
				return nil, diverged(fmt.Errorf("the replica holds no body for event %d of item %s", row.Sequence, row.Item))
			}
		}
	}
	return factory.Held(&header, a.Stubs, index, held, a.Pinned), nil
}

type DoctorReport struct {
	replicadb.Report
	Hub         hub.Position
	Compared    uint64
	HubHash     string
	IndexHash   string
	OtherHub    bool
	HubBehind   bool
	Agrees      bool
	Unreachable error
	Refused     error
}

func (s *Store) Doctor(ctx context.Context) (DoctorReport, error) {
	var rep DoctorReport
	r := s.remote
	if r == nil {
		return rep, errors.New("this checkout holds no replica; satelle doctor --replica runs on a joined machine")
	}
	err := r.disk(func() error {
		db, err := replicadb.Open(r.dbPath())
		if err != nil {
			return err
		}
		defer db.Close()
		rep.Report, err = db.Check()
		return err
	})
	if err != nil {
		return rep, err
	}
	c, err := r.client()
	if err != nil {
		rep.Unreachable = err
		return rep, nil
	}
	at, err := c.EventsFold(ctx, rep.Head.Seq, 0, hub.FoldActive)
	switch {
	case errors.Is(err, hub.ErrUnreachable):
		rep.Unreachable = err
		return rep, nil
	case errors.Is(err, hub.ErrDiverged) && at.Hub != "":
	case err != nil:
		rep.Refused = err
		return rep, nil
	}
	return rep, r.compare(&rep, at, err != nil)
}

func (r *remote) compare(rep *DoctorReport, at hub.Reply, behind bool) error {
	db, err := replicadb.Open(r.dbPath())
	if err != nil {
		return err
	}
	defer db.Close()
	m, s, err := db.Load()
	if err != nil {
		return err
	}
	rep.Hub = at.Position
	if m.Hub != at.Hub {
		rep.OtherHub = true
		return nil
	}
	if behind || at.Head.Seq < rep.Head.Seq {
		rep.HubBehind = true
		rep.Compared, rep.HubHash = at.Head.Seq, at.Head.Hash
		if row, ok := s.IndexAt(at.Head.Seq); ok {
			rep.IndexHash = row.Hash
		}
		return nil
	}
	rep.Compared, rep.HubHash, rep.IndexHash = rep.Head.Seq, at.Prev, rep.Head.Hash
	rep.Agrees = rep.HubHash == rep.IndexHash
	return nil
}
