package factory

import (
	"bytes"
	"encoding/json"
	"testing"
)

type writeSizes struct {
	bytes.Buffer
	largest int
}

func (w *writeSizes) Write(p []byte) (int, error) {
	w.largest = max(w.largest, len(p))
	return w.Buffer.Write(p)
}

func streamedState(t *testing.T, s *State) *writeSizes {
	t.Helper()
	var w writeSizes
	if err := s.WriteJSON(&w); err != nil {
		t.Fatal(err)
	}
	return &w
}

func TestAC1AStreamedStateIsTheBytesItsMarshalWritesWrittenAMemberAtATime(t *testing.T) {
	f, _ := appliedLedger(t)
	for i := range 20 {
		if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "streamed <&> story", Body: "## Intent\nbody " + string(rune('a'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	s := mustState(t, f)
	want, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	got := streamedState(t, s)
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("AC1: the streamed state differs from its marshal:\n%.400s\nwant\n%.400s", got.Bytes(), want)
	}
	items, err := json.Marshal(s.Items)
	if err != nil {
		t.Fatal(err)
	}
	if got.largest >= len(items)/4 {
		t.Fatalf("AC1: one write carried %d bytes of a state whose items are %d bytes: the state is not written a member at a time", got.largest, len(items))
	}
	var back State
	if err := json.Unmarshal(got.Bytes(), &back); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReplica(&back); err != nil {
		t.Fatalf("AC1: the streamed state does not verify: %v", err)
	}
}

func TestAC1AStreamedStateKeepsTheMembersANewerBuildWroteWhereTheyWere(t *testing.T) {
	f, id := appliedLedger(t)
	writeAsNewerBuild(t, f.Dir, id)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.unknown) == 0 {
		t.Fatal("the newer build's members were not read as unknown")
	}
	want, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if got := streamedState(t, s); !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("AC1: the streamed state differs from its marshal:\n%s\nwant\n%s", got.Bytes(), want)
	}
	for _, kept := range []string{newerTop, newerItem, newerPolicy, newerEvent} {
		if !bytes.Contains(want, []byte(kept)) {
			t.Fatalf("AC1: the marshal dropped %s", kept)
		}
	}
}
