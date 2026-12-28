package store_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (s stage) listens(t *testing.T, token string) (store.Machine, *store.Notices) {
	t.Helper()
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	n, err := s.hub.Listen(t.Context(), token, who, "trial")
	must(t, err)
	t.Cleanup(n.Close)
	return who, n
}

func (d *desk) inBubble(t *testing.T, tracer pgx.QueryTracer) *desk {
	t.Helper()
	hub, err := store.OpenHub(t.Context(), d.Hub, tracer)
	must(t, err)
	t.Cleanup(hub.Close)
	in := *d
	in.t, in.hub = t, hub
	return &in
}

func told(n *store.Notices) (told, open bool) {
	select {
	case _, open = <-n.Told():
		return open, open
	default:
		return false, true
	}
}

func TestARenewalTellsNobody(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	leads, first, second := s.token(t, account, ""), s.token(t, account, ""), s.token(t, account, "")
	who, err := s.hub.Who(t.Context(), leads)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	outer := &desk{stage: s, ann: store.Account{ID: account}, prime: who, term: s.beat(t, who, false).Term}
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		worker, hears := d.listens(t, first)
		asker, _ := d.listens(t, second)
		_, prime := d.listens(t, leads)
		d.beat(t, worker, false)
		d.beat(t, asker, false)
		lease := d.with(t, d.prime, cloud.Beat{Term: d.term, Gives: []cloud.Lease{{Event: 7, Host: worker.Host}}}).Leases[0].ID
		d.order(asker, "run_a")
		time.Sleep(1100 * time.Millisecond)
		for name, n := range map[string]*store.Notices{"worker": hears, "prime": prime} {
			if got, _ := told(n); !got {
				t.Errorf("the %s is not told when it has connected", name)
			}
		}
		for second := range 60 {
			d.with(t, d.prime, cloud.Beat{Term: d.term})
			d.with(t, worker, cloud.Beat{Holds: []cloud.Lease{{ID: lease}}})
			d.order(asker, "run_a")
			time.Sleep(time.Second)
			for name, n := range map[string]*store.Notices{"worker": hears, "prime": prime} {
				if got, open := told(n); got || !open {
					t.Fatalf("in second %d a renewal tells the %s, or ends its connection (open: %v)", second, name, open)
				}
			}
		}
		d.works(worker, 8)
		time.Sleep(time.Second)
		if got, _ := told(hears); !got {
			t.Error("after the renewals a lease tells nobody")
		}
	})
}

func TestTheConnectionEndsWithTheMachineOrItsSignIn(t *testing.T) {
	t.Parallel()
	outer := newDesk(t)
	tokens := []string{outer.token(t, outer.ann.ID, ""), outer.token(t, outer.ann.ID, ""), outer.token(t, outer.ann.ID, "")}
	for _, token := range tokens {
		who, err := outer.hub.Who(t.Context(), token)
		must(t, err)
		outer.beat(t, who, false)
	}
	synctest.Test(t, func(t *testing.T) {
		d := outer.inBubble(t, nil)
		removed, gone := d.listens(t, tokens[0])
		_, revoked := d.listens(t, tokens[1])
		_, stays := d.listens(t, tokens[2])
		time.Sleep(6 * time.Second)
		all := map[string]*store.Notices{"removed machine": gone, "revoked sign-in": revoked, "other machine": stays}
		for name, n := range all {
			if got, open := told(n); !got || !open {
				t.Fatalf("the connection of the %s is not open and told before anything happened", name)
			}
		}
		must(t, outer.server.Remove(context.Background(), outer.ann.ID, "trial", removed.Host))
		must(t, outer.server.Revoke(context.Background(), tokens[1]))
		time.Sleep(20 * time.Second)
		for name, n := range all {
			told(n)
			if _, open := told(n); open != (n == stays) {
				t.Errorf("20 seconds later the connection of the %s is open: %v", name, open)
			}
		}
	})
}

type statements struct{ atomic.Int64 }

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	s.Add(1)
	return ctx
}

func (s *statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestMoreConnectionsCostTheDatabaseNoMoreStatements(t *testing.T) {
	t.Parallel()
	outer := newDesk(t)
	token := outer.token(t, outer.ann.ID, "")
	synctest.Test(t, func(t *testing.T) {
		var ran statements
		d := outer.inBubble(t, &ran)
		var minutes []int64
		for range 2 {
			for range 20 {
				d.listens(t, token)
			}
			time.Sleep(100 * time.Millisecond)
			before := ran.Load()
			time.Sleep(time.Minute)
			minutes = append(minutes, ran.Load()-before)
		}
		if minutes[0] == 0 || minutes[0] != minutes[1] {
			t.Errorf("a minute with 20 connections runs %d statements, and one with 40 runs %d", minutes[0], minutes[1])
		}
	})
}
