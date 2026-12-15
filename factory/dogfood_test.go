package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// A person re-granted without an OS user keeps the mapping they had (S07).
func TestAddPrincipalKeepsTheOSUser(t *testing.T) {
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator"}, OSUser: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator", "intake"}}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if got := s.Authority["alice"]; got.OSUser != "alice" || len(got.Roles) != 2 {
		t.Fatalf("regrant lost the OS user or roles: %+v", got)
	}
	// An explicit one still replaces it.
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator"}, OSUser: "al"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.Snapshot(); s.Authority["alice"].OSUser != "al" {
		t.Fatalf("explicit OS user ignored: %+v", s.Authority["alice"])
	}
	// The owner re-adding themself keeps theirs too.
	before, _ := f.Snapshot()
	if err := f.AddPrincipal("bob", "bob", kernel.Principal{Person: true, Roles: []string{"owner", "operator", "intake"}}); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.Snapshot(); s.Authority["bob"].OSUser != before.Authority["bob"].OSUser {
		t.Fatalf("owner lost the mapping: %+v", s.Authority["bob"])
	}
}

func TestAcceptAdvisoryRecordsWhoAndWhy(t *testing.T) {
	f := ownedLedger(t)
	key := "no-andon@.satelle/requests.toml:policies"
	if err := f.AcceptAdvisory("bob", key, " "); err == nil {
		t.Fatal("accepted without a reason")
	}
	if err := f.AcceptAdvisory("bob", "nonsense", "why"); err == nil {
		t.Fatal("accepted a malformed key")
	}
	if err := f.AddPrincipal("bob", "agent:claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AcceptAdvisory("agent:claude", key, "because"); err == nil {
		t.Fatal("an agent accepted an advisory")
	}
	if err := f.AcceptAdvisory("bob", key, "no agent asks yet"); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if a := s.Accepted[key]; a.By != "bob" || a.Why != "no agent asks yet" || !s.IsAccepted(key) || s.IsAccepted("other@x:y") {
		t.Fatalf("accepted: %+v", s.Accepted)
	}
	if last := s.Events[len(s.Events)-1]; last.Operation != "advisory.accept" || last.Subject != key || !strings.Contains(last.Evidence, "no agent asks yet") {
		t.Fatalf("event: %+v", last)
	}
}

func TestWithDoneLeavesMultilineValuesAlone(t *testing.T) {
	in := "+++\ntitle = \"\"\"\nstate = \"sneaky\"\nmore\"\"\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nM.\n"
	got, err := WithDone([]byte(in), "abc1234")
	if err != nil {
		t.Fatal(err)
	}
	st, err := ParseStory(got)
	if err != nil || st.State != "done" || !strings.Contains(st.Title, "sneaky") || strings.Count(string(got), "state =") != 2 {
		t.Fatalf("%+v %v\n%s", st, err, got)
	}
}

func TestWithDoneWritesStateAndRevision(t *testing.T) {
	in := "+++\nid = \"sto_0a1b2c3d\"\ntitle = \"x (in progress)\"\norigin = \"bootstrap\"\n+++\n\n## Intent\nstate = \"kept\"\n"
	got, err := WithDone([]byte(in), "abc1234")
	if err != nil {
		t.Fatal(err)
	}
	want := "+++\nid = \"sto_0a1b2c3d\"\ntitle = \"x (in progress)\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"abc1234\"\n+++\n\n## Intent\nstate = \"kept\"\n"
	if string(got) != want {
		t.Fatalf("got %q", got)
	}
	// Existing keys are replaced in place, and doing it twice is a no-op.
	again, err := WithDone(got, "def5678")
	if err != nil || !strings.Contains(string(again), "revision = \"def5678\"") || strings.Count(string(again), "revision") != 1 || strings.Count(string(again), "state = ") != 2 {
		t.Fatalf("replace: %q %v", again, err)
	}
	for _, bad := range []string{"no front matter\n", "+++\ntitle = \"x\"\n"} {
		if _, err := WithDone([]byte(bad), "abc1234"); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := WithDone([]byte(in), "HEAD"); err == nil {
		t.Fatal("accepted a non-hex revision")
	}
}
