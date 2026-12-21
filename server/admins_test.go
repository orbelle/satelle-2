package server_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
)

// satelleGrants counts each principal's super-admin grants (principal.add
// by satelle marked super_admin, the one marker) in s.
func satelleGrants(t *testing.T, s *factory.State) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, ev := range s.Events {
		if ev.Operation != "principal.add" || ev.Actor != factory.SuperAdminActor {
			continue
		}
		var marked struct {
			SuperAdmin bool `json:"super_admin"`
		}
		if json.Unmarshal([]byte(ev.Evidence), &marked) != nil || !marked.SuperAdmin {
			t.Errorf("principal.add %s by satelle is not marked super_admin: %s", ev.Subject, ev.Evidence)
		}
		out[ev.Subject]++
	}
	return out
}

func memberNamed(members []hub.Member, name string) (hub.Member, bool) {
	i := slices.IndexFunc(members, func(m hub.Member) bool { return m.Principal == name })
	if i < 0 {
		return hub.Member{}, false
	}
	return members[i], true
}

// sto_59ef3821 on sto_4226358e's setting: a super admin named in
// SATELLE_SERVER_SUPER_ADMINS holds role owner on every factory the server
// serves, granted once per factory however many machines serve it, is
// listed there by satelle hub members, and is bound at its verified sign-in
// on each. A principal of the admin's name that is another's on a factory
// is left as it is.
func TestSuperAdminOwnsEveryFactoryServedOnTwoMachines(t *testing.T) {
	m := newManyFactories(t)
	const list = "dana=dana@example.com, bob=bob@example.com"
	admins := func(c *server.Config) { c.SuperAdmins = list }
	m.e.restart(withDatabase(m.u, namedPress, admins))
	_, on2 := secondMachine(t, m.e, m.u, namedPress, admins)
	type at struct {
		name, token string
		on          func(name, token string) *hub.Client
	}
	for _, f := range []at{{"", m.token, m.client}, {"mill", m.tokens[m.mill], m.client}, {"", m.token, on2}, {"mill", m.tokens[m.mill], on2}} {
		snap, err := f.on(f.name, f.token).Snapshot(t.Context())
		if err != nil {
			t.Fatalf("factory %q: %v\n%s", f.name, err, m.e.logs.String())
		}
		if p := snap.State.Authority["dana"]; !p.Person || !slices.Contains(p.Roles, "owner") {
			t.Errorf("factory %q: the super admin dana is not a person with role owner: %+v", f.name, p)
		}
		if n := satelleGrants(t, snap.State)["dana"]; n != 1 {
			t.Errorf("factory %q: dana granted %d times across two machines, want once", f.name, n)
		}
		members, err := f.on(f.name, f.token).ListMembers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if d, ok := memberNamed(members, "dana"); !ok || !d.SuperAdmin {
			t.Errorf("factory %q: hub members does not list dana as a super admin: %+v", f.name, members)
		}
	}
	// kiln's bob is carol's account: the admin bob is not raised there.
	snap, err := m.client("kiln", m.tokens["zed"]).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if roles := snap.State.Authority["bob"].Roles; slices.Contains(roles, "owner") || satelleGrants(t, snap.State)["bob"] != 0 {
		t.Errorf("kiln: another's principal bob was raised to owner: %v", roles)
	}
	if !strings.Contains(m.e.logs.String(), `super admin "bob" not granted on factory kiln`) {
		t.Errorf("kiln: the refusal is not logged:\n%s", m.e.logs.String())
	}
	if p := snap.State.Authority["dana"]; !slices.Contains(p.Roles, "owner") {
		t.Errorf("kiln: dana, new there, is not owner: %+v", p)
	}
	// dana's verified sign-in binds her on the default and on each factory
	// that records her grant.
	if r := m.e.signIn(oidctest.Identity{Subject: "sub-dana", Email: "dana@example.com", EmailVerified: true}); r.StatusCode >= 400 {
		t.Fatalf("dana's sign-in: %s", r.Status)
	}
	key := auth.AccountKey(namespace, "sub-dana")
	for _, id := range []string{m.press, m.mill, m.kiln} {
		view := m.e.srv.Store
		if id != m.press {
			view = view.For(id)
		}
		if b, ok, err := view.Binding(key); err != nil || !ok || b.Principal != "dana" || b.Owner {
			t.Errorf("factory %s: dana's account is bound %+v %v %v, want to principal dana", id, b, ok, err)
		}
	}
}

// The dropped path leaves nothing behind: no super-admin field in the
// sealed principal record or a token's claims, and the retired settings are
// not read.
func TestNoSecondSuperAdminField(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[kernel.Principal](), reflect.TypeFor[hubtoken.Claims]()} {
		for i := range typ.NumField() {
			f := typ.Field(i)
			if strings.Contains(strings.ToLower(f.Name), "admin") || strings.Contains(strings.ToLower(f.Tag.Get("json")), "admin") {
				t.Errorf("%s has field %s %q", typ, f.Name, f.Tag)
			}
		}
	}
	cfg := server.FromEnv(func(k string) string {
		switch k {
		case "SATELLE_SERVER_ADMIN_EMAILS", "SATELLE_SERVER_ADMIN_SUBJECTS":
			return "ada@example.com"
		}
		return ""
	})
	if cfg.SuperAdmins != "" {
		t.Errorf("a retired admin setting was read: %q", cfg.SuperAdmins)
	}
}

// Fable B3-1: a super admin's sign-in loads no factory: with ten more in
// the database it binds the admin on the factories already loaded, and a
// factory loaded afterwards binds the admin as it loads.
func TestSuperAdminSignInLoadsNoFactory(t *testing.T) {
	m := newManyFactories(t)
	db, err := ledgerpg.Open(t.Context(), m.u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	more := make([]string, 10)
	for i := range more {
		more[i] = initIn(t, db, fmt.Sprintf("extra%d", i), "bob")
	}
	m.e.restart(withDatabase(m.u, namedPress, func(c *server.Config) { c.SuperAdmins = "dana=dana@example.com" }))
	unloaded := append([]string{m.mill, m.kiln}, more...)
	loaded := func(id string) bool { _, ok := m.e.srv.Metrics.FactoryHeap(id); return ok }
	for _, id := range unloaded {
		if loaded(id) {
			t.Fatalf("factory %s is loaded before any request names it", id)
		}
	}
	if r := m.e.signIn(oidctest.Identity{Subject: "sub-dana", Email: "dana@example.com", EmailVerified: true}); r.StatusCode >= 400 {
		t.Fatalf("dana's sign-in: %s", r.Status)
	}
	for _, id := range unloaded {
		if loaded(id) {
			t.Errorf("B3-1: the super admin's sign-in loaded factory %s", id)
		}
	}
	key := auth.AccountKey(namespace, "sub-dana")
	if b, ok, _ := m.e.srv.Store.Binding(key); !ok || b.Principal != "dana" {
		t.Fatalf("dana is not bound on the default: %+v", b)
	}
	if _, ok, _ := m.e.srv.Store.For(m.mill).Binding(key); ok {
		t.Fatal("dana is bound on mill, which is not loaded")
	}
	// mill's first request loads it, which grants and binds dana there.
	if _, err := m.client("mill", m.tokens[m.mill]).Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := m.e.srv.Store.For(m.mill).Binding(key); err != nil || !ok || b.Principal != "dana" || b.Owner {
		t.Errorf("B3-1: dana is not bound on mill as it loads: %+v %v %v", b, ok, err)
	}
	if loaded(m.kiln) || loaded(more[0]) {
		t.Error("loading mill loaded another factory")
	}
}

// Fable B3-1 follow-up: a factory binds a super admin as it loads only to
// an account with the admin's verified email. An account bound to the
// admin's principal on the default without it is not bound there, and so
// gets no owner role on the loading factory; the admin's next verified
// sign-in binds the admin's own account.
func TestALoadingFactoryBindsOnlyTheAdminsVerifiedAccount(t *testing.T) {
	m := newManyFactories(t)
	m.e.restart(withDatabase(m.u, namedPress, func(c *server.Config) { c.SuperAdmins = "dana=dana@example.com" }))
	// Another account holds principal dana on the default, its email not
	// verified as dana's.
	other := oidctest.Identity{Subject: "sub-not-dana", Email: "dana@example.com", EmailVerified: false}
	if r := m.e.signIn(other); r.StatusCode >= 400 {
		t.Fatalf("sign-in: %s", r.Status)
	}
	otherKey := auth.AccountKey(namespace, other.Subject)
	if ok, err := m.e.srv.Store.BindSuperAdmin(otherKey, "dana"); err != nil || !ok {
		t.Fatalf("bind the other account to dana on the default: %v %v", ok, err)
	}
	if _, err := m.client("mill", m.tokens[m.mill]).Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := m.e.srv.Store.For(m.mill).Binding(otherKey); err != nil || ok {
		t.Fatalf("mill bound an account without the admin's verified email to dana as it loaded: %+v %v", b, err)
	}
	members, err := m.client("mill", m.tokens[m.mill]).ListMembers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := memberNamed(members, "dana"); ok && !d.Since.IsZero() {
		t.Errorf("mill lists dana as bound: %+v", d)
	}
	// dana's own verified sign-in binds her there.
	if r := m.e.signIn(oidctest.Identity{Subject: "sub-dana", Email: "dana@example.com", EmailVerified: true}); r.StatusCode >= 400 {
		t.Fatalf("dana's sign-in: %s", r.Status)
	}
	if b, ok, err := m.e.srv.Store.For(m.mill).Binding(auth.AccountKey(namespace, "sub-dana")); err != nil || !ok || b.Principal != "dana" {
		t.Errorf("dana's verified sign-in did not bind her on mill: %+v %v %v", b, ok, err)
	}
}
