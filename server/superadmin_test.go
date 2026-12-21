package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func superAdminGrants(t *testing.T, e *env) map[string]int {
	t.Helper()
	s, err := e.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, ev := range s.Events {
		if ev.Operation != "principal.add" || ev.Actor != factory.SuperAdminActor {
			continue
		}
		var evidence struct {
			SuperAdmin bool     `json:"super_admin"`
			Roles      []string `json:"roles"`
		}
		if err := json.Unmarshal([]byte(ev.Evidence), &evidence); err != nil || !evidence.SuperAdmin || !slices.Contains(evidence.Roles, "owner") {
			t.Errorf("AC5: principal.add %s by satelle: %s", ev.Subject, ev.Evidence)
		}
		out[ev.Subject]++
	}
	return out
}

func TestAC5TheServerGrantsItsSuperAdminsRoleOwnerOnceAtStartAndHubMembersListsThem(t *testing.T) {
	if got := server.FromEnv(func(k string) string {
		if k == auth.SuperAdminsSetting {
			return "bob@example.com"
		}
		return ""
	}).SuperAdmins; got != "bob@example.com" {
		t.Fatalf("AC5: %s is not read from the environment: %q", auth.SuperAdminsSetting, got)
	}
	data := volume(t)
	list := "bob@example.com, carol=Carol@Example.com, dana.lee@example.com"
	e := newEnv(t, data, func(c *server.Config) { c.SuperAdmins = list })
	s, err := e.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bob", "carol", "dana.lee"} {
		if p, ok := s.Authority[name]; !ok || !p.Person || !slices.Contains(p.Roles, "owner") {
			t.Errorf("AC5: super admin %s does not hold role owner as a person: %+v", name, p)
		}
	}
	if p := s.Authority["carol"]; !slices.Contains(p.Roles, "reviewer") {
		t.Errorf("AC5: carol's earlier roles were dropped: %+v", p)
	}
	want := map[string]int{"carol": 1, "dana.lee": 1}
	if got := superAdminGrants(t, e); len(got) != len(want) || got["carol"] != 1 || got["dana.lee"] != 1 {
		t.Fatalf("AC5: super admin grants on the ledger %v, want %v (bob already held role owner)", got, want)
	}

	srv, err := e.start(func(c *server.Config) { c.SuperAdmins = list })
	if err != nil {
		t.Fatalf("AC5: restart: %v", err)
	}
	e.use(srv)
	if got := superAdminGrants(t, e); len(got) != len(want) || got["carol"] != 1 || got["dana.lee"] != 1 {
		t.Fatalf("AC5: a restart recorded the grants again: %v", got)
	}

	if r := e.signIn(oidctest.Identity{Subject: "sub-carol", Email: "carol@example.com", EmailVerified: true}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("AC5: carol's sign-in: %s", r.Status)
	}
	if b, ok, err := e.srv.Store.Binding(auth.AccountKey(namespace, "sub-carol")); err != nil || !ok || b.Principal != "carol" || b.Owner {
		t.Errorf("AC5: carol's verified sign-in did not bind her super admin principal: %+v %v %v", b, ok, err)
	}
	if r := e.signIn(oidctest.Identity{Subject: "sub-dana", Email: "dana.lee@example.com", EmailVerified: false}); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("AC5: dana's sign-in: %s", r.Status)
	}
	if _, ok, _ := e.srv.Store.Binding(auth.AccountKey(namespace, "sub-dana")); ok {
		t.Error("AC5: an unverified email bound a super admin principal")
	}

	owner, _ := e.accessToken(bob)
	members, err := e.client(owner).ListMembers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]hub.Member{}
	for _, m := range members {
		byName[m.Principal] = m
	}
	if m := byName["bob"]; !m.Owner || !m.SuperAdmin {
		t.Errorf("AC5: hub members: bob %+v", m)
	}
	if m := byName["carol"]; !m.SuperAdmin || m.Since.IsZero() {
		t.Errorf("AC5: hub members: carol %+v", m)
	}
	if m, ok := byName["dana.lee"]; !ok || !m.SuperAdmin || !m.Since.IsZero() {
		t.Errorf("AC5: hub members does not list the unbound super admin dana.lee: %+v", members)
	}
}

func TestAC5ASuperAdminListNamingAnAgentOrNoEmailRefusesToStart(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	for _, list := range []string{"worker=worker@example.com", "not-an-email", "a=x@example.com, a=y@example.com"} {
		if _, err := e.start(func(c *server.Config) { c.SuperAdmins = list }); err == nil || !strings.Contains(err.Error(), auth.SuperAdminsSetting) {
			t.Errorf("AC5: %q: started: %v", list, err)
		}
	}
	if got := superAdminGrants(t, e); len(got) != 0 {
		t.Errorf("AC5: a refused list recorded grants: %v", got)
	}
}
