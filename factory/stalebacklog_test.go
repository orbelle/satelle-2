package factory

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

type staleFixture struct {
	t     *testing.T
	f     *Factory
	clock time.Time
}

func newStaleFixture(t *testing.T, staleAfter string) *staleFixture {
	t.Helper()
	return newStaleFixtureOwnerMode(t, staleAfter, "decision")
}

func newStaleFixtureOwnerMode(t *testing.T, staleAfter, mode string) *staleFixture {
	t.Helper()
	x := &staleFixture{t: t, f: ownedLedger(t), clock: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	x.f.Clock = func() time.Time { return x.clock }
	x.f.EventClock = x.f.Clock
	if err := x.f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer", "intake"}}); err != nil {
		t.Fatal(err)
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done", Scope: kernel.Scope{Write: []string{"src/**"}}},
			"done": {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	if staleAfter != "" {
		proc.Flow = &kernel.FlowSettings{StaleAfter: staleAfter}
	}
	proc.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"owner-" + mode: {Mode: mode, Role: OwnerRole, Version: 1}}
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, polA, nil }); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *staleFixture) day(d int) {
	x.clock = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).AddDate(0, 0, d)
}

func (x *staleFixture) state() *State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func (x *staleFixture) unconfirmed(title string) string {
	x.t.Helper()
	r, err := x.f.NewStory("claude", StoryFile{Title: title})
	if err != nil || !r.Item.AwaitsConfirmation() {
		x.t.Fatalf("raise %s: %v %+v", title, err, r.Item)
	}
	return r.ID
}

func (x *staleFixture) queued(title string) string {
	x.t.Helper()
	r, err := raiseConfirmed(x.f, "bob", StoryFile{Title: title})
	if err != nil || r.Item.Station != "code" {
		x.t.Fatalf("raise %s: %v %+v", title, err, r.Item)
	}
	return r.ID
}

func (x *staleFixture) staleIDs() []string {
	var out []string
	for _, it := range x.state().StaleUnstarted(x.clock) {
		out = append(out, it.ID)
	}
	slices.Sort(out)
	return out
}

func (x *staleFixture) answer(id, choice string) StaleSettled {
	x.t.Helper()
	act := x.state().Items[id].Andon.ActFor(choice)
	if len(act) < 6 || act[0] != "story" || act[1] != "stale" || act[2] != choice || act[3] != "--why" {
		x.t.Fatalf("act %q", act)
	}
	if _, err := PersonAct(act); err != nil {
		x.t.Fatalf("the act is not a person's act: %v", err)
	}
	if err := x.f.AnswerAct("bob", id, choice); err != nil {
		x.t.Fatal(err)
	}
	out, err := x.f.SettleStale("bob", StaleSettle{Answer: act[2], Why: act[4], IDs: act[5:]})
	if err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.f.RecordAct("bob", id, ActOutcome{Output: strings.Join(out.Settled, ", ")}); err != nil {
		x.t.Fatal(err)
	}
	return out
}

func sameIDs(got []string, want ...string) bool {
	got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
	return slices.Equal(got, want)
}

func TestAC1AStoryUnconfirmedOrQueuedPastStaleAfterIsListedWithItsAge(t *testing.T) {
	x := newStaleFixture(t, "7d")
	waiting, queued := x.unconfirmed("waiting"), x.queued("queued")
	x.day(3)
	fresh := x.queued("fresh")
	leased := x.queued("leased")
	if _, err := x.f.Claim("claude", Claim{Item: leased}); err != nil {
		t.Fatal(err)
	}
	x.day(7)
	if got := x.staleIDs(); len(got) != 0 {
		t.Fatalf("AC1: nothing is older than 7d yet: %v", got)
	}
	x.day(8)
	stale := x.state().StaleUnstarted(x.clock)
	want := map[string]string{waiting: WhereUnconfirmed, queued: WhereQueued}
	if len(stale) != len(want) {
		t.Fatalf("AC1: stale %+v, want %v", stale, want)
	}
	for _, it := range stale {
		if want[it.ID] != it.Where || it.Age != "8d0h" || it.Since != "2026-12-01T09:00:00Z" || it.Recovery == "" {
			t.Fatalf("AC1: %+v", it)
		}
		if it.ID == fresh || it.ID == leased {
			t.Fatalf("AC1: %s is not stale or is started", it.ID)
		}
	}
}

func TestAC1KeepingAStoryStartsItsStaleAgeAgain(t *testing.T) {
	x := newStaleFixture(t, "7d")
	id := x.queued("kept")
	x.day(8)
	if _, err := x.f.SettleStale("bob", StaleSettle{Answer: StaleKeep, IDs: []string{id}, Why: "still wanted"}); err != nil {
		t.Fatal(err)
	}
	if got := x.staleIDs(); len(got) != 0 {
		t.Fatalf("AC1: a kept story is listed again at once: %v", got)
	}
	x.day(16)
	if got := x.staleIDs(); !slices.Equal(got, []string{id}) {
		t.Fatalf("AC1: the kept story is stale again 8d after keeping: %v", got)
	}
}

func TestAC2TheDriverRaisesOneRequestWhoseOneActKeepsEveryStoryListed(t *testing.T) {
	x := newStaleFixture(t, "7d")
	a, b := x.unconfirmed("a"), x.queued("b")
	x.day(8)
	req, wrote, err := x.f.RaiseStaleBacklog("satelle")
	if err != nil || !wrote || req == "" {
		t.Fatalf("AC2: raise: %q %v %v", req, wrote, err)
	}
	again, wrote, err := x.f.RaiseStaleBacklog("satelle")
	if err != nil || wrote || again != req {
		t.Fatalf("AC2: one request at a time: %q %v %v", again, wrote, err)
	}
	r := x.state().Items[req]
	if !strings.HasPrefix(r.Andon.Question, "2 stories waited unstarted past the factory's stale age 7d") || r.Andon.Role != OwnerRole || r.Andon.Kind != "decision" || r.Andon.Status != "forwarded" || len(r.Andon.Options) != 2 {
		t.Fatalf("AC2: request %+v", r.Andon)
	}
	for _, choice := range []string{StaleKeep, StaleArchive} {
		act := r.Andon.ActFor(choice)
		if !slices.Contains(act, a) || !slices.Contains(act, b) {
			t.Fatalf("AC2: %s act %q names every story listed", choice, act)
		}
	}
	for _, id := range []string{a, b} {
		if !strings.Contains(strings.Join(r.Andon.Evidence, "\n"), id) {
			t.Fatalf("AC2: evidence %q lists %s", r.Andon.Evidence, id)
		}
	}
	for _, it := range x.state().StaleUnstarted(x.clock) {
		if it.Recovery != "satelle answer "+req+" keep|archive" {
			t.Fatalf("AC2: attention names the request: %+v", it)
		}
	}
	out := x.answer(req, StaleKeep)
	s := x.state()
	if !sameIDs(out.Settled, a, b) || !s.Items[req].Done || s.Items[req].Andon.Status != "answered" {
		t.Fatalf("AC2: keep: %+v %+v", out, s.Items[req].Andon)
	}
	for _, id := range []string{a, b} {
		if s.Items[id].Finished() != "" {
			t.Fatalf("AC2: kept %s is %s", id, s.Items[id].Finished())
		}
	}
	if got := x.staleIDs(); len(got) != 0 {
		t.Fatalf("AC2: kept stories are listed: %v", got)
	}
	if _, wrote, err := x.f.RaiseStaleBacklog("satelle"); wrote || err != nil {
		t.Fatalf("AC2: nothing stale, nothing raised: %v %v", wrote, err)
	}
}

func TestAC2OneActArchivesEveryStoryListed(t *testing.T) {
	x := newStaleFixture(t, "7d")
	a, b := x.unconfirmed("a"), x.queued("b")
	x.day(8)
	req, _, err := x.f.RaiseStaleBacklog("satelle")
	if err != nil {
		t.Fatal(err)
	}
	x.day(9)
	started := x.queued("started later")
	out := x.answer(req, StaleArchive)
	s := x.state()
	if !sameIDs(out.Settled, a, b) || slices.Contains(out.Settled, started) {
		t.Fatalf("AC2: archive: %+v", out)
	}
	for _, id := range []string{a, b} {
		if s.Items[id].Finished() != "cancelled" {
			t.Fatalf("AC2: archived %s is %q", id, s.Items[id].Finished())
		}
	}
	if s.Items[started].Finished() != "" {
		t.Fatalf("AC2: a story the request did not list is archived")
	}
}

func TestAC2OnlyThePersonWithRoleOwnerKeepsOrArchives(t *testing.T) {
	x := newStaleFixture(t, "7d")
	id := x.queued("q")
	x.day(8)
	if _, err := x.f.SettleStale("claude", StaleSettle{Answer: StaleArchive, IDs: []string{id}, Why: "agent"}); err == nil {
		t.Fatal("AC2: an agent archived a story")
	}
	if _, _, err := x.f.RaiseStaleBacklog("claude"); err == nil {
		t.Fatal("AC2: an agent raised the driver's request")
	}
	if _, err := x.f.SettleStale("bob", StaleSettle{Answer: "drop", IDs: []string{id}, Why: "x"}); err == nil {
		t.Fatal("AC2: an answer other than keep or archive was taken")
	}
}

func TestAC3WithoutStaleAfterNothingIsListedOrRaised(t *testing.T) {
	x := newStaleFixture(t, "")
	x.unconfirmed("a")
	x.queued("b")
	x.day(400)
	if got := x.state().StaleUnstarted(x.clock); got != nil {
		t.Fatalf("AC3: %+v", got)
	}
	if id, wrote, err := x.f.RaiseStaleBacklog("satelle"); id != "" || wrote || err != nil {
		t.Fatalf("AC3: %q %v %v", id, wrote, err)
	}
}

func TestAC2WithoutAnOwnerDecisionPolicyNoRequestIsRaisedThatAnyAnswerCouldClose(t *testing.T) {
	x := newStaleFixtureOwnerMode(t, "7d", FactoryStoppedPerson)
	x.queued("q")
	x.day(8)
	from := x.state().Sequence
	id, wrote, err := x.f.RaiseStaleBacklog("satelle")
	if err == nil || !strings.Contains(err.Error(), "mode decision for role owner") || id != "" || wrote {
		t.Fatalf("AC2: a person-mode owner policy took the keep or archive decision: %q %v %v", id, wrote, err)
	}
	s := x.state()
	if s.Sequence != from || s.OpenStaleRequest() != "" {
		t.Fatalf("AC2: a refused raise recorded a request: sequence %d to %d", from, s.Sequence)
	}
	if got := x.staleIDs(); len(got) != 1 {
		t.Fatalf("AC2: the story is still listed for the owner: %v", got)
	}
}
