package server_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

// sto_59ef3821 AC3: given satelle-server starting with its super-admin
// list in its environment, each listed identity holds role owner on every
// factory it serves, recorded on the ledger once, and the list is shown by
// satelle hub members.
func TestSuperAdminsRegisteredAtStartAC3(t *testing.T) {
	admins := func(c *server.Config) {
		c.AdminEmails = "ada@example.com"
		c.AdminSubjects = "eve=sub-eve"
	}
	e := newEnv(t, volume(t), admins)
	owners := func() map[string]bool {
		t.Helper()
		s, err := e.srv.Factory.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for name, p := range s.Authority {
			out[name] = p.Person && slices.Contains(p.Roles, "owner")
		}
		return out
	}
	grants := func() int {
		t.Helper()
		s, err := e.srv.Factory.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, ev := range s.Events {
			if ev.Operation == "principal.add" && (ev.Subject == "ada" || ev.Subject == "eve") {
				n++
			}
		}
		return n
	}
	if o := owners(); !o["ada"] || !o["eve"] {
		t.Fatalf("AC3: super admins hold role owner on the ledger: %v", o)
	}
	if n := grants(); n != 2 {
		t.Fatalf("AC3: %d principal.add events for the super admins, want 2", n)
	}
	// Recorded once: a restart records nothing more.
	e.restart(admins)
	if n := grants(); n != 2 {
		t.Errorf("AC3: after a restart %d principal.add events for the super admins, want still 2", n)
	}
	// Listed by satelle hub members before they sign in.
	token, _ := e.accessToken(bob)
	members, err := e.client(token).ListMembers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	listed := func(p string) (hub.Member, bool) {
		i := slices.IndexFunc(members, func(m hub.Member) bool { return m.Principal == p })
		if i < 0 {
			return hub.Member{}, false
		}
		return members[i], true
	}
	for _, p := range []string{"ada", "eve"} {
		if m, ok := listed(p); !ok || !m.Admin {
			t.Errorf("AC3: hub members does not list super admin %s: %+v", p, members)
		}
	}
	// Ada signs in by her verified email: bound to her principal, and she
	// acts as an owner (lists the members, an owner's act).
	adaToken, principal := e.accessToken(ada)
	if principal != "ada" {
		t.Fatalf("AC3: the super admin's sign-in is bound to %q, want ada\n%s", principal, e.logs.String())
	}
	if _, err := e.client(adaToken).ListMembers(t.Context()); err != nil {
		t.Errorf("AC3: the super admin acts as an owner: %v", err)
	}
	// An unverified email is never a super admin.
	mallory := oidctest.Identity{Subject: "sub-mallory", Email: "ada@example.com", EmailVerified: false}
	if _, p := e.accessToken(mallory); p == "ada" {
		t.Error("AC3: an unverified email was bound as a super admin")
	}
}

// sto_59ef3821 AC3: a factory besides the default gets the super admins as
// owners when the server loads it: its first owner, with no operator step.
func TestSuperAdminOwnsEveryFactoryServedAC3(t *testing.T) {
	m := newManyFactories(t)
	m.e.restart(withDatabase(m.u, namedPress, func(c *server.Config) { c.AdminEmails = "ada@example.com" }))
	token := m.tokenAt(ada, "kiln")
	who, err := m.client("kiln", token).Whoami(t.Context())
	if err != nil {
		t.Fatalf("AC3: the super admin on kiln: %v\n%s", err, m.e.logs.String())
	}
	if who.Principal != "ada" || !slices.Contains(who.Roles, "owner") {
		t.Errorf("AC3: the super admin on kiln is %+v, want ada with role owner", who)
	}
}

func TestParseAdmins(t *testing.T) {
	got, err := auth.ParseAdmins("Ada.L@example.com, root=ops@example.com", "eve=sub-eve,1234")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ada.l", "root", "eve", "1234"}
	if p := auth.AdminPrincipals(got); !slices.Equal(p, want) {
		t.Errorf("principals %v, want %v", p, want)
	}
	if _, err := auth.ParseAdmins("not-an-email", ""); err == nil || !strings.Contains(err.Error(), "email") {
		t.Errorf("a bare non-email accepted: %v", err)
	}
}
