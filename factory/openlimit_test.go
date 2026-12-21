package factory_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/flowfixture"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func throughputFactory(t *testing.T, flow kernel.FlowSettings) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]kernel.Principal{
		"coder":   {Roles: []string{factory.IntakeRole}},
		"orch":    {Roles: []string{factory.OrchestratorRole}},
		"ops":     {Roles: []string{factory.OperatorRole}},
		"steward": {Roles: []string{factory.OwnerRole}},
		"carol":   {Person: true, Roles: []string{factory.OrchestratorRole}},
		"rel":     {Roles: []string{"release"}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	wf := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": wf}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Flow = &flow
		return p, strings.Repeat("c3", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func overLimitStory(t *testing.T, f *factory.Factory, tag string, n int) string {
	t.Helper()
	var id string
	for i := range n + 1 {
		st := flowStory(t, "", tag+string(rune('a'+i)), "")
		r, err := f.NewStory("coder", st)
		if err != nil {
			t.Fatal(err)
		}
		id = r.ID
	}
	if overLimit(t, f, id) == "" {
		t.Fatalf("the story %s was not raised over the limit", id)
	}
	return id
}

func TestAC1TheLimitInForceIsTheLargerOfOpenLimitAndOpenDaysTimesTheStoriesDonePerDay(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	s := flowfixture.Ledger(now, "", "", 2)
	if l := s.OpenLimitAt(now); l.Limit != 2 || l.Days != 0 || l.Computed() != "[flow] open_limit 2" {
		t.Fatalf("AC1: without open_days the limit in force is open_limit: %+v %q", l, l.Computed())
	}
	s.Policy.OpenDays = 14
	l := s.OpenLimitAt(now)
	if l.Done != 2 {
		t.Fatalf("AC1: sto_a (done day 14) and sto_b (day 16) are done in the last 7 days, sto_c (day 11) is not: %d", l.Done)
	}
	if l.Scaled != 4 || l.Limit != 4 || l.Floor != 2 {
		t.Fatalf("AC1: 14 days times 2 done / 7 = 4, larger than open_limit 2: %+v", l)
	}
	for _, want := range []string{"open_limit 2", "open_days 14", "2 stories done in the last 7 days", "(4)"} {
		if !strings.Contains(l.Computed(), want) {
			t.Errorf("AC1: how the limit was computed lacks %q: %q", want, l.Computed())
		}
	}
	s.Policy.OpenLimit = 10
	if l := s.OpenLimitAt(now); l.Limit != 10 || l.Scaled != 4 {
		t.Fatalf("AC1: open_limit 10 is larger than 4: %+v", l)
	}
	s.Policy.OpenLimit, s.Policy.OpenDays = 2, 3
	if l := s.OpenLimitAt(now); l.Scaled != 1 || l.Limit != 2 {
		t.Fatalf("AC1: 3 times 2 / 7 rounds up to 1, below open_limit 2: %+v", l)
	}
	if l := s.OpenLimitAt(now.Add(30 * 24 * time.Hour)); l.Done != 0 || l.Limit != 2 {
		t.Fatalf("AC1: with nothing done in the last 7 days the limit is open_limit: %+v", l)
	}
}

func TestAC1AnAgentsStoryNewCountsAgainstTheLimitInForceAndSaysHowItWasComputed(t *testing.T) {
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(1), OpenDays: limitOf(7)})
	id := overLimitStory(t, f, "s", 1)
	why := overLimit(t, f, id)
	for _, want := range []string{"1 stories not started", "limit 1", "open_limit 1", "open_days 7", "0 stories done in the last 7 days"} {
		if !strings.Contains(why, want) {
			t.Errorf("AC1: the over-limit reason lacks %q: %q", want, why)
		}
	}
}

func TestAC2AStoryRaisedToRecordOutsideWorkAndCancelledWithLandedAtIsNotCounted(t *testing.T) {
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(5), OpenDays: limitOf(7)})
	kept := raise(t, f, "coder", flowStory(t, "", "kept", ""))
	outside := raise(t, f, "coder", flowStory(t, "", "outside", ""))
	s, _ := f.Snapshot()
	if n := s.UnstartedStories(); n != 2 {
		t.Fatalf("AC2: before the cancel: %d unstarted", n)
	}
	if err := f.CancelLandedStory("orch", outside, "landed outside the factory", strings.Repeat("ab", 20)); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[outside]; !it.Cancelled {
		t.Fatalf("AC2: %s is not cancelled", outside)
	}
	if n := s.UnstartedStories(); n != 1 || s.Items[kept].Finished() != "" {
		t.Errorf("AC2: the cancelled story is counted in the backlog: %d unstarted", n)
	}
	if n := s.StoriesDoneSince(time.Now().Add(-factory.ThroughputWindow)); n != 0 {
		t.Errorf("AC2: the cancelled story is counted as done: %d", n)
	}
	if l := s.OpenLimitAt(time.Now()); l.Done != 0 || l.Limit != 5 {
		t.Errorf("AC2: the cancelled story moved the limit in force: %+v", l)
	}
}

func TestAC3APrincipalWithAnOverLimitRoleConfirmsWhetherPersonOrAgent(t *testing.T) {
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(1)})
	for i, who := range []string{"ops", "steward", "bob"} {
		id := overLimitStory(t, f, who, max(0, 1-i))
		if _, err := f.ConfirmStory(who, id); err != nil {
			t.Fatalf("AC3: %s, holding an over-limit role, could not confirm %s: %v", who, id, err)
		}
		s, _ := f.Snapshot()
		if it := s.Items[id]; it.Unconfirmed != nil || it.Station != "backlog" {
			t.Fatalf("AC3: confirmed by %s, %s is not queued: %+v", who, id, it)
		}
	}
}

func TestAC3ThePolicyNamesTheOverLimitRoles(t *testing.T) {
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(1), OverLimitRoles: []string{"release"}})
	id := overLimitStory(t, f, "s", 1)
	if why := overLimit(t, f, id); !strings.Contains(why, "role release") {
		t.Errorf("AC3: the reason does not name the policy's role: %q", why)
	}
	if _, err := f.ConfirmStory("ops", id); err == nil || !strings.Contains(err.Error(), "lacks role release") {
		t.Fatalf("AC3: an operator confirmed although the policy names only release: %v", err)
	}
	if _, err := f.ConfirmStory("rel", id); err != nil {
		t.Fatalf("AC3: an agent with role release could not confirm: %v", err)
	}
}

func TestAC4APrincipalWithoutAnOverLimitRoleIsRefusedWithTheRoleAndTheCommand(t *testing.T) {
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(1)})
	id := overLimitStory(t, f, "s", 1)
	for _, who := range []string{"orch", "carol", "coder"} {
		_, err := f.ConfirmStory(who, id)
		if err == nil {
			t.Fatalf("AC4: %s confirmed a story over the limit", who)
		}
		for _, want := range []string{"lacks role owner or operator", "satelle story confirm " + id} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("AC4: %s's refusal lacks %q: %v", who, want, err)
			}
		}
		if strings.Contains(err.Error(), "a person") {
			t.Errorf("AC4: %s's refusal names a person, not a role: %v", who, err)
		}
	}
	if overLimit(t, f, id) == "" {
		t.Fatal("AC4: a refused confirm released the story")
	}
}

func TestAC6TheOpenLimitMessageAndTheConfirmHelpNameRolesNeverAPerson(t *testing.T) {
	src, err := os.ReadFile("flow.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	i := strings.Index(text, "func (s *State) overLimitReason(")
	if i < 0 {
		t.Fatal("AC6: no open-limit message in factory/flow.go")
	}
	message := text[i : i+strings.Index(text[i:], "\n}\n")]
	if !strings.Contains(message, "role") || strings.Contains(message, "a person") {
		t.Errorf("AC6: the open-limit message:\n%s", message)
	}
	help, err := os.ReadFile("../help/topics/commands/090-read/100-story-confirm.md")
	if err != nil {
		t.Fatal(err)
	}
	if flat := strings.Join(strings.Fields(string(help)), " "); !strings.Contains(flat, "over_limit_roles") || !strings.Contains(flat, "owner or operator") || strings.Contains(flat, "a person") {
		t.Errorf("AC6: the confirm help:\n%s", help)
	}
	f := throughputFactory(t, kernel.FlowSettings{OpenLimit: limitOf(1)})
	if why := overLimit(t, f, overLimitStory(t, f, "s", 1)); strings.Contains(why, "person") || !strings.Contains(why, "role owner or operator") {
		t.Errorf("AC6: the recorded reason: %q", why)
	}
}
