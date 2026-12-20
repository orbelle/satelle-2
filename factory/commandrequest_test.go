package factory

import (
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
	found, ok, err := files.find("hub-a", CommandRequest{Actor: "worker", Key: "k-1"}, at.Add(CommandWindow-time.Minute))
	if err != nil || !ok || found.Committed != r.Committed || string(found.Reply) != string(r.Reply) {
		t.Fatalf("AC3: the record within its window: %+v %v %v", found, ok, err)
	}
	if _, ok, err := files.find("hub-a", CommandRequest{Actor: "worker", Key: "k-1"}, at.Add(CommandWindow+time.Minute)); ok || err != nil {
		t.Fatalf("AC3: the record was found after its window: %v %v", ok, err)
	}
	for _, other := range []CommandRequest{{Actor: "other", Key: "k-1"}, {Actor: "worker", Key: "k-2"}} {
		if _, ok, err := files.find("hub-a", other, at); ok || err != nil {
			t.Fatalf("AC3: another actor's or key's record was found: %+v %v", other, err)
		}
	}
	if _, ok, err := files.find("hub-b", CommandRequest{Actor: "worker", Key: "k-1"}, at); ok || err != nil {
		t.Fatalf("AC3: another hub's record was found: %v", err)
	}
}
