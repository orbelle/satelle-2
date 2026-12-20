package main

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC5FactoryDoctorListsEachJoinedHostsDeclaredProgramsPerMember(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	p := &policy.Policy{}
	p.Members = map[string]kernel.Member{
		"infra": {Needs: []string{"flyctl", "docker"}},
		"app":   {Needs: []string{"docker"}},
		"self":  {},
	}
	at := now.UnixMilli() - 1_000
	s := &factory.State{Drivers: map[string]*factory.DriverReport{
		"home":  {Host: "home", MaxParallel: 2, At: at, Programs: map[string]bool{"flyctl": true, "docker": true}},
		"agent": {Host: "agent", MaxParallel: 2, At: at, Programs: map[string]bool{"flyctl": false, "docker": true}},
		"gone":  {Host: "gone", MaxParallel: 2, At: at - factory.HostLive.Milliseconds()},
	}}
	checks := (&factoryHost{decl: p, state: s}).memberProgramChecks(now)
	got := map[string]hostCheck{}
	for _, c := range checks {
		program, _, _ := strings.Cut(c.Detail, ":")
		got[c.Subject+" "+program] = c
		if c.Check != "member program" {
			t.Fatalf("AC5: check %q", c.Check)
		}
	}
	want := map[string]string{
		"host agent member app docker":   statusPass,
		"host agent member infra flyctl": statusWarn,
		"host agent member infra docker": statusPass,
		"host home member app docker":    statusPass,
		"host home member infra flyctl":  statusPass,
		"host home member infra docker":  statusPass,
	}
	if len(got) != len(want) {
		t.Fatalf("AC5: checks %+v, want one per joined host, member and program", checks)
	}
	for key, status := range want {
		if c, ok := got[key]; !ok || c.Status != status {
			t.Fatalf("AC5: %s: %+v, want %s", key, c, status)
		}
	}
	if c := got["host agent member infra flyctl"]; !strings.Contains(c.Fix, "install flyctl on host agent") {
		t.Fatalf("AC5: the missing program's fix: %+v", c)
	}

	s.Drivers["home"].Programs["flyctl"] = false
	for _, c := range (&factoryHost{decl: p, state: s}).memberProgramChecks(now) {
		if strings.HasPrefix(c.Detail, "flyctl:") && c.Status != statusFail {
			t.Fatalf("AC5: no joined host has flyctl, yet %+v is not a fail", c)
		}
	}
	none := (&factoryHost{decl: p, state: &factory.State{}}).memberProgramChecks(now)
	if len(none) != 1 || none[0].Status != statusWarn || !strings.Contains(none[0].Detail, "no joined host") {
		t.Fatalf("AC5: with no joined host: %+v", none)
	}
}

func TestAC5FactoryDoctorFailsWhenAMembersProgramsAreSplitAcrossHosts(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	p := &policy.Policy{}
	p.Members = map[string]kernel.Member{
		"infra": {Needs: []string{"flyctl", "docker"}},
		"app":   {Needs: []string{"docker"}},
	}
	at := now.UnixMilli() - 1_000
	s := &factory.State{Drivers: map[string]*factory.DriverReport{
		"a": {Host: "a", MaxParallel: 2, At: at, Programs: map[string]bool{"flyctl": true, "docker": false}},
		"b": {Host: "b", MaxParallel: 2, At: at, Programs: map[string]bool{"flyctl": false, "docker": true}},
	}}
	got := map[string]hostCheck{}
	for _, c := range (&factoryHost{decl: p, state: s}).memberProgramChecks(now) {
		program, _, _ := strings.Cut(c.Detail, ":")
		got[c.Subject+" "+program] = c
	}
	want := map[string]string{
		"host a member infra flyctl": statusPass,
		"host a member infra docker": statusFail,
		"host b member infra flyctl": statusFail,
		"host b member infra docker": statusPass,
		"host a member app docker":   statusWarn,
		"host b member app docker":   statusPass,
	}
	if len(got) != len(want) {
		t.Fatalf("AC5: checks %+v, want %v", got, want)
	}
	for key, status := range want {
		if c, ok := got[key]; !ok || c.Status != status {
			t.Fatalf("AC5: %s: %+v, want %s", key, c, status)
		}
	}
	if c := got["host a member infra docker"]; !strings.Contains(c.Detail, "no joined host has every program member infra needs") {
		t.Fatalf("AC5: the split member's fail does not say no host can claim it: %+v", c)
	}
}
