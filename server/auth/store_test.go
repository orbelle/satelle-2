package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "auth"))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s.Now = c.now
	return s, c
}

func TestOpenCreatesPrivateDirectories(t *testing.T) {
	s, _ := newStore(t)
	for _, sub := range []string{"accounts", "bindings", "tokens", "sessions"} {
		fi, err := os.Stat(filepath.Join(s.Dir, sub))
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", sub, fi, err)
		}
	}
}

func TestSaveAccount(t *testing.T) {
	s, c := newStore(t)
	if _, err := s.SaveAccount(Account{Subject: "x"}); err == nil {
		t.Error("account without a namespace accepted")
	}
	if _, err := s.SaveAccount(Account{Namespace: "n"}); err == nil {
		t.Error("account without a subject accepted")
	}
	first, err := s.SaveAccount(Account{Namespace: "n", Subject: "s", Email: "a@x"})
	if err != nil || !first.Created.Equal(c.t) || !first.LastSignIn.Equal(c.t) {
		t.Fatalf("%+v %v", first, err)
	}
	c.t = c.t.Add(time.Hour)
	again, err := s.SaveAccount(Account{Namespace: "n", Subject: "s", Email: "b@x"})
	if err != nil || !again.Created.Equal(first.Created) || !again.LastSignIn.Equal(c.t) || again.Email != "b@x" {
		t.Fatalf("a second sign-in must keep Created and move LastSignIn: %+v %v", again, err)
	}
	if AccountKey("n", "s") == AccountKey("ns", "") || AccountKey("n", "s") != first.Key() {
		t.Error("account keys must separate namespace from subject")
	}
}

func TestBindOwner(t *testing.T) {
	s, _ := newStore(t)
	a, b := AccountKey("n", "a"), AccountKey("n", "b")
	if _, err := s.BindOwner("short", "bob"); err == nil {
		t.Error("bad account key accepted")
	}
	if _, err := s.BindOwner(a, ""); err == nil {
		t.Error("empty principal accepted")
	}
	if _, ok, err := s.Owner(); ok || err != nil {
		t.Fatal("owner bound before any binding", ok, err)
	}
	if ok, err := s.BindOwner(a, "bob"); !ok || err != nil {
		t.Fatal("first binding refused", ok, err)
	}
	for name, acct := range map[string]string{"second owner": b, "same account again": a} {
		if ok, err := s.BindOwner(acct, "alice"); ok || err != nil {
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

func TestTokensAndSessions(t *testing.T) {
	s, c := newStore(t)
	acct := AccountKey("n", "a")
	if _, err := s.IssueToken("bad", "cli", time.Hour); err == nil {
		t.Error("token for a malformed account issued")
	}
	tok, err := s.IssueToken(acct, "cli", time.Hour)
	if err != nil || !strings.HasPrefix(tok, AccessPrefix) || len(tok) != len(AccessPrefix)+64 {
		t.Fatal(tok, err)
	}
	// Only a digest of the secret is stored.
	files, _ := filepath.Glob(filepath.Join(s.Dir, "tokens", "*"))
	if len(files) != 1 || strings.Contains(files[0], tok) {
		t.Fatal("token stored under its secret:", files)
	}
	data, _ := os.ReadFile(files[0])
	if strings.Contains(string(data), tok) {
		t.Fatal("token secret written to disk")
	}

	// A live token of an unbound account is not a member.
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrNotMember) {
		t.Fatalf("unbound account: %v", err)
	}
	if ok, err := s.BindOwner(acct, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if p, err := s.Authenticate(tok); err != nil || p != "bob" {
		t.Fatalf("bound account: %q %v", p, err)
	}
	for name, bad := range map[string]string{
		"empty":           "",
		"wrong prefix":    SessionPrefix + strings.Repeat("0", 64),
		"unknown secret":  AccessPrefix + strings.Repeat("0", 64),
		"short":           AccessPrefix + "abc",
		"a session token": mustSession(t, s, acct),
	} {
		if _, err := s.Authenticate(bad); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.t = c.t.Add(time.Hour) // exactly at expiry
	if _, err := s.Authenticate(tok); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("expired token: %v", err)
	}

	sess := mustSession(t, s, acct)
	if got, err := s.Session(sess); err != nil || got != acct {
		t.Fatal(got, err)
	}
	if _, err := s.Session(tok); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("a bearer token must not be a session: %v", err)
	}
	c.t = c.t.Add(SessionTTL)
	if _, err := s.Session(sess); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Fatalf("expired session: %v", err)
	}
}

func mustSession(t *testing.T, s *Store, acct string) string {
	t.Helper()
	sess, err := s.StartSession(acct)
	if err != nil || !strings.HasPrefix(sess, SessionPrefix) {
		t.Fatal(sess, err)
	}
	return sess
}

// Story 02 AC3, AC4: a grant's refresh token rotates once, reuse revokes
// the grant, and a grant whose tokens have all lapsed is no longer listed.
func contractGrantLifecycle(t *testing.T, s *Store, c *clock) {
	acct := AccountKey("ns", "sub")
	p, err := s.IssueGrant(acct, "person", "host\x00name")
	if err != nil {
		t.Fatal(err)
	}
	if p.Grant.Host != "hostname" || !strings.HasPrefix(p.Grant.ID, GrantPrefix) {
		t.Errorf("grant %+v", p.Grant)
	}
	next, err := s.Refresh(p.RefreshToken)
	if err != nil || next.Grant.ID != p.Grant.ID {
		t.Fatalf("AC3: refresh: %v", err)
	}
	if _, err := s.Refresh(p.RefreshToken); !errors.Is(err, ErrRefreshReused) {
		t.Errorf("AC3: reuse: %v", err)
	}
	if _, err := s.Refresh(next.RefreshToken); !errors.Is(err, ErrUnknownRefresh) {
		t.Errorf("AC3: the live token of a revoked grant: %v", err)
	}
	if _, err := s.Authenticate(next.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC3: an access token of a revoked grant: %v", err)
	}
	// A grant left alone for 30 days lapses and is pruned from the list.
	if _, err := s.IssueGrant(acct, "person", ""); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Grants(); len(g) != 1 {
		t.Fatalf("grants %+v", g)
	}
	c.t = c.t.Add(RefreshIdle + time.Second)
	if g, err := s.Grants(); err != nil || len(g) != 0 {
		t.Errorf("AC4: a lapsed grant is listed: %v %+v", err, g)
	}
	if err := s.RevokeGrant("grt_0000000000000000"); !errors.Is(err, hub.ErrNoGrant) {
		t.Errorf("unknown grant: %v", err)
	}
}

// Story 02 AC7 with story 05's device grants: a device grant is a grant
// like any sign-in, listed as the principal it acts as (not its approving
// account's binding) with its host label, and revoking it refuses its token.
func contractDeviceGrantListedAndRevoked(t *testing.T, s *Store, _ *clock) {
	bob := AccountKey("ns", "bob")
	if ok, err := s.BindOwner(bob, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	token, err := s.IssueDeviceToken(bob, "worker", "nuc-agents", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if p, kind, scope, err := s.AuthenticateKind(token); err != nil || p != "worker" || kind != KindDevice || scope != nil {
		t.Fatalf("device token: %q %q %v %v", p, kind, scope, err)
	}
	all, err := s.ListGrants()
	if err != nil || len(all) != 1 {
		t.Fatalf("AC7: grants %+v %v", all, err)
	}
	if g := all[0]; g.Principal != "worker" || g.Kind != KindDevice || g.Host != "nuc-agents" || !strings.HasPrefix(g.ID, GrantPrefix) {
		t.Errorf("AC7: device grant listed as %+v", g)
	}
	if err := s.RevokeGrant(all[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(token); !errors.Is(err, hub.ErrUnauthenticated) {
		t.Errorf("AC7: a revoked device grant's token: %v", err)
	}
}

// Story 02 AC2, AC3: of concurrent redemptions of one refresh token, one
// rotates it and every other is detected as reuse, revoking the grant.
func contractRefreshConcurrent(t *testing.T, s *Store, _ *clock) {
	first, err := s.IssueGrant(AccountKey("ns", "sub"), KindPerson, "")
	if err != nil {
		t.Fatal(err)
	}
	unrotated, seen := 0, 0
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, ok, err := s.b.rotateRefresh(digest(first.RefreshToken), s.now().UTC())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				t.Error(err)
			case ok && r.Rotated.IsZero():
				unrotated++
			case ok:
				seen++
			}
		}()
	}
	close(start)
	wg.Wait()
	if unrotated != 1 || seen != 7 {
		t.Fatalf("AC3: %d redemptions saw the refresh token unrotated and %d saw it rotated, want 1 and 7", unrotated, seen)
	}
	if _, err := s.b.revokeSignIn(first.Grant.ID); err != nil {
		t.Fatal(err)
	}

	p, err := s.IssueGrant(AccountKey("ns", "sub"), KindPerson, "")
	if err != nil {
		t.Fatal(err)
	}
	var pairs []TokenPair
	refused := 0
	start = make(chan struct{})
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			pair, err := s.Refresh(p.RefreshToken)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				pairs = append(pairs, pair)
			case errors.Is(err, ErrRefreshReused), errors.Is(err, ErrUnknownRefresh):
				refused++
			default:
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(pairs) > 1 || len(pairs)+refused != 8 {
		t.Fatalf("AC3: %d rotations and %d refusals of one refresh token, want at most 1 and the rest refused", len(pairs), refused)
	}
	if g, err := s.Grants(); err != nil || len(g) != 0 {
		t.Errorf("AC3: reuse left the grant live: %+v %v", g, err)
	}
	for _, pair := range pairs {
		if _, err := s.Authenticate(pair.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC3: the rotated access token outlived the reuse: %v", err)
		}
		if _, err := s.Refresh(pair.RefreshToken); err == nil {
			t.Error("AC3: the rotated refresh token outlived the reuse")
		}
	}
}

// Story 02 AC5: revoking either token of a grant (RFC 7009) ends the whole
// grant; an unknown token revokes nothing.
func contractRevokeToken(t *testing.T, s *Store, _ *clock) {
	acct := AccountKey("ns", "sub")
	if ok, err := s.BindOwner(acct, "bob"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, which := range []string{"access", "refresh"} {
		p, err := s.IssueGrant(acct, KindPerson, "laptop")
		if err != nil {
			t.Fatal(err)
		}
		tok := p.AccessToken
		if which == "refresh" {
			tok = p.RefreshToken
		}
		if ok, err := s.RevokeToken(tok); !ok || err != nil {
			t.Fatalf("AC5: revoke by %s token: %v %v", which, ok, err)
		}
		if _, err := s.Authenticate(p.AccessToken); !errors.Is(err, hub.ErrUnauthenticated) {
			t.Errorf("AC5: access token after revoking by %s token: %v", which, err)
		}
		if _, err := s.Refresh(p.RefreshToken); !errors.Is(err, ErrUnknownRefresh) {
			t.Errorf("AC5: refresh token after revoking by %s token: %v", which, err)
		}
	}
	for _, unknown := range []string{AccessPrefix + strings.Repeat("0", 64), RefreshPrefix + strings.Repeat("0", 64), "junk"} {
		if ok, err := s.RevokeToken(unknown); ok || err != nil {
			t.Errorf("AC5: unknown token %q revoked %v %v", unknown, ok, err)
		}
	}
}
