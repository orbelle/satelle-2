package ledger

import (
	"regexp"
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

func TestAChangedOrRemovedEventIsFoundInTheLedger(t *testing.T) {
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

func TestANewIDHasItsPrefixAndIsNeverATakenOne(t *testing.T) {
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
		if !regexp.MustCompile(`^sto_[0-9a-f]{8}$`).MatchString(id) {
			t.Fatalf("minted %q", id)
		}
	}
	if _, err := NewID("STO", nil); err == nil {
		t.Error("accepted an invalid prefix")
	}
	if _, err := NewID("sto", func(string) bool { return true }); err == nil {
		t.Error("minted a taken ID")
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
