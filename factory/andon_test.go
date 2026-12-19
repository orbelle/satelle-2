package factory

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func requestPolicy() kernel.Process {
	p := process(storyFlow("delivery", "sto"))
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{
		"paid-service":      {Mode: "decision", Role: "operator", Version: 1},
		"rotate-credential": {Mode: "person", Role: "operator", Version: 1},
		"scope-extension":   {Mode: "delegated", Role: "reviewer", Version: 1},
	}
	p.Screening.OpenCap = 2
	p.Screening.Rounds = 2
	p.Screening.Roster = "screener"
	p.Screening.Forward = []string{"price", "authority", "person"}
	return p
}

func decision(question, item string) AskFile {
	return AskFile{Kind: "decision", Policy: "paid-service", Question: question, Why: "spend", Item: item,
		Options: []AndonOption{{ID: "pay", Label: "Pay", Consequence: "USD 40"}, {ID: "stop", Label: "Stop", Consequence: "unmet"}}}
}

func TestAskForwardsAndAnswerClearsTheWait(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(requestPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "needs a price"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.update(func(s *State) error {
		it := s.Items[story.ID]
		s.touch(it.ID)
		it.Epoch = 4
		it.Lease = &Lease{Owner: "bob", Epoch: 4, Until: time.Now().Add(time.Hour).UnixMilli()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Ask("bob", AskFile{Kind: "decision", Policy: "paid-service", Question: "one option?", Options: []AndonOption{{ID: "only"}}}); err == nil {
		t.Fatal("a decision with one option")
	}
	if _, err := f.Ask("mallory", decision("who?", "")); err == nil {
		t.Fatal("undeclared principal asked")
	}
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	leased := decision("Pay for the lookup API?", story.ID)
	leased.Epoch = 9
	before := ledgerBytes(t, f)
	if _, err := f.Ask("bob", leased); !errors.Is(err, ErrFenced) {
		t.Fatalf("wrong epoch: %v", err)
	}
	leased.Epoch = 4
	if _, err := f.Ask("claude", leased); !errors.Is(err, ErrFenced) {
		t.Fatalf("another session's lease: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused ask changed the ledger")
	}
	r, err := f.Ask("bob", leased)
	if err != nil || r.Item.Andon.Status != "forwarded" || !r.Item.Andon.Unscreened || r.Item.Kind != RequestKind {
		t.Fatalf("ask: %+v %v", r.Item, err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	waited := s.Items[story.ID]
	if waited.CheckWait == nil || waited.CheckWait.Gate != "andon" || waited.CheckWait.Cause != r.ID || waited.Lease != nil || waited.Epoch != 5 {
		t.Fatalf("story did not wait with its lease ended: %+v", waited)
	}
	fenced := false
	for _, e := range s.Events {
		if e.Operation == "request.new" && e.Subject == r.ID && strings.Contains(e.Evidence, `"fenced_epoch":4`) {
			fenced = true
		}
	}
	if !fenced {
		t.Fatal("request.new did not record the fenced epoch")
	}
	if _, err := f.Ask("bob", decision("Pay for the lookup API?", story.ID)); err == nil || !strings.Contains(err.Error(), "open request") {
		t.Fatalf("duplicate: %v", err)
	}
	delegated, err := f.Ask("bob", AskFile{Kind: "action", Policy: "scope-extension", Question: "Widen the scope?"})
	if err != nil || !delegated.Item.Done || delegated.Item.Andon.Status != "delegated" {
		t.Fatalf("delegated: %+v %v", delegated.Item, err)
	}
	if s, _ = f.Snapshot(); s.Items[story.ID].CheckWait.Cause != r.ID {
		t.Fatal("a delegated request waited the item")
	}
	if err := f.Answer("claude", r.ID, "pay", ""); err == nil {
		t.Fatal("an agent answered")
	}
	if err := f.Answer("bob", r.ID, "maybe", ""); err == nil || !strings.Contains(err.Error(), "not an option") {
		t.Fatalf("bad option: %v", err)
	}
	if err := f.Answer("bob", delegated.ID, "yes", ""); err == nil || !strings.Contains(err.Error(), "settled") {
		t.Fatalf("answered a delegated request: %v", err)
	}
	person, err := f.Ask("bob", AskFile{Kind: "action", Policy: "rotate-credential", Question: "Rotate the key?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Answer("bob", person.ID, "rotated", ""); err == nil || !strings.Contains(err.Error(), "receipt") {
		t.Fatalf("person action without a receipt: %v", err)
	}
	if err := f.Answer("bob", person.ID, "rotated", "ticket-9"); err != nil {
		t.Fatal(err)
	}
	if err := f.Answer("bob", r.ID, "pay", ""); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Items[story.ID].CheckWait != nil || !s.Items[r.ID].Done || s.Items[r.ID].Andon.Answer != "pay" || s.Items[r.ID].Andon.AnsweredBy != "bob" {
		t.Fatalf("after answer: story %+v request %+v", s.Items[story.ID].CheckWait, s.Items[r.ID].Andon)
	}
	// The cap counts open requests. Two fit; the third is refused. Delegated
	// requests are already settled and do not count.
	if _, err := f.Ask("bob", decision("first extra?", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Ask("bob", decision("second extra?", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Ask("bob", decision("third extra?", "")); err == nil || !strings.Contains(err.Error(), "cap") {
		t.Fatalf("cap: %v", err)
	}
	// The cap is this asker's requests with no item. Another item, and another
	// asker with no item, are not blocked by it.
	if _, err := f.Ask("bob", decision("on the story?", story.ID)); err != nil {
		t.Fatalf("cap is per item: %v", err)
	}
	if err := f.AddPrincipal("bob", "ada", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Ask("ada", decision("ada asks?", "")); err != nil {
		t.Fatalf("cap is per asker when there is no item: %v", err)
	}
	// No live lease: an agent, and a person without the policy's role, cannot
	// link an item. A person who holds the role can.
	plain, err := raiseConfirmed(f, "bob", StoryFile{Title: "unleased"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "cara", kernel.Principal{Person: true, Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	before = ledgerBytes(t, f)
	if _, err := f.Ask("claude", decision("agent links?", plain.ID)); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("agent linked an unleased item: %v", err)
	}
	if _, err := f.Ask("cara", decision("no role?", plain.ID)); err == nil || !strings.Contains(err.Error(), "operator") {
		t.Fatalf("person without the policy role: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused link changed the ledger")
	}
	if _, err := f.Ask("ada", decision("operator links?", plain.ID)); err != nil {
		t.Fatalf("the policy role may link an unleased item: %v", err)
	}
}
