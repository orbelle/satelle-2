package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func grantRequest(act ...string) AskFile {
	return AskFile{Kind: "action", Policy: "rotate-credential", Question: "Add the driver principal?",
		Why: "satelle serve needs a driver principal", Evidence: []string{"hub seed --check: no driver principal"}, Act: act}
}

func TestAC1AskRecordsAPersonsActAndForwardsIt(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(requestPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	act := []string{"principal", "add", "driver", "--kind", "agent", "--roles", "driver"}
	r, err := f.Ask("orc", grantRequest(act...))
	if err != nil {
		t.Fatal(err)
	}
	if a := r.Item.Andon; a.Status != "forwarded" || !slices.Equal(a.Act, act) || len(a.Evidence) != 1 || a.Why == "" {
		t.Fatalf("request %+v", a)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct{ Act []string }
	for _, e := range s.Events {
		if e.Operation == "request.new" && e.Subject == r.ID {
			if err := json.Unmarshal([]byte(e.Evidence), &recorded); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !slices.Equal(recorded.Act, act) {
		t.Fatalf("request.new act %v", recorded.Act)
	}
}

func TestAC1AskRefusesAnActThatIsNotAPersonsSatelleCommand(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(requestPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	tooMuch := grantRequest("principal", "add", "driver", "--kind", "agent", "--roles", "driver")
	tooMuch.Evidence = []string{"1", "2", "3", "4", "5", "6"}
	onDecision := decision("Pay?", "")
	onDecision.Act = []string{"principal", "add", "x", "--kind", "agent", "--roles", "driver"}
	badOption := decision("Pay for it?", "")
	badOption.Options[0].Act = []string{"git", "push"}
	for name, c := range map[string]struct {
		ask  AskFile
		want string
	}{
		"not a satelle command":         {grantRequest("rm", "-rf", "/"), "not a satelle command"},
		"a global flag first":           {grantRequest("-dir", "/tmp", "principal", "add"), "not a satelle command"},
		"satelle named twice":           {grantRequest("satelle", "principal", "add", "x"), "the words after satelle"},
		"an orchestrator's act":         {grantRequest("park", "sto_1", "--why", "x"), "not a person's act"},
		"a superseded cancel":           {grantRequest("story", "cancel", "sto_1", "--why", "x", "--superseded-by", "sto_2"), "not a person's act"},
		"a superseded cancel with =":    {grantRequest("story", "cancel", "sto_1", "--why", "x", "--superseded-by=sto_2"), "not a person's act"},
		"AC1 a landed cancel":           {grantRequest("story", "cancel", "sto_1", "--why", "x", "--landed-at", "abc123"), "not a person's act"},
		"the answer command":            {grantRequest("answer", "req_1", "yes"), "not a satelle command"},
		"more than five evidence lines": {tooMuch, "at most 5 lines"},
		"an act on a decision":          {onDecision, "belong to its options"},
		"an option's act":               {badOption, "option pay"},
	} {
		before := ledgerBytes(t, f)
		if _, err := f.Ask("bob", c.ask); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if ledgerBytes(t, f) != before {
			t.Errorf("%s: a refused ask changed the ledger", name)
		}
	}
}

func TestAC3RecordActLinksTheActsEventsAndAFailureLeavesTheRequestOpen(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(requestPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	act := []string{"principal", "add", "driver", "--kind", "agent", "--roles", "driver"}
	r, err := f.Ask("bob", grantRequest(act...))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Answer("bob", r.ID, Approved, ""); err == nil || !strings.Contains(err.Error(), "satelle tui") {
		t.Fatalf("an act answered without running it: %v", err)
	}
	if err := f.AnswerAct("bob", r.ID, Approved); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RecordAct("bob", r.ID, ActOutcome{Error: "exit status 2: refused"}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[r.ID]; it.Done || it.Andon.Status != "forwarded" || it.Andon.Failure == "" {
		t.Fatalf("a failed act closed the request: %+v", it.Andon)
	}
	if _, err := f.RecordAct("bob", r.ID, ActOutcome{}); err == nil {
		t.Fatal("recorded an act no answer started")
	}
	if err := f.AnswerAct("bob", r.ID, Approved); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{"driver"}}); err != nil {
		t.Fatal(err)
	}
	linked, err := f.RecordAct("bob", r.ID, ActOutcome{Output: "principal driver"})
	if err != nil {
		t.Fatal(err)
	}
	if len(linked) != 1 || linked[0].Op != "principal.add" || linked[0].Subject != "driver" {
		t.Fatalf("linked %+v", linked)
	}
	s, _ = f.Snapshot()
	if it := s.Items[r.ID]; !it.Done || it.Andon.Status != "answered" || !strings.Contains(it.Andon.Receipt, "principal.add driver") {
		t.Fatalf("request %+v", it.Andon)
	}
	var ops []string
	for _, e := range s.Events {
		if e.Subject == r.ID {
			ops = append(ops, e.Operation)
		}
	}
	want := []string{"request.new", "request.screened", "request.answered", OpRequestActed, "request.answered", OpRequestActed}
	if !slices.Equal(ops, want) {
		t.Fatalf("request events %v, want %v", ops, want)
	}
}

func TestAC5DecisionOptionActAndADenial(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(requestPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	ask := decision("Grant the driver?", "")
	ask.Options[0].Act = []string{"principal", "add", "driver", "--kind", "agent", "--roles", "driver"}
	r, err := f.Ask("bob", ask)
	if err != nil {
		t.Fatal(err)
	}
	a := r.Item.Andon
	if !slices.Equal(a.ActFor("pay"), ask.Options[0].Act) || a.ActFor("stop") != nil || a.ActFor(Denied) != nil {
		t.Fatalf("acts %v %v", a.ActFor("pay"), a.ActFor("stop"))
	}
	if err := f.AnswerAct("bob", r.ID, "stop"); err == nil {
		t.Fatal("an option with no act ran one")
	}
	if err := f.Answer("bob", r.ID, Denied, ""); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if it := s.Items[r.ID]; !it.Done || it.Andon.Answer != Denied {
		t.Fatalf("denial %+v", it.Andon)
	}
}
