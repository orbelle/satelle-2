package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func openStoryToSupersede(t *testing.T, f *factory.Factory) string {
	t.Helper()
	a := raiseAs(t, f, "bob", "The story to replace", "")
	if _, err := f.ConfirmStory("bob", a); err != nil {
		t.Fatal(err)
	}
	return a
}

func ledgerEvents(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Events
}

func TestSupersedeCancelAC1RaisingWithSupersedingCancelsTheOpenStoryInTheSameCommit(t *testing.T) {
	f := confirmingRepo(t)
	a := openStoryToSupersede(t, f)
	before := len(ledgerEvents(t, f))
	b, _ := raiseFile(t, f, "orch", "replacement", "--superseding", a)
	it := itemOf(t, f, a)
	if !it.Cancelled || it.Finished() == "" {
		t.Fatalf("AC1: %s is still open after %s superseded it: %+v", a, b, it)
	}
	if replacement := itemOf(t, f, b); replacement == nil || replacement.Finished() != "" {
		t.Fatalf("AC1: the superseding story %s is not open: %+v", b, replacement)
	}
	added := ledgerEvents(t, f)[before:]
	var raisedAt, cancelledAt = -1, -1
	for i, e := range added {
		switch {
		case e.Operation == "story.new" && e.Subject == b:
			raisedAt = i
		case e.Operation == factory.OpStoryCancel && e.Subject == a:
			cancelledAt = i
			if !strings.Contains(e.Evidence, `"superseded_by":"`+b+`"`) {
				t.Errorf("AC1: story.cancel of %s does not name %s: %s", a, b, e.Evidence)
			}
		case e.Subject != a && e.Subject != b:
			t.Errorf("AC1: an unrelated event %s on %s was committed with the superseding raise", e.Operation, e.Subject)
		}
	}
	if raisedAt < 0 || cancelledAt < 0 {
		t.Fatalf("AC1: one story new did not commit both the raise of %s (%d) and the cancel of %s (%d): %+v", b, raisedAt, a, cancelledAt, added)
	}
	if n := len(eventsNamed(t, f, factory.OpStoryCancel, a)); n != 1 {
		t.Fatalf("AC1: %s has %d story.cancel events, want 1", a, n)
	}
}

func TestSupersedeCancelAC1AFinishedStoryIsNotSuperseded(t *testing.T) {
	f := confirmingRepo(t)
	a := openStoryToSupersede(t, f)
	raiseFile(t, f, "bob", "first-replacement", "--superseding", a)
	err := storyNewFile(t, f, "bob", "second-replacement", "--superseding", a)
	if err == nil || !strings.Contains(err.Error(), "already cancelled") {
		t.Fatalf("AC1: superseding a cancelled story was not refused: %v", err)
	}
}

func storyNewFile(t *testing.T, f *factory.Factory, actor, name string, args ...string) error {
	t.Helper()
	path := filepath.Join(filepath.Dir(filepath.Dir(f.Dir)), "stories", name+".md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "+++\ntitle = \"" + name + "\"\n+++\n## Description\n" + name + "\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	stderr(t, func() error {
		_, err = stdout(t, func() error {
			return storyCommand(context.Background(), append(append([]string{"new"}, args...), path), globals{dir: f.Dir, actor: actor})
		})
		return err
	})
	return err
}

func TestSupersedeCancelAC2ALiveLeaseRefusesTheSupersedingRaiseAndChangesNothing(t *testing.T) {
	f, _, _ := orchestratedRepo(t)
	a := openStoryToSupersede(t, f)
	leased, err := f.Claim("dev", factory.Claim{Item: a})
	if err != nil || leased.Lease == nil {
		t.Fatalf("claim %s: %v", a, err)
	}
	before := ledgerEvents(t, f)
	err = storyNewFile(t, f, "bob", "replacement", "--superseding", a)
	if err == nil {
		t.Fatalf("AC2: superseding %s under a live lease was not refused", a)
	}
	for _, want := range []string{a, "live lease", "dev", "epoch"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC2: the refusal does not name the lease (%q missing): %v", want, err)
		}
	}
	after := ledgerEvents(t, f)
	if len(after) != len(before) {
		t.Fatalf("AC2: the refused raise changed the ledger: %d events before, %d after: %+v", len(before), len(after), after[len(before):])
	}
	it := itemOf(t, f, a)
	if it.Cancelled || it.Lease == nil || it.Lease.Epoch != leased.Lease.Epoch {
		t.Fatalf("AC2: %s changed: %+v", a, it)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for id, other := range s.Items {
		if other.Fields["title"] == "replacement" {
			t.Fatalf("AC2: the refused superseding story was raised as %s", id)
		}
	}
}

func TestSupersedeCancelAC3ShowNamesTheSupersedingStory(t *testing.T) {
	f := confirmingRepo(t)
	a := openStoryToSupersede(t, f)
	b, _ := raiseFile(t, f, "bob", "replacement", "--superseding", a)
	if got, ok := showJSONField(t, f.Dir, a, "superseded_by"); !ok || got != b {
		t.Fatalf("AC3: show --json %s superseded_by = %v (present %v), want %s", a, got, ok, b)
	}
	human, err := stdout(t, func() error { return showCommand([]string{a}, globals{dir: f.Dir}) })
	if err != nil || !strings.Contains(human, "superseded by: "+b) {
		t.Fatalf("AC3: show %s does not name %s: %v\n%s", a, b, err, human)
	}
	if got, _ := showJSONField(t, f.Dir, b, "superseded_by"); got != nil {
		t.Fatalf("AC3: the superseding story %s is itself shown superseded by %v", b, got)
	}
}

func TestSupersedeCancelAC1AnIntakeAgentOrALeasedSessionCannotCancelBySuperseding(t *testing.T) {
	f := confirmingRepo(t)
	a := openStoryToSupersede(t, f)
	before := len(ledgerEvents(t, f))
	if err := storyNewFile(t, f, "scout", "by-scout", "--superseding", a); err == nil || !strings.Contains(err.Error(), "cancelling a superseded story") {
		t.Fatalf("AC1: an intake-only agent superseded %s: %v", a, err)
	}
	t.Setenv("SATELLE_ITEM", "sto_00000001")
	if err := storyNewFile(t, f, "bob", "in-session", "--superseding", a); err == nil || !strings.Contains(err.Error(), "SATELLE_ITEM is set") {
		t.Fatalf("AC1: a leased session superseded %s: %v", a, err)
	}
	if after := len(ledgerEvents(t, f)); after != before || itemOf(t, f, a).Cancelled {
		t.Fatalf("AC1: a refused superseding raise changed the ledger (%d events before, %d after)", before, after)
	}
}
