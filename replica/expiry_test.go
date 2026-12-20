package replica

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3AReplicaShowsTheLeaseExpiryTheHubKeepsNotTheLastChainedOne(t *testing.T) {
	f, srv, now := newHub(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "leased", Body: "## Intent\nRenewed in place"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	agent := join(t, f, srv.URL, "agent")
	watcher := join(t, f, srv.URL, "bob")
	claimed, err := agent.Claim("agent", factory.Claim{Item: r.ID})
	check(t, err)
	check(t, watcher.Sync(t.Context(), false))
	chained, err := watcher.Snapshot()
	check(t, err)
	now.Add(int64(100 * time.Second / time.Millisecond))
	renewed, err := agent.Renew("agent", r.ID, claimed.Lease.Epoch)
	check(t, err)
	if renewed.Lease.Until <= chained.Items[r.ID].Lease.Until {
		t.Fatalf("AC3: the renewal answered expiry %d, not past %d", renewed.Lease.Until, chained.Items[r.ID].Lease.Until)
	}
	check(t, watcher.Sync(t.Context(), false))
	for name, s := range map[string]*Store{"the renewing replica": agent, "another replica": watcher} {
		state, err := s.Snapshot()
		check(t, err)
		if state.Sequence != chained.Sequence {
			t.Fatalf("AC3: %s is at event %d after the renewal, not %d", name, state.Sequence, chained.Sequence)
		}
		if got := state.Items[r.ID].Lease.Until; got != renewed.Lease.Until {
			t.Fatalf("AC3: %s shows expiry %d, the hub keeps %d", name, got, renewed.Lease.Until)
		}
	}
	hubState, err := watcher.HubSnapshot(t.Context())
	check(t, err)
	if got := hubState.Items[r.ID].Lease.Until; got != renewed.Lease.Until {
		t.Fatalf("AC3: the hub's snapshot shows expiry %d, the hub keeps %d", got, renewed.Lease.Until)
	}
}

func TestAC3AReplicaFollowingTheHubByLongPollKeepsTheExpiryAnIdleReplyCarries(t *testing.T) {
	f, srv, now := newHub(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "leased", Body: "## Intent\nRenewed while a replica waits"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	agent := join(t, f, srv.URL, "agent")
	watcher := join(t, f, srv.URL, "bob")
	watcher.Poll = time.Second
	claimed, err := agent.Claim("agent", factory.Claim{Item: r.ID})
	check(t, err)
	check(t, watcher.Sync(t.Context(), false))
	chained, err := watcher.Snapshot()
	check(t, err)
	now.Add(int64(100 * time.Second / time.Millisecond))
	renewed, err := agent.Renew("agent", r.ID, claimed.Lease.Epoch)
	check(t, err)
	moved, err := watcher.await(t.Context())
	check(t, err)
	if moved {
		t.Fatal("AC3: the renewal moved the head the replica follows")
	}
	state, err := watcher.Snapshot()
	check(t, err)
	if state.Sequence != chained.Sequence {
		t.Fatalf("AC3: the replica is at event %d after the renewal, not %d", state.Sequence, chained.Sequence)
	}
	if got := state.Items[r.ID].Lease.Until; got != renewed.Lease.Until {
		t.Fatalf("AC3: after an idle long poll the replica shows expiry %d, the hub keeps %d", got, renewed.Lease.Until)
	}
}
