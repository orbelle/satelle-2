package factory

import (
	"errors"
	"testing"
	"time"
)

func TestAC3ACommandRecordOnTheLocalLedgerIsFoundAgainWithinItsWindowAndNotAfterIt(t *testing.T) {
	files := commandFiles(t.TempDir())
	at := time.Date(2026, 12, 20, 4, 38, 0, 0, time.UTC)
	r := CommandRequest{Hub: "hub-a", Actor: "worker", Key: "k-1", Committed: Head{Seq: 7, Hash: "h7"}, Reply: []byte(`{"id":"sto_1"}`)}
	if err := files.record(r, at); err != nil {
		t.Fatal(err)
	}
	found, ok, err := files.find("hub-a", CommandRequest{Actor: "worker", Key: "k-1"}, at.Add(CommandWindow-time.Minute), nil)
	if err != nil || !ok || found.Committed != r.Committed || string(found.Reply) != string(r.Reply) {
		t.Fatalf("AC3: the record within its window: %+v %v %v", found, ok, err)
	}
	if _, ok, err := files.find("hub-a", CommandRequest{Actor: "worker", Key: "k-1"}, at.Add(CommandWindow+time.Minute), nil); ok || err != nil {
		t.Fatalf("AC3: the record was found after its window: %v %v", ok, err)
	}
	for _, other := range []CommandRequest{{Actor: "other", Key: "k-1"}, {Actor: "worker", Key: "k-2"}} {
		if _, ok, err := files.find("hub-a", other, at, nil); ok || err != nil {
			t.Fatalf("AC3: another actor's or key's record was found: %+v %v", other, err)
		}
	}
	if _, ok, err := files.find("hub-b", CommandRequest{Actor: "worker", Key: "k-1"}, at, nil); ok || err != nil {
		t.Fatalf("AC3: another hub's record was found: %v", err)
	}
}

func TestAC3ACommitWhoseCommandRecordWasLeftPendingIsReplayedOnRetryAndOneThatNeverCommittedIsNot(t *testing.T) {
	f, err := InitOwned(t.TempDir(), "test", Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	files := commandFiles(f.Dir)
	never := CommandRequest{Hub: s.HubID, Actor: "bob", Key: "never-committed", Committed: Head{Seq: s.Sequence + 1, Hash: "not-in-the-chain"}, Pending: true}
	if err := files.record(never, time.Now()); err != nil {
		t.Fatal(err)
	}
	g := *f
	g.Request = &CommandRequest{Actor: "bob", Key: "never-committed"}
	if _, err := g.NewStory("bob", StoryFile{Title: "after a failed commit"}); err != nil {
		t.Fatalf("AC3: a command whose earlier commit never landed was not committed on retry: %v", err)
	}
	committed, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if committed.Sequence <= s.Sequence || g.Request.Committed.Seq != committed.Sequence || g.Request.Replayed {
		t.Fatalf("AC3: the retry of a never-committed command did not commit once: %+v at %d", g.Request, committed.Sequence)
	}

	crashed := CommandRequest{Hub: committed.HubID, Actor: "bob", Key: "never-committed", Committed: g.Request.Committed, Pending: true}
	if err := files.record(crashed, time.Now()); err != nil {
		t.Fatal(err)
	}
	h := *f
	h.Request = &CommandRequest{Actor: "bob", Key: "never-committed"}
	if _, err := h.NewStory("bob", StoryFile{Title: "after a failed commit"}); !errors.Is(err, ErrReplayed) {
		t.Fatalf("AC3: a command committed before its record was finished was not replayed: %v", err)
	}
	again, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if again.Sequence != committed.Sequence || !h.Request.Replayed || h.Request.Committed != g.Request.Committed || h.Request.Pending {
		t.Fatalf("AC3: the retry committed again or names another event: %+v at %d", h.Request, again.Sequence)
	}
}

func TestAC3ACommitThatFailsLeavesAPendingRecordThatNoRetryTakesAsCommitted(t *testing.T) {
	f, err := InitOwned(t.TempDir(), "test", Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	store := f.ledger()
	stale := Head{Seq: s.Sequence + 5, Hash: "stale"}
	r := CommandRequest{Hub: s.HubID, Actor: "bob", Key: "failed", Committed: Head{Seq: s.Sequence + 1, Hash: "unwritten"}}
	if err := f.commitCommand(store, s.HubID, r, true, stale, nil, s); err == nil {
		t.Fatal("AC3: a commit on a stale head succeeded")
	}
	if _, ok, err := f.committedCommandOn(store, s, r); ok || err != nil {
		t.Fatalf("AC3: a command whose commit failed is taken as committed: %v %v", ok, err)
	}
	if found, ok, err := f.CommittedCommand(r); !ok || err != nil || !found.Pending {
		t.Fatalf("AC3: the failed commit left no pending record for the transaction to settle: %+v %v %v", found, ok, err)
	}
}
