package factory

import "testing"

func TestAC1HeadReadsOnlyTheHeadOfAFileOrSQLiteLedgerAndMovesWithACommit(t *testing.T) {
	sqliteRuntimes(t)
	for _, tc := range []struct {
		name, dir string
		sqlite    bool
	}{
		{"file", t.TempDir(), false},
		{"sqlite", newRuntime(t), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := InitOwned(tc.dir, "app", testOwner)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := f.LedgerStore().(*SQLiteStore); ok != tc.sqlite {
				t.Fatalf("store %T", f.LedgerStore())
			}
			s, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			head, err := f.Head()
			if err != nil || head != HeadOf(s.Events) {
				t.Fatalf("AC1: head %+v %v; want %+v", head, err, HeadOf(s.Events))
			}
			view := View(f)
			loads := view.Loads()
			for range 5 {
				if again, err := f.Head(); err != nil || again != head {
					t.Fatalf("AC1: an unchanged head read as %+v %v", again, err)
				}
			}
			if view.Loads() > loads+1 {
				t.Fatalf("AC1: five probes of an unchanged head loaded the ledger %d times", view.Loads()-loads)
			}
			if _, err := f.Observe(OpWouldRefuse, "sess-1", map[string]any{"rule": "no-lease"}, false); err != nil {
				t.Fatal(err)
			}
			moved, err := f.Head()
			if err != nil || moved.Seq != head.Seq+1 || moved.Hash == head.Hash {
				t.Fatalf("AC1: after a commit the head is %+v %v; was %+v", moved, err, head)
			}
		})
	}
}
