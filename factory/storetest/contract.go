package storetest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Harness makes stores of one implementation for the suites.
type Harness struct {
	Name string
	// New returns an empty store.
	New func(t *testing.T) factory.LedgerStore
	// TamperEvent changes the recorded event seq behind the store's back.
	TamperEvent func(t *testing.T, store factory.LedgerStore, seq uint64)
	// TamperState changes the stored sealed state behind the store's back.
	TamperState func(t *testing.T, store factory.LedgerStore)
	// TamperManifest changes item id's digest in the stored state's
	// manifest behind the store's back, leaving the item and the seal.
	TamperManifest func(t *testing.T, store factory.LedgerStore, id string)
	// Cached runs the store behind a factory.CachedLedger in the parity
	// suite, its cache dropped before every command.
	Cached bool
}

// Owner is the person the suites' ledgers are initialised by.
var Owner = factory.Owner{Name: "bob", OSUser: "bob", Origin: factory.Origin{Host: "storetest", Session: "init"}}

func genesis(t *testing.T, store factory.LedgerStore) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwnedIn(store, "app", Owner)
	if err != nil {
		t.Fatal(err)
	}
	f.Dir = t.TempDir() // blobs and tokens
	return f
}

// capture stages a command: the factory runs it on the store's head, and
// the commit it would make is kept instead of written.
type capture struct {
	factory.LedgerStore
	staged *staged
}

type staged struct {
	head   factory.Head
	events []factory.Event
	state  *factory.State
}

func (c *capture) Commit(head factory.Head, events []factory.Event, state *factory.State) error {
	c.staged = &staged{head, events, state}
	return nil
}

func stage(t *testing.T, store factory.LedgerStore, op func(*factory.Factory) error) *staged {
	t.Helper()
	c := &capture{LedgerStore: store}
	if err := op(&factory.Factory{Store: c, Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if c.staged == nil {
		t.Fatal("the command committed nothing")
	}
	return c.staged
}

func grant(name string) func(*factory.Factory) error {
	return func(f *factory.Factory) error {
		return f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{"developer"}})
	}
}

func head(t *testing.T, store factory.LedgerStore) (factory.Head, *factory.State) {
	t.Helper()
	h, s, err := store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	return h, s
}

func stateBytes(t *testing.T, s *factory.State) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func load(t *testing.T, store factory.LedgerStore) *factory.State {
	t.Helper()
	s, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Contract runs the store contract (story 17 AC4) and the factory's retry
// on a stale head (AC3) against h's stores.
func Contract(t *testing.T, h Harness) {
	t.Run("observation log", func(t *testing.T) { ObservationLog(t, h) })

	t.Run("AC1 lease expiries are rows updated in place at the head", func(t *testing.T) {
		store := h.New(t)
		genesis(t, store)
		x := factory.ExpiriesOf(store)
		if x == nil {
			t.Fatal("AC1: the store keeps no lease expiries")
		}
		head, _, err := store.LoadHead()
		if err != nil {
			t.Fatal(err)
		}
		for i, until := range []int64{1000, 2000, 1500} {
			if err := x.PutExpiries(head, []factory.Expiry{{Subject: "sto_1", Epoch: 1, Until: until, Renewed: until - 300}}); err != nil {
				t.Fatalf("AC1: renewal %d: %v", i, err)
			}
		}
		if err := x.PutExpiries(head, []factory.Expiry{{Subject: factory.DriverLeaseSubject, Epoch: 3, Until: 900, Renewed: 600, Version: "2.1.0"}}); err != nil {
			t.Fatal(err)
		}
		rows, err := x.LoadExpiries()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows["sto_1"].Until != 1500 || rows["sto_1"].Renewed != 1200 || rows[factory.DriverLeaseSubject].Version != "2.1.0" {
			t.Fatalf("AC1: the expiry rows are %+v", rows)
		}
		if err := x.PutExpiries(head, []factory.Expiry{{Subject: "sto_1", Epoch: 2, Until: 10, Renewed: 5}}); err != nil {
			t.Fatal(err)
		}
		if rows, _ = x.LoadExpiries(); rows["sto_1"].Epoch != 2 || rows["sto_1"].Until != 10 {
			t.Fatalf("AC1: a new epoch did not replace the row: %+v", rows["sto_1"])
		}
		if err := x.PutExpiries(factory.Head{Seq: head.Seq + 1, Hash: "sha256:other"}, []factory.Expiry{{Subject: "sto_1", Epoch: 2, Until: 99}}); !errors.Is(err, factory.ErrStaleHead) {
			t.Fatalf("AC1: a renewal at another head: %v", err)
		}
		if after, _, err := store.LoadHead(); err != nil || after != head {
			t.Fatalf("AC1: the renewals moved the head from %v to %v (%v)", head, after, err)
		}
	})

	t.Run("empty store has no head", func(t *testing.T) {
		if _, _, err := h.New(t).LoadHead(); err == nil {
			t.Fatal("an empty store loaded a head")
		}
	})

	// AC4: event reads after a sequence and up to a limit.
	t.Run("read events after a sequence up to a limit", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		for _, name := range []string{"ada", "cy"} {
			if err := grant(name)(f); err != nil {
				t.Fatal(err)
			}
		}
		all, err := store.ReadEvents(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		n := uint64(len(all))
		for i, e := range all {
			if e.Sequence != uint64(i+1) {
				t.Fatalf("event %d has sequence %d", i+1, e.Sequence)
			}
		}
		for _, c := range []struct {
			after uint64
			limit int
			want  []uint64
		}{
			{1, 2, []uint64{2, 3}},
			{n - 1, 10, []uint64{n}},
			{n, 0, nil},
			{0, 1, []uint64{1}},
		} {
			got, err := store.ReadEvents(c.after, c.limit)
			if err != nil {
				t.Fatal(err)
			}
			var seqs []uint64
			for _, e := range got {
				seqs = append(seqs, e.Sequence)
			}
			if fmt.Sprint(seqs) != fmt.Sprint(c.want) {
				t.Fatalf("after %d limit %d: %v, want %v", c.after, c.limit, seqs, c.want)
			}
		}
		if _, err := store.ReadEvents(n+1, 0); err == nil {
			t.Fatal("read events after a sequence beyond the head")
		}
	})

	// AC4: append after head; a committed state bound to its head.
	t.Run("append after head binds the state to it", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		before, _ := head(t, store)
		if err := grant("ada")(f); err != nil {
			t.Fatal(err)
		}
		after, s := head(t, store)
		added, err := store.ReadEvents(before.Seq, 0)
		if err != nil {
			t.Fatal(err)
		}
		if after.Seq != before.Seq+1 || len(added) != 1 || added[0].Prev != before.Hash {
			t.Fatalf("head %+v after %+v, appended %+v", after, before, added)
		}
		last := added[len(added)-1]
		if s.Sequence != last.Sequence || after.Seq != last.Sequence || after.Hash != last.Hash || len(s.Events) != 0 {
			t.Fatalf("state at %d, head %+v, last event %d %s, events in state %d", s.Sequence, after, last.Sequence, last.Hash, len(s.Events))
		}
		if _, ok := load(t, store).Authority["ada"]; !ok {
			t.Fatal("the committed state lost the grant")
		}
	})

	// AC4: refuse an append after a stale head; nothing is written.
	t.Run("refuse an append after a stale head", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		late := stage(t, store, grant("late"))
		if err := grant("first")(f); err != nil {
			t.Fatal(err)
		}
		moved, s := head(t, store)
		if err := store.Commit(late.head, late.events, late.state); !errors.Is(err, factory.ErrStaleHead) {
			t.Fatalf("a commit after a stale head: %v", err)
		}
		now, s2 := head(t, store)
		if now != moved || !bytes.Equal(stateBytes(t, s), stateBytes(t, s2)) {
			t.Fatal("a refused commit changed the store")
		}
	})

	// AC4: two concurrent committers, exactly one wins; reload after a
	// refusal and commit on the new head.
	t.Run("two concurrent committers exactly one wins", func(t *testing.T) {
		store := h.New(t)
		genesis(t, store)
		base, _ := head(t, store)
		a, b := stage(t, store, grant("ada")), stage(t, store, grant("cy"))
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, c := range []*staged{a, b} {
			wg.Go(func() { errs[i] = store.Commit(c.head, c.events, c.state) })
		}
		wg.Wait()
		won := -1
		for i, err := range errs {
			switch {
			case err == nil && won < 0:
				won = i
			case errors.Is(err, factory.ErrStaleHead):
			default:
				t.Fatalf("committers: %v", errs)
			}
		}
		if won < 0 {
			t.Fatalf("no committer won: %v", errs)
		}
		winner, loser := []*staged{a, b}[won], []string{"ada", "cy"}[1-won]
		now, s := head(t, store)
		if now.Seq != base.Seq+1 || now.Hash != winner.events[0].Hash || !bytes.Equal(stateBytes(t, s), stateBytes(t, winner.state)) {
			t.Fatalf("head %+v after %+v is not the winner's", now, base)
		}
		// Reload after the refusal: the loser runs again on the new head.
		retry := stage(t, store, grant(loser))
		if retry.head != now {
			t.Fatalf("restaged at %+v, head %+v", retry.head, now)
		}
		if err := store.Commit(retry.head, retry.events, retry.state); err != nil {
			t.Fatal(err)
		}
		got := load(t, store)
		if _, ok := got.Authority["ada"]; !ok {
			t.Fatal("ada missing after reload")
		}
		if _, ok := got.Authority["cy"]; !ok {
			t.Fatal("cy missing after reload")
		}
	})

	// AC4: a commit whose state is not bound to its head, or whose events do
	// not chain, is refused and writes nothing.
	t.Run("a commit not bound to its head is refused", func(t *testing.T) {
		store := h.New(t)
		genesis(t, store)
		before, s := head(t, store)
		good := stage(t, store, grant("ada"))
		bad := map[string]func(c *staged){
			"sequence": func(c *staged) { c.state.Sequence++ },
			"seal":     func(c *staged) { c.state.Integrity = "sha256:" + strings.Repeat("0", 64) },
			"unsealed": func(c *staged) { c.state.Config.Name = "changed" },
			// Seal 2: a manifest that is not the items', a seal version
			// that is not the one sealed, a seal 1 state with a manifest.
			"manifest": func(c *staged) {
				c.state.Manifest = factory.Manifest{"sto_zzz": {Item: "sha256:x", Stub: "sha256:y"}}
			},
			"seal version": func(c *staged) { c.state.Seal = 3 },
			"seal 1 with a manifest": func(c *staged) {
				c.state.Seal, c.state.Manifest = 0, factory.Manifest{}
			},
			"chain":     func(c *staged) { c.events[0].Prev = "sha256:other" },
			"events":    func(c *staged) { c.state.Events = c.events },
			"no events": func(c *staged) { c.events = nil },
		}
		for name, spoil := range bad {
			c := stage(t, store, grant("ada"))
			spoil(c)
			if err := store.Commit(c.head, c.events, c.state); err == nil || errors.Is(err, factory.ErrStaleHead) {
				t.Fatalf("%s: a spoiled commit: %v", name, err)
			}
			if now, s2 := head(t, store); now != before || !bytes.Equal(stateBytes(t, s), stateBytes(t, s2)) {
				t.Fatalf("%s: a refused commit changed the store", name)
			}
		}
		if err := store.Commit(good.head, good.events, good.state); err != nil {
			t.Fatal(err)
		}
		// The genesis commit is made once.
		events, err := store.ReadEvents(0, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, sealed := head(t, store)
		if err := store.Commit(factory.Head{}, events, sealed); !errors.Is(err, factory.ErrStaleHead) {
			t.Fatalf("a second genesis: %v", err)
		}
	})

	// AC4: the chain verified on load; the integrity failure on a changed
	// record.
	t.Run("a changed record fails the chain on load", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		if err := grant("ada")(f); err != nil {
			t.Fatal(err)
		}
		load(t, store)
		h.TamperEvent(t, store, 2)
		if _, err := factory.Load(store); err == nil || !strings.Contains(err.Error(), "event 2") {
			t.Fatalf("a changed record loaded: %v", err)
		}
		if err := grant("cy")(f); err == nil {
			t.Fatal("a command committed onto a changed record")
		}
	})

	// AC4: the integrity failure on a changed state, sealed with seal 2.
	t.Run("a changed state fails its seal on load", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		if s := load(t, store); s.Seal != factory.SealVersion {
			t.Fatalf("genesis sealed with seal %d", s.Seal)
		}
		h.TamperState(t, store)
		if _, err := factory.Load(store); err == nil || !strings.Contains(err.Error(), "integrity") {
			t.Fatalf("a changed state loaded: %v", err)
		}
		if err := grant("cy")(f); err == nil {
			t.Fatal("a command committed onto a changed state")
		}
	})

	// AC3, AC5: a stored manifest changed outside Satelle fails its seal on
	// load, naming the item whose digest no longer matches.
	t.Run("a changed manifest fails its seal on load", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
		if _, err := f.ApplyPolicy("bob", "", policy(process(map[string]kernel.Member{"self": {}}, flow), revA)); err != nil {
			t.Fatal(err)
		}
		story, err := f.NewStory("bob", factory.StoryFile{Title: "one"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", story.ID); err != nil {
			t.Fatal(err)
		}
		if _, ok := load(t, store).Manifest[story.ID]; !ok {
			t.Fatalf("the story %s is not in the manifest", story.ID)
		}
		h.TamperManifest(t, store, story.ID)
		if _, err := factory.Load(store); err == nil || !strings.Contains(err.Error(), story.ID) {
			t.Fatalf("a changed manifest loaded: %v", err)
		}
		if err := grant("cy")(f); err == nil {
			t.Fatal("a command committed onto a changed manifest")
		}
	})

	// AC3: a command refused as stale is run again on the new head, at most
	// three times, then fails saying the factory kept moving.
	t.Run("a stale commit runs the command again", func(t *testing.T) {
		for _, moves := range []int{1, 2, 3} {
			store := h.New(t)
			genesis(t, store)
			r := &racing{LedgerStore: store, moves: moves}
			r.other = &factory.Factory{Store: store, Dir: t.TempDir()}
			f := &factory.Factory{Store: r, Dir: t.TempDir()}
			err := grant("ada")(f)
			s := load(t, store)
			_, granted := s.Authority["ada"]
			switch {
			case moves < 3 && (err != nil || !granted || r.commits != moves+1):
				t.Fatalf("%d moves: %v, granted %v after %d commits", moves, err, granted, r.commits)
			case moves == 3 && (err == nil || !strings.Contains(err.Error(), "kept moving") || granted || r.commits != 3):
				t.Fatalf("3 moves: %v, granted %v after %d commits", err, granted, r.commits)
			}
			for i := range min(moves, 3) {
				if _, ok := s.Authority[fmt.Sprintf("other%d", i)]; !ok {
					t.Fatalf("%d moves: the other writer's commit %d is missing", moves, i)
				}
			}
		}
	})

	// AC3: the command's checks run on the state it commits on: a claim
	// that loses to another claim is refused on the retry, never granted
	// twice.
	t.Run("a retried command checks the state it commits on", func(t *testing.T) {
		store := h.New(t)
		f := genesis(t, store)
		flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
		p := process(map[string]kernel.Member{"self": {}}, flow)
		for _, step := range []func(*factory.Factory) error{
			grant("claude"), grant("gemini"),
			func(f *factory.Factory) error { _, err := f.ApplyPolicy("bob", "", policy(p, revA)); return err },
		} {
			if err := step(f); err != nil {
				t.Fatal(err)
			}
		}
		story, err := f.NewStory("bob", factory.StoryFile{Title: "one"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", story.ID); err != nil {
			t.Fatal(err)
		}
		r := &racing{LedgerStore: store, moves: 1, move: func(other *factory.Factory, _ int) error {
			_, err := other.Claim("gemini", factory.Claim{Item: story.ID})
			return err
		}}
		r.other = &factory.Factory{Store: store, Dir: t.TempDir()}
		if _, err := (&factory.Factory{Store: r, Dir: t.TempDir()}).Claim("claude", factory.Claim{Item: story.ID}); err == nil {
			t.Fatal("a claim granted on a state another claim had moved")
		}
		if it := load(t, store).Items[story.ID]; it.Lease == nil || it.Lease.Owner != "gemini" || it.Lease.Epoch != 1 {
			t.Fatalf("lease after the race: %+v", it.Lease)
		}
	})

	// Concurrent factories on one store: every command commits or answers
	// with its reason, and the chain stays one unbroken line.
	t.Run("concurrent factories keep one chain", func(t *testing.T) {
		store := h.New(t)
		genesis(t, store)
		const n = 8
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				errs[i] = grant(fmt.Sprintf("p%d", i))(&factory.Factory{Store: store, Dir: t.TempDir()})
			})
		}
		wg.Wait()
		s := load(t, store)
		for i, err := range errs {
			_, ok := s.Authority[fmt.Sprintf("p%d", i)]
			if err == nil != ok || err != nil && !strings.Contains(err.Error(), "kept moving") {
				t.Fatalf("p%d: %v, granted %v", i, err, ok)
			}
		}
	})
}

func ObservationLog(t *testing.T, h Harness) {
	store := h.New(t)
	genesis(t, store)
	log := factory.ObservationLogOf(store)
	if log == nil {
		t.Fatalf("%s keeps no observation log", h.Name)
	}
	if n, hash, err := log.ObservationTail(); err != nil || n != 0 || hash != "" {
		t.Fatalf("an empty log's tail: %d %q %v", n, hash, err)
	}
	line := func(id, op, subject string) factory.ObsLine {
		return factory.ObsLine{ID: id, At: "2026-12-18T09:00:00Z", Actor: "satelle", Host: "storetest", Session: "s1", Op: op,
			Subject: subject, Epoch: 2, Evidence: json.RawMessage(`{"harness":"claude","note":"<a> & b"}`)}
	}
	for _, l := range []factory.ObsLine{line("obs_1", factory.OpHookRun, "a"), line("obs_2", factory.OpWouldRefuse, "b"), line("obs_3", factory.OpSessionSeen, "s1")} {
		if ok, err := log.AppendObservation(l, factory.ObsMatch{}, nil); err != nil || !ok {
			t.Fatalf("append %s: %v %v", l.ID, ok, err)
		}
	}
	dup := func(o factory.ObsLine) bool { return o.Op == factory.OpSessionSeen && o.Session == "s1" }
	if ok, err := log.AppendObservation(line("obs_4", factory.OpSessionSeen, "s1"), factory.ObsMatch{Ops: []string{factory.OpSessionSeen}}, dup); err != nil || ok {
		t.Fatalf("a duplicate session.seen was appended: %v %v", ok, err)
	}
	all, err := factory.ScanAll(log, factory.ObsMatch{})
	if err != nil || len(all) != 3 {
		t.Fatalf("lines: %+v %v", all, err)
	}
	prev := ""
	for i, o := range all {
		b, err := o.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		if o.N != uint64(i+1) || o.Prev != prev || o.Hash != factory.ObsLineHash(b) || o.Epoch != 2 || string(o.Evidence) != `{"harness":"claude","note":"\u003ca\u003e \u0026 b"}` {
			t.Fatalf("line %d: %+v", i+1, o)
		}
		prev = o.Hash
	}
	if n, hash, err := log.ObservationTail(); err != nil || n != 3 || hash != all[2].Hash {
		t.Fatalf("tail %d %s %v", n, hash, err)
	}
	for _, c := range []struct {
		m    factory.ObsMatch
		want []string
	}{
		{factory.ObsMatch{Ops: []string{factory.OpWouldRefuse, factory.OpSessionSeen}}, []string{"obs_2", "obs_3"}},
		{factory.ObsMatch{ID: "obs_1"}, []string{"obs_1"}},
		{factory.ObsMatch{After: 1}, []string{"obs_2", "obs_3"}},
		{factory.ObsMatch{After: 1, Ops: []string{factory.OpHookRun}}, nil},
	} {
		got, err := factory.ScanAll(log, c.m)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, o := range got {
			ids = append(ids, o.ID)
		}
		if fmt.Sprint(ids) != fmt.Sprint(c.want) {
			t.Fatalf("scan %+v: %v, want %v", c.m, ids, c.want)
		}
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := log.AppendObservation(line(fmt.Sprintf("obs_c%d", i), factory.OpHookRun, "c"), factory.ObsMatch{}, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	all, err = factory.ScanAll(log, factory.ObsMatch{})
	if err != nil || len(all) != 11 {
		t.Fatalf("after concurrent appends: %d lines %v", len(all), err)
	}
	for i := 1; i < len(all); i++ {
		if all[i].N != uint64(i+1) || all[i].Prev != all[i-1].Hash {
			t.Fatalf("concurrent appends broke the chain at line %d", i+1)
		}
	}
}

// racing is a store whose first moves commits are preceded by another
// writer's command, so that each of them is refused as stale.
type racing struct {
	factory.LedgerStore
	other   *factory.Factory
	move    func(other *factory.Factory, i int) error
	moves   int
	commits int
}

func (r *racing) Commit(head factory.Head, events []factory.Event, state *factory.State) error {
	r.commits++
	if r.commits <= r.moves {
		move := r.move
		if move == nil {
			move = func(other *factory.Factory, i int) error { return grant(fmt.Sprintf("other%d", i))(other) }
		}
		if err := move(r.other, r.commits-1); err != nil {
			return err
		}
	}
	return r.LedgerStore.Commit(head, events, state)
}
