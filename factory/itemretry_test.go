package factory

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func returnedByEveryHost(t *testing.T, x *leaseFixture, id string) {
	t.Helper()
	for _, host := range []string{"nuc", "laptop"} {
		x.f.Origin = Origin{Host: host}
		a, err := x.f.Claim("claude", Claim{Item: id})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.Cannot("claude", id, a.Lease.Epoch, "no Fly token on "+host); err != nil {
			t.Fatal(err)
		}
	}
}

func retryPrincipals(t *testing.T, f *Factory) {
	t.Helper()
	for name, p := range map[string]kernel.Principal{
		"orc":   {Roles: []string{OrchestratorRole}},
		"olive": {Person: true, Roles: []string{OperatorRole}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC1RetryClearsEveryHostsReturnQueuesTheStoryAndRecordsTheReason(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[0]
	returnedByEveryHost(t, x, id)
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil {
		t.Fatal("AC1: a host that returned the story claimed it")
	}
	if _, err := x.f.Retry("claude", id, "the token is in the environment"); err == nil {
		t.Fatal("AC1: a developer agent retried the story")
	}
	if _, err := x.f.Retry("orc", id, "  "); !errors.Is(err, ErrRetry) {
		t.Fatalf("AC1: a retry without a reason was recorded: %v", err)
	}
	r, err := x.f.Retry("orc", id, "  sto_4353e5a5 put the Fly token in the environment  ")
	if err != nil {
		t.Fatal(err)
	}
	if r.Station != "code" || r.Person != "orc" || r.Why != "sto_4353e5a5 put the Fly token in the environment" || len(r.Cleared) != 2 ||
		r.Cleared[0].Host != "nuc" || r.Cleared[1].Host != "laptop" || r.Cleared[1].Reason != "no Fly token on laptop" {
		t.Fatalf("AC1: the retry answers %+v", r)
	}
	s := x.state()
	it := s.Items[id]
	if len(it.Cannot) != 0 || it.Hold != nil || it.Lease != nil || it.Station != "code" || it.CheckWait != nil {
		t.Fatalf("AC1: the story is not queued at code for every host: %+v", it)
	}
	last := s.Events[len(s.Events)-1]
	var ev Retried
	if last.Operation != OpRetry || last.Actor != "orc" || last.Station != "code" || json.Unmarshal([]byte(last.Evidence), &ev) != nil ||
		ev.Why != r.Why || len(ev.Cleared) != 2 || ev.Policy == "" {
		t.Fatalf("AC1: the ledger records %+v", last)
	}
	shown := s.RetriesAt(id, "code")
	if len(shown) != 1 || shown[0].Why != r.Why || shown[0].Person != "orc" || shown[0].At == "" {
		t.Fatalf("AC1: the next session sees %+v", shown)
	}
	for _, host := range []string{"nuc", "laptop"} {
		x.f.Origin = Origin{Host: host}
		a, err := x.f.Claim("claude", Claim{Item: id})
		if err != nil {
			t.Fatalf("AC1: host %s cannot claim the retried story: %v", host, err)
		}
		if err := x.f.Release("claude", id, a.Lease.Epoch); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC1AnOperatorPersonRetriesAsTheOrchestratorDoes(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[0]
	returnedByEveryHost(t, x, id)
	if _, err := x.f.Retry("olive", id, "the token is set"); err != nil {
		t.Fatalf("AC1: an operator person cannot retry: %v", err)
	}
	if e := x.state().Events; e[len(e)-1].Operation != OpRetry || e[len(e)-1].Actor != "olive" {
		t.Fatalf("AC1: the retry is recorded as %+v", e[len(e)-1])
	}
}

func TestAC2RetryOfAStoryNoHostReturnedIsRefusedNamingWhy(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[1]
	before := x.state().Sequence
	_, err := x.f.Retry("orc", id, "the token is set")
	if !errors.Is(err, ErrRetry) || !strings.Contains(err.Error(), "no host returned "+id+" with satelle done --cannot at code") {
		t.Fatalf("AC2: a retry of a story no host returned: %v", err)
	}
	if after := x.state().Sequence; after != before {
		t.Fatalf("AC2: the refusal recorded %d events", after-before)
	}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Retry("orc", id, "the token is set"); !errors.Is(err, ErrRetry) || !strings.Contains(err.Error(), "live lease") {
		t.Fatalf("AC2: a retry under a live lease: %v", err)
	}
	if _, err := x.f.Cannot("claude", id, a.Lease.Epoch, "no token"); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Park("bob", id, "wait"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Retry("orc", id, "the token is set"); !errors.Is(err, ErrRetry) || !strings.Contains(err.Error(), "is held at code") {
		t.Fatalf("AC2: a retry of a held story: %v", err)
	}
}

func TestAC1RetryClearsOnlyTheCannotWaitAndKeepsEveryOtherDriverWait(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[0]
	returnedByEveryHost(t, x, id)
	cannot := "every joined host " + CannotWaitMarker + " (host nuc: no Fly token on nuc; host laptop: no Fly token on laptop); it waits at code for a host that can do its work"
	if _, err := x.f.DriverWait(id, "code", cannot); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Retry("orc", id, "the token is set"); err != nil {
		t.Fatal(err)
	}
	if w := x.state().Items[id].CheckWait; w != nil {
		t.Fatalf("AC1: the cannot wait stands after the retry: %+v", w)
	}
	returnedByEveryHost(t, x, id)
	if _, err := x.f.DriverWaitQuota(id, "code", "claude cools until 10:00", "2026-12-15T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	quota := *x.state().Items[id].CheckWait
	x.clock = x.clock.Add(time.Minute)
	if _, err := x.f.Retry("orc", id, "the token is set"); err != nil {
		t.Fatal(err)
	}
	if w := x.state().Items[id].CheckWait; w == nil || w.Cause != kernel.CauseQuota || !w.Since.Equal(quota.Since) || w.Reset != quota.Reset {
		t.Fatalf("AC1: the retry dropped the quota wait %+v: %+v", quota, w)
	}
	if (&CheckWait{Cause: "waits for sto_1 " + CannotWaitMarker, WaitsFor: []string{"sto_1"}}).IsCannot() ||
		(&CheckWait{Gate: "andon", Cause: CannotWaitMarker}).IsCannot() || (&CheckWait{Cause: kernel.CauseQuota}).IsCannot() {
		t.Fatal("AC1: a dependency, gate or quota wait reads as a cannot wait")
	}
}

func TestAC1RetryIsRefusedWhileADispatchedLeaseExpiredUnsettled(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[0]
	x.f.Origin = Origin{Host: "nuc"}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Cannot("claude", id, a.Lease.Epoch, "no Fly token on nuc"); err != nil {
		t.Fatal(err)
	}
	x.f.Origin = Origin{Host: "laptop"}
	b, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	x.clock = x.clock.Add((LeaseSeconds + 1) * time.Second)
	before := x.state().Sequence
	_, err = x.f.Retry("orc", id, "the token is set")
	if !errors.Is(err, ErrRetry) || !strings.Contains(err.Error(), "dispatched lease (epoch "+strconv.FormatUint(b.Lease.Epoch, 10)+") expired unsettled") {
		t.Fatalf("AC1: a retry over an unsettled dispatched lease: %v", err)
	}
	s := x.state()
	if s.Sequence != before || len(s.Items[id].Cannot) != 1 || s.Items[id].Lease == nil || !s.Items[id].Lease.Dispatched {
		t.Fatalf("AC1: the refused retry changed the story: %+v", s.Items[id])
	}
	if _, err := x.f.Lapse(id, b.Lease.Epoch, LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := x.f.Retry("orc", id, "the token is set"); err != nil || len(r.Cleared) != 1 || r.Cleared[0].Host != "nuc" {
		t.Fatalf("AC1: a retry once the lapse is recorded: %+v %v", r, err)
	}
}

func TestAC3TheMCPRetryRefusesAnUnsettledDispatchedLeaseAsTheCLIDoes(t *testing.T) {
	x := newLeaseFixture(t)
	retryPrincipals(t, x.f)
	id := x.ids[0]
	x.f.Origin = Origin{Host: "nuc"}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Cannot("claude", id, a.Lease.Epoch, "no token"); err != nil {
		t.Fatal(err)
	}
	x.f.Origin = Origin{Host: "laptop"}
	if _, err := x.f.Claim("claude", Claim{Item: id, Selection: `{"chosen":"claude"}`}); err != nil {
		t.Fatal(err)
	}
	x.clock = x.clock.Add((LeaseSeconds + 1) * time.Second)
	if _, err := x.f.Retry("olive", id, "the token is set"); !errors.Is(err, ErrRetry) || !strings.Contains(err.Error(), "expired unsettled") {
		t.Fatalf("AC3: an operator's retry over an unsettled dispatched lease: %v", err)
	}
}
