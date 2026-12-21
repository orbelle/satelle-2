package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

// openPostgres opens a store in a fresh schema of the test server.
func openPostgres(t *testing.T, url string) *Store {
	t.Helper()
	s, err := OpenPostgres(context.Background(), url, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// stores are the two kinds of store the contract runs against.
var stores = []struct {
	name string
	open func(t *testing.T) *Store
}{
	{"files", func(t *testing.T) *Store {
		s, err := Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}},
	{"postgres", func(t *testing.T) *Store { return openPostgres(t, pgtest.Schema(t)) }},
}

// contract is one test of the store contract, given a fresh store on a
// fake clock.
type contract func(t *testing.T, s *Store, c *clock)

// AC3: one store contract test suite, run against the file store and
// against Postgres; both pass the same tests.
func TestStoreContract(t *testing.T) {
	cases := []struct {
		name string
		test contract
	}{
		{"accounts", contractAccounts},
		{"bindings", contractBindings},
		{"super admin bindings", contractSuperAdminBindingsAC5},
		{"owner claim concurrent", contractOwnerConcurrent},
		{"tokens", contractTokens},
		{"revoke", contractRevoke},
		{"sessions", contractSessions},
		{"device grants", contractDeviceGrants},
		{"lease grants", contractLeaseGrants},
		{"sign-in grant lifecycle", contractGrantLifecycle},
		{"device grant listed and revoked", contractDeviceGrantListedAndRevoked},
		{"refresh concurrent", contractRefreshConcurrent},
		{"revoke by token", contractRevokeToken},
		{"codes", contractCodes},
		{"device requests", contractDeviceRequests},
		{"device lockout", contractDeviceLockout},
		{"notes", contractNotesAC5},
		{"attempts", contractAttemptsAC5},
	}
	for _, st := range stores {
		t.Run(st.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					s := st.open(t)
					c := &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
					s.Now = c.now
					tc.test(t, s, c)
				})
			}
		})
	}
}

// AC3 (create, look up): an account keeps its first creation time.
func contractAccounts(t *testing.T, s *Store, c *clock) {
	if _, err := s.SaveAccount(Account{Subject: "x"}); err == nil {
		t.Error("account without a namespace accepted")
	}
	first, err := s.SaveAccount(Account{Namespace: "n", Subject: "s", Email: "a@x"})
	if err != nil || !first.Created.Equal(c.t) || !first.LastSignIn.Equal(c.t) {
		t.Fatalf("%+v %v", first, err)
	}
	c.t = c.t.Add(time.Hour)
	again, err := s.SaveAccount(Account{Namespace: "n", Subject: "s", Email: "b@x", EmailVerified: true})
	if err != nil || !again.Created.Equal(first.Created) || !again.LastSignIn.Equal(c.t) || again.Email != "b@x" || !again.EmailVerified {
		t.Fatalf("a second sign-in must keep Created and move LastSignIn: %+v %v", again, err)
	}
}

// AC3 (create, look up): the owner binding binds once, and the pending
// owner's binding is found by account and as the owner.
func contractBindings(t *testing.T, s *Store, _ *clock) {
	a, b := AccountKey("n", "a"), AccountKey("n", "b")
	if _, err := s.BindOwner("short", "bob"); err == nil {
		t.Error("bad account key accepted")
	}
	if _, ok, err := s.Owner(); ok || err != nil {
		t.Fatal("owner bound before any binding", ok, err)
	}
	if ok, err := s.BindOwner(a, "bob"); !ok || err != nil {
		t.Fatal("first binding refused", ok, err)
	}
	for name, try := range map[string][2]string{
		"second owner":       {b, "alice"},
		"same account again": {a, "alice"},
		"same principal":     {b, "bob"},
	} {
		if ok, err := s.BindOwner(try[0], try[1]); ok || err != nil {
			t.Errorf("%s: bound=%v err=%v", name, ok, err)
		}
	}
	owner, ok, err := s.Owner()
	if err != nil || !ok || owner.Principal != "bob" || owner.Account != a || !owner.Owner {
		t.Fatalf("%+v %v %v", owner, ok, err)
	}
	if got, ok, _ := s.Binding(a); !ok || got.Principal != "bob" {
		t.Error("binding not found by account", got)
	}
	if _, ok, err := s.Binding(b); ok || err != nil {
		t.Error("unbound account has a binding")
	}
	if _, ok, err := s.Binding("../etc/passwd"); ok || err != nil {
		t.Error("a malformed key must be treated as unbound")
	}
	if all, err := s.Bindings(); err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
}

// AC5: a super admin binds without becoming the owner, once per account and
// principal, and leaves the owner claim open.
func contractSuperAdminBindingsAC5(t *testing.T, s *Store, _ *clock) {
	a, b, c := AccountKey("n", "a"), AccountKey("n", "b"), AccountKey("n", "c")
	if _, err := s.BindSuperAdmin("short", "alice"); err == nil {
		t.Error("AC5: bad account key accepted")
	}
	if _, err := s.BindSuperAdmin(a, ""); err == nil {
		t.Error("AC5: empty principal accepted")
	}
	for name, try := range map[string][2]string{"first": {a, "alice"}, "second": {b, "carol"}} {
		if ok, err := s.BindSuperAdmin(try[0], try[1]); !ok || err != nil {
			t.Fatalf("AC5: %s super admin refused: bound=%v err=%v", name, ok, err)
		}
	}
	for name, try := range map[string][2]string{"same account": {a, "dave"}, "same principal": {c, "alice"}} {
		if ok, err := s.BindSuperAdmin(try[0], try[1]); ok || err != nil {
			t.Errorf("AC5: %s: bound=%v err=%v", name, ok, err)
		}
	}
	if _, ok, err := s.Owner(); ok || err != nil {
		t.Fatal("AC5: a super admin was bound as the owner", ok, err)
	}
	if got, ok, err := s.Binding(a); !ok || err != nil || got.Principal != "alice" || got.Owner {
		t.Fatalf("AC5: super admin binding %+v %v %v", got, ok, err)
	}
	if ok, err := s.BindOwner(c, "bob"); !ok || err != nil {
		t.Fatal("AC5: the owner claim was taken by super admins", ok, err)
	}
	if owner, ok, err := s.Owner(); !ok || err != nil || owner.Principal != "bob" {
		t.Fatalf("AC5: owner %+v %v %v", owner, ok, err)
	}
	if all, err := s.Bindings(); err != nil || len(all) != 3 {
		t.Fatal("AC5:", all, err)
	}
}

// AC3: the owner claim is bound once under concurrent attempts.
func contractOwnerConcurrent(t *testing.T, s *Store, _ *clock) {
	ownerClaimRace(t, []*Store{s})
}

// ownerClaimRace has 24 accounts claim the owner binding at once, spread
// over stores, and checks that exactly one binds.
func ownerClaimRace(t *testing.T, stores []*Store) {
	t.Helper()
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	start := make(chan struct{})
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok, err := stores[i%len(stores)].BindOwner(AccountKey("n", fmt.Sprint("acct", i)), fmt.Sprint("p", i%3))
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	all, err := stores[0].Bindings()
	if won != 1 || err != nil || len(all) != 1 || !all[0].Owner {
		t.Fatalf("concurrent owner claims: %d bound, bindings %+v %v", won, all, err)
	}
}

// AC3 (create, look up, expiry): access tokens authenticate their bound
// principal until they expire, and only their digest is stored.
func contractTokens(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "a")
	if _, err := s.IssueToken("bad", KindPerson, time.Hour); err == nil {
		t.Error("token for a malformed account issued")
	}
	tok, err := s.IssueToken(acct, KindPerson, time.Hour)
	if err != nil || !strings.HasPrefix(tok, AccessPrefix) || len(tok) != len(AccessPrefix)+64 {
		t.Fatal(tok, err)
	}
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrNotMember) {
		t.Fatalf("unbound account: %v", err)
	}
	if ok, err := s.BindOwner(acct, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if p, err := s.Authenticate(tok); err != nil || p != "bob" {
		t.Fatalf("bound account: %q %v", p, err)
	}
	grants, err := s.Tokens()
	if err != nil || len(grants) != 1 || grants[0].ID != digest(tok) || grants[0].Account != acct || grants[0].Kind != KindPerson ||
		!grants[0].Created.Equal(c.t) || !grants[0].Expires.Equal(c.t.Add(time.Hour)) {
		t.Fatalf("grants: %+v %v", grants, err)
	}
	for name, bad := range map[string]string{
		"empty":          "",
		"wrong prefix":   SessionPrefix + strings.Repeat("0", 64),
		"unknown secret": AccessPrefix + strings.Repeat("0", 64),
		"short":          AccessPrefix + "abc",
		"a session":      mustSession(t, s, acct),
	} {
		if _, err := s.Authenticate(bad); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.t = c.t.Add(time.Hour - time.Second)
	if _, err := s.Authenticate(tok); err != nil {
		t.Fatalf("a token a second before expiry: %v", err)
	}
	c.t = c.t.Add(time.Second) // exactly at expiry
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("expired token: %v", err)
	}
}

// AC3 (revoke): a revoked grant's token no longer authenticates; revoking
// twice, or an unknown ID, revokes nothing.
func contractRevoke(t *testing.T, s *Store, _ *clock) {
	acct := AccountKey("n", "a")
	if ok, err := s.BindOwner(acct, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	keep, _ := s.IssueToken(acct, KindPerson, time.Hour)
	tok, err := s.IssueDeviceToken(acct, "worker", "laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	revoked := grantOfToken(t, s, tok)
	if err := s.RevokeGrant(revoked); err != nil {
		t.Fatal("revoke:", err)
	}
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("a revoked token authenticated: %v", err)
	}
	if p, err := s.Authenticate(keep); err != nil || p != "bob" {
		t.Fatalf("revoking one token touched another: %q %v", p, err)
	}
	for name, id := range map[string]string{"again": revoked, "unknown": "grt_0000000000000000", "malformed": "../x"} {
		if err := s.RevokeGrant(id); !errors.Is(err, hub.ErrNoGrant) {
			t.Errorf("revoke %s: %v", name, err)
		}
	}
	if grants, err := s.Tokens(); err != nil || len(grants) != 1 || grants[0].ID != digest(keep) {
		t.Fatalf("grants after revoke: %+v %v", grants, err)
	}
}

// AC3 (create, look up, expiry): browser sessions.
func contractSessions(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "a")
	sess := mustSession(t, s, acct)
	if got, err := s.Session(sess); err != nil || got != acct {
		t.Fatal(got, err)
	}
	tok, _ := s.IssueToken(acct, KindPerson, time.Hour)
	if _, err := s.Session(tok); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("a bearer token must not be a session: %v", err)
	}
	if grants, _ := s.Tokens(); len(grants) != 1 {
		t.Fatalf("a session listed among access tokens: %+v", grants)
	}
	c.t = c.t.Add(SessionTTL)
	if _, err := s.Session(sess); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("expired session: %v", err)
	}
}

// AC3 (create, look up): a device grant acts as its principal on its host.
func contractDeviceGrants(t *testing.T, s *Store, _ *clock) {
	acct := AccountKey("n", "a")
	if _, err := s.IssueDeviceToken(acct, "", "h", time.Hour); err == nil {
		t.Error("device grant without a principal issued")
	}
	tok, err := s.IssueDeviceToken(acct, "worker", "build-1", DeviceGrantTTL)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.Authenticate(tok); err != nil || p != "worker" {
		t.Fatalf("device grant: %q %v", p, err)
	}
	grants, err := s.Tokens()
	if err != nil || len(grants) != 1 || grants[0].Kind != KindDevice || grants[0].Principal != "worker" || grants[0].Host != "build-1" {
		t.Fatalf("%+v %v", grants, err)
	}
}

// login-06 AC1, AC4: a lease credential is minted only from a device grant,
// is stored with its principal, item, epoch, dispatcher and host, and
// authenticates only where scopes are known (AuthenticateScoped); an
// unscoped surface refuses it with hub.ErrScoped.
func contractLeaseGrants(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "a")
	person, err := s.IssueToken(acct, KindPerson, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueLeaseToken(person, "claude", "sto_1", 3); err == nil {
		t.Error("a lease credential was minted from a person's sign-in")
	}
	dev, err := s.IssueDeviceToken(acct, "driver", "nuc", DeviceGrantTTL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueLeaseToken(dev, "claude", "sto_1", 0); err == nil {
		t.Error("a lease credential without an epoch was minted")
	}
	tok, err := s.IssueLeaseToken(dev, "claude", "sto_1", 3)
	if err != nil {
		t.Fatal(err)
	}
	p, scope, err := s.AuthenticateScoped(tok)
	if err != nil || p != "claude" || scope == nil || *scope != (hub.Scope{Item: "sto_1", Epoch: 3}) {
		t.Fatalf("scoped: %q %+v %v", p, scope, err)
	}
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrScoped) {
		t.Errorf("unscoped Authenticate of a lease credential: %v", err)
	}
	if p, scope, err := s.AuthenticateScoped(dev); err != nil || p != "driver" || scope != nil {
		t.Errorf("a device grant through AuthenticateScoped: %q %+v %v", p, scope, err)
	}
	grants, err := s.Tokens()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range grants {
		if g.Kind == KindLease {
			found = true
			if g.Principal != "claude" || g.Item != "sto_1" || g.Epoch != 3 || g.Dispatcher != "driver" || g.Host != "nuc" || g.Account != acct || !validKey(g.Parent) {
				t.Errorf("lease grant %+v", g)
			}
		}
	}
	if !found {
		t.Fatalf("no lease grant in %+v", grants)
	}
	// Revoking the driver's device grant ends the credentials minted from it.
	tok2, err := s.IssueLeaseToken(dev, "claude", "sto_1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeGrant(grantOfToken(t, s, dev)); err != nil {
		t.Fatalf("revoke the device grant: %v", err)
	}
	for _, bearer := range []string{tok, tok2} {
		if _, _, err := s.AuthenticateScoped(bearer); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("a lease credential outlived its revoked device grant: %v", err)
		}
	}
	dev2, err := s.IssueDeviceToken(acct, "driver", "nuc", DeviceGrantTTL)
	if err != nil {
		t.Fatal(err)
	}
	tok3, err := s.IssueLeaseToken(dev2, "claude", "sto_1", 3)
	if err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(LeaseGrantTTL)
	if _, _, err := s.AuthenticateScoped(tok3); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("a lease grant past its record's bound: %v", err)
	}
}

// AC3 (create, look up, revoke, expiry): an authorization code redeems
// once, before it expires.
func contractCodes(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "a")
	if _, err := s.IssueCode(Code{Account: "bad"}); err == nil {
		t.Error("code for a malformed account issued")
	}
	want := Code{Account: acct, ClientID: CLIClientID, RedirectURI: "http://127.0.0.1:1/callback", Resource: "https://x/v1", Challenge: "ch"}
	code, err := s.IssueCode(want)
	if err != nil || !strings.HasPrefix(code, CodePrefix) {
		t.Fatal(code, err)
	}
	got, err := s.RedeemCode(code)
	if err != nil || got.Account != acct || got.RedirectURI != want.RedirectURI || got.Resource != want.Resource ||
		got.Challenge != "ch" || got.ClientID != CLIClientID || !got.Expires.Equal(c.t.Add(CodeTTL)) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.RedeemCode(code); err == nil {
		t.Fatal("a code redeemed twice")
	}
	if _, err := s.RedeemCode("sdac_short"); err == nil {
		t.Fatal("a malformed code redeemed")
	}
	late, _ := s.IssueCode(want)
	c.t = c.t.Add(CodeTTL)
	if _, err := s.RedeemCode(late); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired code: %v", err)
	}
	if _, err := s.RedeemCode(late); err == nil || strings.Contains(err.Error(), "expired") {
		t.Fatalf("an expired code is spent too: %v", err)
	}
}

// AC3 (create, look up, expiry): device requests are created, polled,
// decided and expire.
func contractDeviceRequests(t *testing.T, s *Store, c *clock) {
	deviceRequestFlow(t, s, s, c)
}

// deviceRequestFlow adds requests through one store and polls and decides
// them through another (the same store, or another machine's).
func deviceRequestFlow(t *testing.T, a, b *Store, c *clock) {
	t.Helper()
	acct := AccountKey("n", "a")
	req := func(principal string) (string, string) {
		key := digest(fmt.Sprint("device", principal, c.t))
		code, err := a.addDevice(key, deviceRequest{Principal: principal, Host: "build-1", Expires: c.t.Add(DeviceRequestTTL), Interval: 5 * time.Second}, c.t)
		if err != nil || len(code) != 8 {
			t.Fatal(code, err)
		}
		return key, code
	}
	poll := func(s *Store, key string, want pollOutcome) deviceRequest {
		t.Helper()
		d, out, err := s.pollDevice(key, c.t)
		if err != nil || out != want {
			t.Fatalf("poll: %v, want %v (%v)", out, want, err)
		}
		return d
	}
	keys := []string{"session:x", "account:" + acct}

	approved, code := req("worker")
	poll(b, approved, pollPending)
	c.t = c.t.Add(time.Second)
	if d := poll(b, approved, pollSlowDown); d.Interval != 10*time.Second {
		t.Fatalf("slow_down must grow the interval: %v", d.Interval)
	}
	c.t = c.t.Add(10 * time.Second)
	poll(a, approved, pollPending)
	locked, d, found, err := b.tryUserCode(keys, code, c.t, func(d *deviceRequest) bool {
		d.State, d.Account, d.Granted = deviceApproved, acct, d.Principal
		return true
	})
	if err != nil || !locked.IsZero() || !found || d.Host != "build-1" || d.Principal != "worker" || d.UserCode != code {
		t.Fatalf("approve: %v %+v %v %v", locked, d, found, err)
	}
	if _, _, found, _ := b.tryUserCode(keys, code, c.t, func(*deviceRequest) bool { return false }); found {
		t.Fatal("a decided request is still pending")
	}
	if d := poll(a, approved, pollApproved); d.Account != acct || d.Granted != "worker" || d.Host != "build-1" {
		t.Fatalf("approved: %+v", d)
	}
	poll(b, approved, pollUnknown) // it grants once

	denied, code := req("")
	b.tryUserCode(keys, code, c.t, func(d *deviceRequest) bool { d.State = deviceDenied; return true })
	poll(a, denied, pollDenied)
	poll(a, denied, pollUnknown)

	looked, code := req("")
	if _, _, found, _ := b.tryUserCode(keys, code, c.t, func(*deviceRequest) bool { return false }); !found {
		t.Fatal("lookup")
	}
	poll(a, looked, pollPending) // a lookup without a decision changes nothing
	c.t = c.t.Add(DeviceRequestTTL)
	if _, _, found, _ := b.tryUserCode(keys, code, c.t, func(*deviceRequest) bool { return true }); found {
		t.Fatal("an expired request found by its code")
	}
	poll(a, looked, pollExpired)
	poll(a, looked, pollUnknown)
	poll(a, digest("never"), pollUnknown)
}

// AC3: device code lockout after 5 wrong attempts, per browser session and
// per account, for DeviceLockout.
func contractDeviceLockout(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("n", "a")
	key := digest("device")
	code, err := s.addDevice(key, deviceRequest{Host: "h", Expires: c.t.Add(time.Hour), Interval: time.Second}, c.t)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"session:one", "account:" + acct}
	never := func(*deviceRequest) bool { t.Fatal("a wrong code decided"); return false }
	for i := range DeviceMaxFailures {
		wrong := "BBBBBBB" + string(userCodeAlphabet[i+1])
		if wrong == code {
			wrong = "CCCCCCCC"
		}
		locked, _, found, err := s.tryUserCode(keys, wrong, c.t, never)
		if err != nil || found || !locked.IsZero() {
			t.Fatalf("wrong code %d: %v %v %v", i+1, locked, found, err)
		}
	}
	c.t = c.t.Add(time.Minute)
	// The right code is refused while locked, for the session and, through
	// the account, for another session of the same person.
	for _, k := range [][]string{keys, {"session:two", "account:" + acct}} {
		locked, _, found, err := s.tryUserCode(k, code, c.t, func(*deviceRequest) bool { return false })
		if err != nil || found || !locked.Equal(c.t.Add(DeviceLockout-time.Minute)) {
			t.Fatalf("after %d wrong codes: locked=%v found=%v %v", DeviceMaxFailures, locked, found, err)
		}
	}
	// Another person is not locked out.
	if locked, _, found, _ := s.tryUserCode([]string{"session:three", "account:other"}, code, c.t, func(*deviceRequest) bool { return false }); !locked.IsZero() || !found {
		t.Fatal("another account locked out")
	}
	c.t = c.t.Add(DeviceLockout)
	if locked, _, found, err := s.tryUserCode(keys, code, c.t, func(*deviceRequest) bool { return false }); !locked.IsZero() || !found || err != nil {
		t.Fatalf("after the lockout: %v %v %v", locked, found, err)
	}
	// Fewer than 5 wrong codes lapse after DeviceLockout.
	for range DeviceMaxFailures - 1 {
		s.tryUserCode(keys, "", c.t, never)
	}
	c.t = c.t.Add(DeviceLockout)
	s.tryUserCode(keys, "", c.t, never)
	if locked, _, _, _ := s.tryUserCode(keys, code, c.t, func(*deviceRequest) bool { return false }); !locked.IsZero() {
		t.Fatal("lapsed wrong codes still counted")
	}
}

// AC3: at most maxPendingDevices requests wait at once.
func TestStoreContractDeviceLimit(t *testing.T) {
	for _, st := range stores {
		t.Run(st.name, func(t *testing.T) {
			s := st.open(t)
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			for i := range maxPendingDevices {
				if _, err := s.addDevice(digest(fmt.Sprint(i)), deviceRequest{Host: "h", Expires: now.Add(time.Minute)}, now); err != nil {
					t.Fatal(i, err)
				}
			}
			if _, err := s.addDevice(digest("one more"), deviceRequest{Host: "h", Expires: now.Add(time.Minute)}, now); !errors.Is(err, errTooManyDevices) {
				t.Fatalf("request %d: %v", maxPendingDevices+1, err)
			}
			// A minute past their expiry, waiting requests are dropped.
			later := now.Add(2 * time.Minute)
			if _, err := s.addDevice(digest("one more"), deviceRequest{Host: "h", Expires: later.Add(time.Minute)}, later); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// grantOfToken is the grant id the access token tok names.
func grantOfToken(t *testing.T, s *Store, tok string) string {
	t.Helper()
	all, err := s.Tokens()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r.ID == digest(tok) && r.GrantID != "" {
			return r.GrantID
		}
	}
	t.Fatalf("no grant names token %s", digest(tok))
	return ""
}
