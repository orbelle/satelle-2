package server_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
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

// adaPrincipal is ledger data's principal ada, added by its owner bob, a
// person of bob's own with role reviewer: not the super admin's.
func adaPrincipal(t *testing.T, data string) {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "ada", kernel.Principal{Person: true, Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
}

// adaOnLedger is ada's roles on e's factory, and the principal.add events
// the super-admin settings (actor satelle) recorded for her.
func adaOnLedger(t *testing.T, e *env) ([]string, int) {
	t.Helper()
	s, err := e.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range s.Events {
		if ev.Operation == "principal.add" && ev.Subject == "ada" && ev.Actor == "satelle" {
			n++
		}
	}
	return s.Authority["ada"].Roles, n
}

// Review S1 (sto_59ef3821 AC3): trust never passes by name. A factory
// whose ledger already has a principal ada of its owner's is not given to
// the super admin named ada@example.com: ada is not raised (her roles are
// unchanged and the settings record nothing), the log says the name is
// another's, the admin's sign-in is not bound to that ada, and hub members
// does not mark her an admin; a restart changes none of it. On a ledger
// where ada is new the admin is its owner.
func TestReviewS1SuperAdminNotRaisedOverAnothersPrincipal(t *testing.T) {
	admins := func(c *server.Config) { c.AdminEmails = "ada@example.com" }
	data := volume(t)
	adaPrincipal(t, data)
	e := newEnv(t, data, admins)
	check := func(when string) {
		t.Helper()
		roles, n := adaOnLedger(t, e)
		if !slices.Equal(roles, []string{"reviewer"}) || n != 0 {
			t.Errorf("S1 %s: another's ada was raised: roles %v, %d principal.add by satelle", when, roles, n)
		}
		if ok, err := e.srv.Factory.SuperAdmin("ada"); ok || err != nil {
			t.Errorf("S1 %s: the factory lists another's ada as the super admin: %v %v", when, ok, err)
		}
	}
	check("at start")
	if !strings.Contains(e.logs.String(), `super admin "ada" not registered on factory default: a principal of that name exists there`) {
		t.Errorf("S1: the log does not say ada is another's:\n%s", e.logs.String())
	}
	if _, principal := e.accessToken(ada); principal == "ada" {
		t.Error("S1: the super admin's sign-in was bound to another's ada")
	}
	token, _ := e.accessToken(bob)
	members, err := e.client(token).ListMembers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.Principal == "ada" && m.Admin {
			t.Errorf("S1: hub members marks another's ada an admin: %+v", m)
		}
	}
	e.restart(admins)
	check("after a restart")

	// Where ada is new she is the admin's, with role owner.
	fresh := newEnv(t, volume(t), admins)
	if roles, n := adaOnLedger(t, fresh); !slices.Contains(roles, "owner") || n != 1 {
		t.Errorf("S1: on a ledger where ada is new: roles %v, %d principal.add by satelle, want owner, 1", roles, n)
	}
	if ok, _ := fresh.srv.Factory.SuperAdmin("ada"); !ok {
		t.Error("S1: the factory where ada is new does not list her as the super admin")
	}
	if _, principal := fresh.accessToken(ada); principal != "ada" {
		t.Errorf("S1: on the factory where ada is new the admin's sign-in is bound to %q, want ada", principal)
	}
}

// Review S1: an admin named by subject whose account is already bound to
// the factory's ada has claimed it: the settings raise that ada to owner,
// keeping her roles. Before the binding, the same settings leave it.
func TestReviewS1AdminNamedBySubjectClaimsItsBoundPrincipal(t *testing.T) {
	admins := func(c *server.Config) { c.AdminSubjects = "ada=" + ada.Subject }
	data := volume(t)
	adaPrincipal(t, data)
	e := newEnv(t, data, admins)
	if roles, n := adaOnLedger(t, e); slices.Contains(roles, "owner") || n != 0 {
		t.Fatalf("S1: ada raised before the admin's account was bound to her: roles %v, %d events", roles, n)
	}
	e.bind(ada, "ada")
	e.restart(admins)
	roles, n := adaOnLedger(t, e)
	if !slices.Contains(roles, "owner") || !slices.Contains(roles, "reviewer") || n != 1 {
		t.Errorf("S1: the claimed ada: roles %v, %d principal.add by satelle, want owner kept with reviewer, 1", roles, n)
	}
	if ok, _ := e.srv.Factory.SuperAdmin("ada"); !ok {
		t.Error("S1: the factory does not list the claimed ada as the super admin")
	}
	if !strings.Contains(e.logs.String(), `super admin "ada" registered with role owner on factory default`) {
		t.Errorf("S1: no log line registers the claimed ada:\n%s", e.logs.String())
	}
	token, principal := e.accessToken(ada)
	if principal != "ada" {
		t.Fatalf("S1: the admin's sign-in is bound to %q, want ada", principal)
	}
	if who, err := e.client(token).Whoami(t.Context()); err != nil || !slices.Contains(who.Roles, "owner") {
		t.Errorf("S1: the claimed ada acts as %+v (%v), want role owner", who, err)
	}
}

// Review S1 across factories: the admin's sign-in is bound only in the
// factories whose ledgers list her. On mill, whose owner has a person ada
// of their own, the admin is not raised nor bound; on kiln, where ada is
// new, she is owner.
func TestReviewS1AdminBoundOnlyWhereTheFactoryListsHer(t *testing.T) {
	m := newManyFactories(t)
	if _, err := m.client("mill", m.tokens[m.mill]).Command(t.Context(),
		hub.Command{Op: "principal.add", Item: "ada", Grant: &kernel.Principal{Person: true, Roles: []string{"reviewer"}}}); err != nil {
		t.Fatalf("mill's owner adds a person ada: %v", err)
	}
	m.e.restart(withDatabase(m.u, namedPress, func(c *server.Config) { c.AdminEmails = "ada@example.com" }))
	kiln := m.tokenAt(ada, "kiln")
	if who, err := m.client("kiln", kiln).Whoami(t.Context()); err != nil || who.Principal != "ada" || !slices.Contains(who.Roles, "owner") {
		t.Errorf("S1: the super admin on kiln: %+v %v, want ada with role owner\n%s", who, err, m.e.logs.String())
	}
	mill := m.tokenAt(ada, "mill")
	if who, err := m.client("mill", mill).Whoami(t.Context()); err == nil && who.Principal == "ada" {
		t.Errorf("S1: the super admin acts as mill's own ada: %+v", who)
	}
	if !strings.Contains(m.e.logs.String(), `super admin "ada" not registered on factory mill`) {
		t.Errorf("S1: the log does not say mill's ada is another's:\n%s", m.e.logs.String())
	}
	members, err := m.client("mill", m.tokens[m.mill]).ListMembers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, mb := range members {
		if mb.Principal == "ada" && mb.Admin {
			t.Errorf("S1: mill's members mark its own ada an admin: %+v", mb)
		}
	}
}
