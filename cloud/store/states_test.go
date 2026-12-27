package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func TestAStateGoesOnFromWhereItWasCutOff(t *testing.T) {
	t.Parallel()
	s := open(t)
	ann, _ := s.ann(t)
	events := cloudtest.Ledger(6, "{}")
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts")
	cloudtest.Hold(t, s.Owner, count(t, connect(t, s.Owner), "SELECT id FROM cloud.factories"), events)

	item := func(id string, at uint64) store.StateItem {
		return store.StateItem{ID: id, Place: int(at), Held: true, Seq: at, Brief: []byte(id), Body: []byte(id), Side: []byte(id), Stays: []byte(id), Entered: time.Unix(1, 0), Raised: time.Unix(1, 0), First: time.Unix(1, 0), Stood: time.Unix(1, 0)}
	}
	forward := func(ctx context.Context, first uint64, id string, end func(*store.State) error) error {
		o, err := s.server.State(ctx, ann, "trial", "a form")
		if err != nil {
			return err
		}
		defer o.Close()
		_, err = o.Forward(time.Second, func(o *store.State) error {
			batch, err := o.Events(2)
			if err != nil {
				return err
			}
			if len(batch) != 2 || batch[0].Sequence != first || o.Head != 6 {
				t.Errorf("the work goes on with %+v of %d", batch, o.Head)
			}
			last := batch[len(batch)-1]
			if err := o.Write(store.StateChange{StateHead: store.StateHead{Sequence: last.Sequence, Hash: last.Hash}, Items: []store.StateItem{item(id, last.Sequence)}}); err != nil {
				return err
			}
			return end(o)
		})
		return err
	}
	holds := func(sequence uint64, items int) {
		t.Helper()
		o, err := s.server.State(t.Context(), ann, "trial", "a form")
		must(t, err)
		defer o.Close()
		rows, err := o.Held()
		if err != nil || o.Sequence != sequence || len(rows) != items {
			t.Errorf("the state is at %d with %d items, and not at %d with %d: %v", o.Sequence, len(rows), sequence, items, err)
		}
	}
	whole := func(*store.State) error { return nil }

	must(t, forward(t.Context(), 1, "sto_1", whole))
	holds(2, 1)
	cut := errors.New("cut off")
	if err := forward(t.Context(), 3, "sto_2", func(*store.State) error { return cut }); !errors.Is(err, cut) {
		t.Errorf("work that is cut off says %v", err)
	}
	holds(2, 1)
	ctx, stop := context.WithCancel(t.Context())
	if err := forward(ctx, 3, "sto_2", func(*store.State) error { stop(); return ctx.Err() }); !errors.Is(err, context.Canceled) {
		t.Errorf("work whose program ends says %v", err)
	}
	holds(2, 1)
	must(t, forward(t.Context(), 3, "sto_2", whole))
	must(t, forward(t.Context(), 5, "sto_3", whole))
	holds(6, 3)
}
