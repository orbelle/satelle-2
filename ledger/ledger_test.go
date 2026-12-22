package ledger

import (
	"strings"
	"testing"
)

func chain(n int) []Event {
	var events []Event
	for i := range n {
		events = Append(events, Event{Actor: "bob", ActorKind: KindPerson, Host: "nuc", Session: "s1",
			Operation: "story.new", Subject: "sto_0000000" + string(rune('0'+i)), Evidence: "e"})
	}
	return events
}

func TestAppendBuildsAVerifiableChain(t *testing.T) {
	events := chain(3)
	if err := Verify(events); err != nil {
		t.Fatal(err)
	}
	if events[0].Prev != "" || events[1].Prev != events[0].Hash || events[2].Prev != events[1].Hash {
		t.Fatalf("links: %+v", events)
	}
	if seq, head := Head(events); seq != 3 || head != events[2].Hash || !strings.HasPrefix(head, "sha256:") {
		t.Fatalf("head %d %s", seq, head)
	}
}

func TestVerifyDetectsTampering(t *testing.T) {
	cases := map[string]func([]Event){
		"content":    func(e []Event) { e[1].Evidence = "changed" },
		"actor kind": func(e []Event) { e[1].ActorKind = "robot" },
		"host":       func(e []Event) { e[0].Host = "elsewhere" },
		"link":       func(e []Event) { e[2].Prev = "sha256:00" },
		"sequence":   func(e []Event) { e[2].Sequence = 7 },
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			events := chain(3)
			tamper(events)
			if err := Verify(events); err == nil {
				t.Fatal("accepted a tampered chain")
			}
		})
	}
	events := chain(3)
	if err := Verify(append(events[:1:1], events[2])); err == nil {
		t.Fatal("accepted a removed event")
	}
}

func TestSealChainsLegacyHistory(t *testing.T) {
	legacy := []Event{{Sequence: 1, Actor: "worker", ActorKind: KindAgent, Operation: "submit"},
		{Sequence: 2, Actor: "operator", ActorKind: KindPerson, Operation: "answer"}}
	if err := Verify(legacy); err == nil {
		t.Fatal("unchained history verified")
	}
	Seal(legacy)
	if err := Verify(legacy); err != nil {
		t.Fatal(err)
	}
}

func TestCanonicalIsTheWireForm(t *testing.T) {
	e := Event{Sequence: 9, Prev: "sha256:ab", At: "2026-12-15T00:00:00Z", Actor: "claude", ActorKind: KindAgent,
		Session: "7f3a", Host: "nuc", Operation: "present", Subject: "sto_1a2b3c4d", Epoch: 7, Evidence: "<a&b>"}
	want := `{"seq":9,"prev":"sha256:ab","at":"2026-12-15T00:00:00Z","actor":"claude","actor_kind":"agent",` +
		`"session":"7f3a","host":"nuc","op":"present","item":"sto_1a2b3c4d","station":"","epoch":7,"evidence":"<a&b>"}`
	if got := string(e.Canonical()); got != want {
		t.Fatalf("canonical\n got %s\nwant %s", got, want)
	}
	e.Hash = "ignored"
	if HashOf(e) != HashOf(Event{Sequence: 9, Prev: "sha256:ab", At: "2026-12-15T00:00:00Z", Actor: "claude",
		ActorKind: KindAgent, Session: "7f3a", Host: "nuc", Operation: "present", Subject: "sto_1a2b3c4d", Epoch: 7,
		Evidence: "<a&b>"}) {
		t.Fatal("hash depends on the hash field")
	}
}

func TestPrefixedIDs(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id, err := NewID("sto", func(id string) bool { return seen[id] })
		if err != nil {
			t.Fatal(err)
		}
		if seen[id] {
			t.Fatalf("reused %s", id)
		}
		seen[id] = true
		if err := CheckID("story", id); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"job", "sto_1A2B3C4D", "sto_123", "stor_12345678", "sto-12345678"} {
		if err := CheckID("story", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := CheckID("story", "req_12345678"); err == nil {
		t.Error("accepted a request prefix for a story")
	}
	if _, err := NewID("STO", nil); err == nil {
		t.Error("accepted an invalid prefix")
	}
	if _, err := NewID("sto", func(string) bool { return true }); err == nil {
		t.Error("minted a taken ID")
	}
	hub, err := NewHubID()
	if err != nil || !hubShaped(hub) {
		t.Fatalf("hub id %q %v", hub, err)
	}
}

func hubShaped(hub string) bool { return strings.HasPrefix(hub, "hub_") && len(hub) == 20 }

func TestMismatchNamesTheFirstSequenceThatDoesNotMatchAC7(t *testing.T) {
	events := chain(6)
	if seq, why := Mismatch(events); seq != 0 || why != "" {
		t.Fatalf("AC7: an intact chain mismatches at %d: %s", seq, why)
	}
	altered := append([]Event{}, events...)
	altered[3].Evidence = "altered"
	if seq, why := Mismatch(altered); seq != 4 || why != "hash does not match its content" {
		t.Fatalf("AC7: altered evidence at 4 reported at %d: %s", seq, why)
	}
	relinked := append([]Event{}, events...)
	relinked[2].Prev = "sha256:0"
	if seq, why := Mismatch(relinked); seq != 3 || why != "previous hash does not link" {
		t.Fatalf("AC7: a broken link at 3 reported at %d: %s", seq, why)
	}
	if seq, _ := Mismatch(append(append([]Event{}, events[:2]...), events[3:]...)); seq != 3 {
		t.Fatalf("AC7: a missing event reported at %d", seq)
	}
	if events[0].EvidenceDigest() != "sha256:"+"3f79bb7b435b05321651daefd374cdc681dc06faa65e374e38337b88ca046dea" {
		t.Fatalf("AC5: evidence digest %s", events[0].EvidenceDigest())
	}
}

func TestAC5ContinueTakesOnlyWhatFollowsAnEvent(t *testing.T) {
	events := chain(5)
	if err := Continue(2, events[1].Hash, events[2:]); err != nil {
		t.Fatal(err)
	}
	if Continue(2, events[0].Hash, events[2:]) == nil || Continue(1, events[1].Hash, events[2:]) == nil || Continue(0, "", events[2:]) == nil {
		t.Fatal("AC5: took events that do not follow")
	}
}
