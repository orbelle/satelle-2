package ledgerpg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// staleCounting counts the commits a store refuses as stale.
type staleCounting struct {
	factory.LedgerStore
	stale atomic.Int64
}

func (s *staleCounting) Commit(head factory.Head, events []factory.Event, state *factory.State) error {
	err := s.LedgerStore.Commit(head, events, state)
	if errors.Is(err, factory.ErrStaleHead) {
		s.stale.Add(1)
	}
	return err
}

// serialized is a staleCounting store that also holds the store's lock
// across each transaction.
type serialized struct {
	*staleCounting
	lock *Store
}

func (s serialized) Serialize(fn func() error) error { return s.lock.Serialize(fn) }

// grantResult is a lease a caller was told it holds.
type grantResult struct {
	item  string
	epoch uint64
	owner string
}

// AC2: two satelle-server processes on one database and one factory, each its
// own pool and cached State, apply 200 claims and renewals each,
// concurrently. hub_events holds one unbroken chain, the head row's state is
// the state after its last event, no lease is held twice, and every commit
// refused as stale was run again or answered with its reason. Run with the
// advisory lock held across each transaction (as satelle-server runs), where
// writers wait and no command runs out of retries, and with the head
// compare alone (a writer skipping the lock), where commits race and are
// refused as stale.
func TestTwoProcessesOneChain(t *testing.T) {
	t.Run("transaction lock", func(t *testing.T) { twoProcesses(t, true) })
	t.Run("head compare alone", func(t *testing.T) { twoProcesses(t, false) })
}

func twoProcesses(t *testing.T, locked bool) {
	db, u := newDB(t)
	store, f := initFactory(t, db)
	const agentsPer, opsPer, stories = 4, 200, 6
	var agents []string
	for p := range 2 {
		for a := range agentsPer {
			agents = append(agents, fmt.Sprintf("p%da%d", p, a))
		}
	}
	grant(t, f, agents...)
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
	p.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, "1111111111111111111111111111111111111111", nil
	}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range stories {
		res, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("story %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", res.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.ID)
	}
	id := store.ID()

	var (
		mu      sync.Mutex
		granted []grantResult
		refusal = map[string]int{}
		ops     atomic.Int64
	)
	answer := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		msg := err.Error()
		switch {
		case errors.Is(err, factory.ErrLeased):
			refusal["leased"]++
		case strings.Contains(msg, "kept moving"):
			refusal["kept moving"]++
		default:
			t.Errorf("AC2: a command failed without a kernel reason: %v", err)
		}
	}
	var processes []*staleCounting
	var wg sync.WaitGroup
	for proc := range 2 {
		// Each process: its own pool, its own cached State.
		pg := openDB(t, u).Store(id)
		counted := &staleCounting{LedgerStore: pg}
		processes = append(processes, counted)
		var store factory.LedgerStore = counted
		if locked {
			store = serialized{counted, pg}
		}
		pf := &factory.Factory{Store: factory.NewCachedLedger(store), Dir: t.TempDir()}
		for a := range agentsPer {
			agent := fmt.Sprintf("p%da%d", proc, a)
			wg.Go(func() {
				rng := rand.New(rand.NewPCG(uint64(proc), uint64(a)))
				var held *grantResult
				for range opsPer / agentsPer {
					ops.Add(1)
					switch {
					case held == nil:
						item := ids[rng.IntN(len(ids))]
						it, err := pf.Claim(agent, factory.Claim{Item: item})
						if err != nil {
							answer(err)
							continue
						}
						g := grantResult{it.ID, it.Lease.Epoch, it.Lease.Owner}
						held = &g
						mu.Lock()
						granted = append(granted, g)
						mu.Unlock()
					case rng.IntN(3) == 0:
						if err := pf.Release(agent, held.item, held.epoch); err != nil {
							answer(err)
							continue
						}
						held = nil
					default:
						if _, err := pf.Renew(agent, held.item, held.epoch); err != nil {
							answer(err)
						}
					}
				}
			})
		}
	}
	wg.Wait()
	stale := processes[0].stale.Load() + processes[1].stale.Load()
	t.Logf("%d commands, %d leases granted, refusals %v, %d commits refused as stale", ops.Load(), len(granted), refusal, stale)
	switch {
	case locked && refusal["kept moving"] != 0:
		t.Errorf("AC2: under the transaction lock %d commands ran out of retries", refusal["kept moving"])
	case !locked && stale == 0:
		t.Error("AC2: no commit was refused as stale: the processes never raced")
	}

	// One unbroken chain: contiguous sequences, each event naming the one
	// before it, and the whole chain verified as the kernel loads it.
	var n, last uint64
	if err := db.pool.QueryRow(context.Background(), `SELECT count(*), max(seq) FROM hub_events WHERE factory = $1`, id).Scan(&n, &last); err != nil {
		t.Fatal(err)
	}
	var breaks int
	if err := db.pool.QueryRow(context.Background(), `SELECT count(*) FROM hub_events e
		LEFT JOIN hub_events p ON p.factory = e.factory AND p.seq = e.seq - 1
		WHERE e.factory = $1 AND e.seq > 1 AND (p.hash IS NULL OR p.hash <> e.prev_hash)`, id).Scan(&breaks); err != nil {
		t.Fatal(err)
	}
	if n != last || breaks != 0 {
		t.Fatalf("AC2: %d events to sequence %d, %d breaks", n, last, breaks)
	}
	s, err := factory.Load(openDB(t, u).Store(id)) // a fresh process: chain, seal and head binding
	if err != nil {
		t.Fatalf("AC2: %v", err)
	}
	if s.Sequence != last {
		t.Fatalf("AC2: state at %d, chain to %d", s.Sequence, last)
	}

	// No lease held twice: per item, each claim takes the next epoch, and a
	// claim follows a release of the lease before it (no lease expired in
	// the run). No two callers were granted the same epoch.
	type lease struct {
		owner string
		epoch uint64
	}
	live := map[string]*lease{}
	epochs := map[string]uint64{}
	for _, e := range s.Events {
		switch e.Operation {
		case factory.OpClaim:
			if l := live[e.Subject]; l != nil {
				t.Fatalf("AC2: event %d: %s claimed by %s while %s holds epoch %d", e.Sequence, e.Subject, e.Actor, l.owner, l.epoch)
			}
			var ev struct{ Epoch uint64 }
			if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
				t.Fatal(err)
			}
			if ev.Epoch != epochs[e.Subject]+1 {
				t.Fatalf("AC2: event %d: %s claimed at epoch %d after %d", e.Sequence, e.Subject, ev.Epoch, epochs[e.Subject])
			}
			epochs[e.Subject] = ev.Epoch
			live[e.Subject] = &lease{e.Actor, ev.Epoch}
		case factory.OpRenew:
			if l := live[e.Subject]; l == nil || l.owner != e.Actor {
				t.Fatalf("AC2: event %d: %s renewed %s it does not hold", e.Sequence, e.Actor, e.Subject)
			}
		case factory.OpRelease:
			if l := live[e.Subject]; l == nil || l.owner != e.Actor || l.epoch != e.Epoch {
				t.Fatalf("AC2: event %d: %s released %s epoch %d it does not hold", e.Sequence, e.Actor, e.Subject, e.Epoch)
			}
			live[e.Subject] = nil
		}
	}
	seen := map[[2]string]bool{}
	for _, g := range granted {
		k := [2]string{g.item, fmt.Sprint(g.epoch)}
		if seen[k] {
			t.Fatalf("AC2: %s epoch %d granted twice", g.item, g.epoch)
		}
		seen[k] = true
	}
	if len(granted) == 0 {
		t.Fatal("AC2: no lease was granted")
	}

	// The head row's state is the state after the last event: every lease
	// the events leave live is the state's lease, and no other.
	for _, item := range ids {
		it, l := s.Items[item], live[item]
		switch {
		case l == nil && it.Lease != nil:
			t.Fatalf("AC2: %s holds a lease no event left live: %+v", item, it.Lease)
		case l != nil && (it.Lease == nil || it.Lease.Owner != l.owner || it.Lease.Epoch != l.epoch):
			t.Fatalf("AC2: %s: state lease %+v, events leave %+v", item, it.Lease, l)
		case it.Epoch != epochs[item]:
			t.Fatalf("AC2: %s at epoch %d, events at %d", item, it.Epoch, epochs[item])
		}
	}
}
