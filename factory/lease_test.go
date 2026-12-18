package factory

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	polA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tipB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tipC = "cccccccccccccccccccccccccccccccccccccccc"
)

// leaseFixture is an owned ledger with an applied delivery policy (code is
// a worktree station of role developer), agent claude holding developer,
// and two stories placed at code. Its clock is the test's.
type leaseFixture struct {
	t     *testing.T
	f     *Factory
	clock time.Time
	ids   []string
}

func newLeaseFixture(t *testing.T) *leaseFixture {
	t.Helper()
	x := &leaseFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done", Scope: kernel.Scope{Write: []string{"src/**"}}},
			"done": {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"one", "two"} {
		r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		x.ids = append(x.ids, r.ID)
	}
	return x
}

func (x *leaseFixture) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *leaseFixture) ops(id string) []string {
	var out []string
	for _, e := range x.state().Events {
		if e.Subject == id {
			out = append(out, e.Operation)
		}
	}
	return out
}

func TestKernelClaimsAreExclusivePerItemAndRunInParallel(t *testing.T) {
	x := newLeaseFixture(t)
	a, err := x.f.Claim("claude", Claim{Item: x.ids[0]})
	if err != nil || a.Lease == nil || a.Lease.Epoch != 1 || a.Lease.Owner != "claude" || a.Git.Branch != "story/"+x.ids[0] {
		t.Fatalf("claim: %+v %v", a, err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: x.ids[0]}); !errors.Is(err, ErrLeased) {
		t.Fatalf("second claim of a leased item: %v", err)
	}
	// With no item named, the other eligible story is taken: two at once.
	b, err := x.f.Claim("claude", Claim{Member: "self", Station: "code"})
	if err != nil || b.ID != x.ids[1] {
		t.Fatalf("parallel claim: %+v %v", b, err)
	}
	if _, err := x.f.Claim("claude", Claim{}); !errors.Is(err, ErrIdle) {
		t.Fatalf("nothing left: %v", err)
	}
	s := x.state()
	if s.Items[x.ids[0]].Lease == nil || s.Items[x.ids[1]].Lease == nil {
		t.Fatal("both stories must be leased at once")
	}
	if e := s.Events[len(s.Events)-1]; e.Operation != OpClaim || e.Epoch != 1 || e.ActorKind != "agent" {
		t.Fatalf("claim event: %+v", e)
	}
}

func TestConcurrentClaimsOneWins(t *testing.T) {
	x := newLeaseFixture(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for range 8 {
		wg.Go(func() {
			if _, err := x.f.Claim("claude", Claim{Item: x.ids[0]}); err == nil {
				mu.Lock()
				won++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if won != 1 || x.state().Items[x.ids[0]].Epoch != 1 {
		t.Fatalf("%d claims won", won)
	}
}

func TestKernelLeaseFencing(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`}) // the driver's dispatch
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Renew("claude", id, 9); !errors.Is(err, ErrFenced) {
		t.Fatalf("renewed a stale epoch: %v", err)
	}
	if _, err := x.f.Renew("bob", id, a.Lease.Epoch); !errors.Is(err, ErrFenced) {
		t.Fatalf("renewed another principal's lease: %v", err)
	}
	x.clock = x.clock.Add(200 * time.Second)
	r, err := x.f.Renew("claude", id, a.Lease.Epoch)
	if err != nil || r.Lease.Until != x.clock.UnixMilli()+LeaseSeconds*1000 {
		t.Fatalf("renew: %+v %v", r, err)
	}
	x.clock = x.clock.Add(LeaseSeconds * time.Second)
	if err := x.f.Push("claude", id, a.Lease.Epoch, "", tipB); !errors.Is(err, ErrFenced) {
		t.Fatalf("an expired holder pushed: %v", err)
	}
	// An expired dispatched epoch is settled with one lapse before it is
	// replaced (S10 rework item 2).
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil || !strings.Contains(err.Error(), "unsettled") {
		t.Fatalf("an unsettled dispatched lease was replaced: %v", err)
	}
	if _, err := x.f.Lapse(id, a.Lease.Epoch, LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	b, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil || b.Lease.Epoch != 2 {
		t.Fatalf("reclaim after expiry: %+v %v", b, err)
	}
	if _, err := x.f.Present("claude", id, a.Lease.Epoch, tipB); !errors.Is(err, ErrFenced) {
		t.Fatalf("the fenced holder presented: %v", err)
	}
	if err := x.f.Release("claude", id, b.Lease.Epoch); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Lease != nil {
		t.Fatalf("release kept the lease: %+v", it.Lease)
	}
	if got := strings.Join(x.ops(id), ","); got != "story.new,story.confirm,item.place,agent.selected,claim,renew,lease.lapse,claim,release" {
		t.Fatalf("history: %s", got)
	}
}

func TestPersonsOpenButDoNotClaim(t *testing.T) {
	x := newLeaseFixture(t)
	if _, err := x.f.Claim("bob", Claim{Item: x.ids[0]}); err == nil || !strings.Contains(err.Error(), "satelle open") {
		t.Fatalf("a person claimed work: %v", err)
	}
	it, err := x.f.Claim("bob", Claim{Item: x.ids[0], Interactive: true})
	if err != nil || !it.Lease.Interactive || it.Lease.Owner != "bob" {
		t.Fatalf("open: %+v %v", it, err)
	}
	if err := x.f.AddPrincipal("bob", "gemini", kernel.Principal{Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Claim("gemini", Claim{Item: x.ids[1]}); err == nil || !strings.Contains(err.Error(), "lacks role developer") {
		t.Fatalf("an agent without the station role claimed: %v", err)
	}
}

func TestUnplacedAndDriverStationsAreNotClaimed(t *testing.T) {
	f := ownedLedger(t)
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "waiting"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("bob", Claim{Item: r.ID, Interactive: true}); err == nil {
		t.Fatal("claimed with no applied policy")
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "unit",
		Stations: map[string]kernel.Station{"unit": {Gates: []string{"x"}, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("bob", Claim{Item: r.ID, Interactive: true}); err == nil || !strings.Contains(err.Error(), "driver performs it") {
		t.Fatalf("claimed a driver station: %v", err)
	}
}

func TestPushThenDonePresentsTheRecordedTip(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("claude", id, e, "story/other", polA); err == nil {
		t.Fatal("recorded another branch")
	}
	if err := x.f.Push("claude", id, e, polA, tipB); err == nil {
		t.Fatal("pushed from a tip the hub never recorded")
	}
	if err := x.f.Push("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, tipB); err == nil {
		t.Fatal("presented an unconfirmed push")
	}
	if err := x.f.PushConfirmed("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, polA); err == nil {
		t.Fatal("presented a revision that is not the pushed tip")
	}
	p, err := x.f.Present("claude", id, e, tipB)
	if err != nil || p.Revision != tipB || p.Base != polA || p.Policy != polA || p.Station != "code" || p.Epoch != e || p.By != "claude" {
		t.Fatalf("present: %+v %v", p, err)
	}
	s := x.state()
	got, ok := s.PresentedRevision(id)
	if !ok || got != p || s.Items[id].Lease != nil {
		t.Fatalf("presented revision: %+v %v lease %+v", got, ok, s.Items[id].Lease)
	}
	if _, ok := s.PresentedRevision(x.ids[1]); ok {
		t.Fatal("an unpresented story has a presented revision")
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != OpPresent || last.Epoch != e || last.Sequence != p.Seq {
		t.Fatalf("present event: %+v", last)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil || !strings.Contains(err.Error(), "waits for its gates") {
		t.Fatalf("claimed a presented story: %v", err)
	}
	if got := strings.Join(x.ops(id), ","); got != "story.new,story.confirm,item.place,claim,worktree,push,push.confirm,present" {
		t.Fatalf("history: %s", got)
	}
}

func TestDivergedPushIsAFaultRecordedInObserve(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	if err := x.f.Push("claude", id, a.Lease.Epoch, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushDiverged("claude", id, a.Lease.Epoch, tipC, "orphan/"+id+"-1"); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	last := s.Events[len(s.Events)-1]
	if last.Operation != OpFault || !strings.Contains(last.Evidence, `"cause":"diverged"`) || !strings.Contains(last.Evidence, `"mode":"observe"`) ||
		!strings.Contains(last.Evidence, tipC) {
		t.Fatalf("fault: %+v", last)
	}
	if it := s.Items[id]; it.Hold != nil || it.Git.Pending != "" || it.Lease == nil {
		t.Fatalf("observe must not hold: %+v", it)
	}
}

func TestBindRecordsTheFirstSession(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("bob", Claim{Item: id, Interactive: true})
	x.f.Origin = Origin{Host: "nuc", Session: "s1"}
	it, err := x.f.Bind(id, a.Lease.Epoch, "s1")
	if err != nil || it.Lease.Session != "s1" {
		t.Fatalf("bind: %+v %v", it, err)
	}
	before := x.state().Sequence
	if _, err := x.f.Bind(id, a.Lease.Epoch, "s1"); err != nil || x.state().Sequence != before {
		t.Fatalf("rebinding the same session wrote: %v", err)
	}
	if _, err := x.f.Bind(id, a.Lease.Epoch, "s2"); !errors.Is(err, ErrBoundSession) {
		t.Fatalf("a second session bound: %v", err)
	}
	s := x.state()
	if b := s.BoundStory("s1"); b == nil || b.ID != id {
		t.Fatalf("bound story: %+v", b)
	}
	if s.BoundStory("s2") != nil || s.BoundStory("") != nil {
		t.Fatal("unbound sessions have no story")
	}
	// Only the bound session's hook renews an interactive lease.
	x.clock = x.clock.Add(120 * time.Second)
	if _, err := x.f.RenewBound(id, a.Lease.Epoch, "s2"); err == nil {
		t.Fatal("another session renewed")
	}
	r, err := x.f.RenewBound(id, a.Lease.Epoch, "s1")
	if err != nil || r.Lease.Until != x.clock.UnixMilli()+LeaseSeconds*1000 {
		t.Fatalf("hook renewal: %+v %v", r, err)
	}
	b, _ := x.f.Claim("claude", Claim{Item: x.ids[1]})
	if _, err := x.f.RenewBound(x.ids[1], b.Lease.Epoch, "s1"); err == nil {
		t.Fatal("a hook renewed a driver's lease")
	}
	x.clock = x.clock.Add(LeaseSeconds * time.Second)
	if _, err := x.f.Bind(id, a.Lease.Epoch, "s1"); !errors.Is(err, ErrFenced) {
		t.Fatalf("bound an expired lease: %v", err)
	}
}

// Store integrity (SPEC 9.4): item fields and authority are bound to the
// chain, so a rewritten snapshot is refused, not only a rewritten event.
func TestRewrittenSnapshotIsRefused(t *testing.T) {
	x := newLeaseFixture(t)
	path := filepath.Join(x.f.Dir, "state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	integrity := x.state().Integrity
	for name, change := range map[string][2]string{
		"item field": {`"title":"one"`, `"title":"uno"`},
		"authority":  {`"Roles":["developer"]`, `"Roles":["developer","owner"]`},
		"policy":     {`"Revision":"` + polA, `"Revision":"` + tipB},
		"digest":     {`"Integrity":"sha256:`, `"Integrity":"sha256:0`},
		"stripped":   {`"Integrity":"`, `"Ignored":"`},
	} {
		tampered := strings.Replace(string(data), change[0], change[1], 1)
		if tampered == string(data) {
			t.Fatalf("%s: fixture lacks %s", name, change[0])
		}
		if name == "stripped" {
			tampered = strings.Replace(string(data), `,"Integrity":"`+integrity+`"`, "", 1)
		}
		if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(x.f.Dir); err == nil || !strings.Contains(err.Error(), "tampering") {
			t.Fatalf("%s: accepted a rewritten snapshot: %v", name, err)
		}
		if _, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "after " + name}); err == nil {
			t.Fatalf("%s: wrote over a rewritten snapshot", name)
		}
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(x.f.Dir); err != nil {
		t.Fatalf("the original no longer opens: %v", err)
	}
}

// A ledger written before integrity existed is read as it is and sealed by
// its next write, which records store.seal once.
func TestPreIntegrityLedgerIsSealedOnWrite(t *testing.T) {
	x := newLeaseFixture(t)
	path := filepath.Join(x.f.Dir, "state.json")
	s := x.state()
	var kept []Event
	for _, e := range s.Events {
		if e.Operation != OpSeal {
			kept = append(kept, e)
		}
	}
	s.Events, s.Integrity = nil, ""
	for _, e := range kept {
		e.Prev, e.Hash = "", ""
		s.append(e)
	}
	b, err := jsonMarshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(x.f.Dir); err != nil {
		t.Fatalf("a pre-integrity ledger must stay readable: %v", err)
	}
	if _, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "three"}); err != nil {
		t.Fatal(err)
	}
	after := x.state()
	seals := 0
	for _, e := range after.Events {
		if e.Operation == OpSeal {
			seals++
		}
	}
	if seals != 1 || after.Integrity == "" {
		t.Fatalf("seal: %d events, digest %q", seals, after.Integrity)
	}
}

// The hub clock is read under the store lock (rework item 4): a renewal,
// push, bind or presentation queued behind another writer while its lease
// runs out is fenced, not granted at the time it asked.
func TestLeaseClockIsReadUnderTheLock(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	var clock, calls atomic.Int64
	clock.Store(x.clock.UnixMilli())
	x.f.Clock = func() time.Time { calls.Add(1); return time.UnixMilli(clock.Load()) }
	for _, op := range []struct {
		name string
		run  func() error
	}{
		{"renew", func() error { _, err := x.f.Renew("claude", id, e); return err }},
		{"bind", func() error { _, err := x.f.Bind(id, e, "late-session"); return err }},
		{"push", func() error { return x.f.Push("claude", id, e, "", tipB) }},
		{"present", func() error { _, err := x.f.Present("claude", id, e, tipB); return err }},
	} {
		clock.Store(x.clock.UnixMilli())
		holding, release := make(chan struct{}), make(chan struct{})
		go x.f.locked(false, func() error { close(holding); <-release; return nil })
		<-holding
		before := calls.Load()
		result := make(chan error, 1)
		go func() { result <- op.run() }()
		// Give a clock read made before the lock every chance to happen.
		for deadline := time.Now().Add(300 * time.Millisecond); calls.Load() == before && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
		clock.Store(a.Lease.Until + 1)
		close(release)
		if err := <-result; !errors.Is(err, ErrFenced) {
			t.Fatalf("%s queued past the lease's expiry: %v", op.name, err)
		}
	}
}

// Rework item 8: a station with no agent is the driver's even when it names
// a role; satelle open is a person's act; a station that declares no
// worktree gets no story branch, push or presentation.
func TestDriverNonWritingAndAgentInteractiveStations(t *testing.T) {
	var f *Factory
	apply := func(start string) string {
		t.Helper()
		f = ownedLedger(t)
		if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"planner", "reviewer"}}); err != nil {
			t.Fatal(err)
		}
		proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: start,
			Stations: map[string]kernel.Station{
				"plan":   {Role: "planner", Agent: "claude", Next: "review"},
				"review": {Role: "reviewer", Next: "done"},
				"done":   {Terminal: true},
			}}}}
		proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
		if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
			t.Fatal(err)
		}
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: start})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	plan := apply("plan")
	if _, err := f.Claim("claude", Claim{Item: plan, Interactive: true}); err == nil || !strings.Contains(err.Error(), "operator's act") {
		t.Fatalf("an agent opened an interactive session: %v", err)
	}
	a, err := f.Claim("claude", Claim{Item: plan})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	if err := f.RecordWorktree("claude", plan, e, "story/"+plan, polA); err == nil || !strings.Contains(err.Error(), "declares no worktree") {
		t.Fatalf("a non-writing station prepared a tree: %v", err)
	}
	if err := f.Push("claude", plan, e, "", tipB); err == nil || !strings.Contains(err.Error(), "declares no worktree") {
		t.Fatalf("a non-writing station pushed: %v", err)
	}
	if _, err := f.Present("claude", plan, e, tipB); err == nil || !strings.Contains(err.Error(), "declares no worktree") {
		t.Fatalf("a non-writing station presented a tree: %v", err)
	}
	review := apply("review")
	for _, c := range []struct {
		actor string
		claim Claim
	}{{"bob", Claim{Item: review, Interactive: true}}, {"claude", Claim{Item: review}}} {
		if _, err := f.Claim(c.actor, c.claim); err == nil || !strings.Contains(err.Error(), "driver performs it") {
			t.Fatalf("%s claimed a role-only station: %v", c.actor, err)
		}
	}
}

// Rework item 6: a tree presentation needs the base its branch started
// from; a worktree without one is not recorded.
func TestPresentationNeedsABase(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, ""); err == nil || !strings.Contains(err.Error(), "no base") {
		t.Fatalf("recorded a worktree without a base: %v", err)
	}
	if err := x.f.Push("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, tipB); err == nil || !strings.Contains(err.Error(), "no recorded base") {
		t.Fatalf("presented without a base: %v", err)
	}
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if p, err := x.f.Present("claude", id, e, tipB); err != nil || p.Base != polA {
		t.Fatalf("present: %+v %v", p, err)
	}
}

// Review round 2: a worktree station's check evidence must be of the exact
// presentation satelle done recorded (revision, base and policy); the
// presentation retires when the gates move the story on.
func TestChecksRecordOnlyThePresentation(t *testing.T) {
	x := &leaseFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Gates: []string{"inside"}, Next: "done"},
			"done": {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	proc.Gates = map[string]kernel.Gate{"inside": {Kind: "check", Builtin: "scope"}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	id := r.ID
	sum, err := x.f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	result := func(revision, base string) []CheckResult {
		return []CheckResult{{Kind: "check", Gate: "inside", Result: "pass", Policy: polA, Revision: revision, Base: base, Output: sum, GateDigest: BlobDigest([]byte("inside"))}}
	}
	if err := x.f.RecordChecks(x.state(), id, result(tipB, polA)); !errors.Is(err, errChanged) {
		t.Fatalf("recorded checks with nothing presented: %v", err)
	}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, tipB); err != nil {
		t.Fatal(err)
	}
	// Review round 3: a new policy revision is refused while the
	// presentation waits for its gates, naming the story, and the refusal
	// changes nothing.
	apply := func() error {
		_, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, tipC, nil })
		return err
	}
	before := x.state()
	if err := apply(); err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "waits for its gates") {
		t.Fatalf("applied a policy over an outstanding presentation: %v", err)
	}
	if after := x.state(); after.Policy.Revision != polA || len(after.Events) != len(before.Events) || !reflect.DeepEqual(after.Items[id], before.Items[id]) {
		t.Fatal("a refused apply changed the ledger")
	}
	for _, wrong := range [][2]string{{polA, polA}, {tipB, tipB}} {
		if err := x.f.RecordChecks(x.state(), id, result(wrong[0], wrong[1])); !errors.Is(err, errChanged) {
			t.Fatalf("recorded checks of revision %s base %s: %v", wrong[0], wrong[1], err)
		}
	}
	if err := x.f.RecordChecks(x.state(), id, result(tipB, polA)); err != nil {
		t.Fatal(err)
	}
	s := x.state()
	if it := s.Items[id]; it.Station != "done" || it.Git.Presented != nil {
		t.Fatalf("after the gates: at %s presented %+v", it.Station, it.Git.Presented)
	}
	if err := apply(); err != nil || x.state().Policy.Revision != tipC {
		t.Fatalf("apply after the advance: %v", err)
	}
}
