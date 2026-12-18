package hub

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// bearers is a fixture Authenticator: bearer to principal, "" for an
// account bound to no principal.
type bearers map[string]string

func (b bearers) Authenticate(bearer string) (string, error) {
	p, ok := b[bearer]
	if !ok {
		return "", ErrUnauthenticated
	}
	if p == "" {
		return "", ErrNotMember
	}
	return p, nil
}

var claimBearers = bearers{"owner-token": "bob", "carol-token": "carol", "stranger-token": ""}

type claimFixture struct {
	t      *testing.T
	volume string
	claim  *Claim
	srv    *httptest.Server
	owner  string
}

func newClaim(t *testing.T, tokenFiles bool) *claimFixture {
	t.Helper()
	x := &claimFixture{t: t, volume: t.TempDir(), owner: "bob"}
	// The sign-in store and lost+found never make a volume non-empty.
	for _, d := range []string{AuthDir + "/bindings", "lost+found"} {
		if err := os.MkdirAll(filepath.Join(x.volume, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	c, err := NewClaim(x.volume, claimBearers, func() (string, error) { return x.owner, nil }, tokenFiles, Server{})
	if err != nil {
		t.Fatal(err)
	}
	x.claim = c
	x.srv = httptest.NewServer(c)
	t.Cleanup(x.srv.Close)
	return x
}

func (x *claimFixture) do(method, path, bearer string, body []byte) (int, Reply) {
	x.t.Helper()
	req, _ := http.NewRequest(method, x.srv.URL+path, bytes.NewReader(body))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep
}

// archive is a seed archive of f: state.json, blobs and, withTokens, the
// token files (one of which must be actor's).
func archive(t *testing.T, f *factory.Factory, actor string, withTokens bool) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	if err := export(w, f, actor, withTokens); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), fmt.Sprintf("/v1/seed/sha256:%x", sha256.Sum256(buf.Bytes()))
}

func ownedBy(t *testing.T, owner string) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: owner})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func sqliteOwnedBy(t *testing.T, owner string) *factory.Factory {
	t.Helper()
	was := factory.SQLiteRuntimes
	factory.SQLiteRuntimes = true
	defer func() { factory.SQLiteRuntimes = was }()
	project := filepath.Join(t.TempDir(), ".satelle")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"test\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(filepath.Join(project, "runtime"), "test", factory.Owner{Name: owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.Dir, factory.LedgerDB)); err != nil {
		t.Fatalf("not a SQLite ledger: %v", err)
	}
	return f
}

func stores(t *testing.T, test func(t *testing.T, owned func(*testing.T, string) *factory.Factory)) {
	t.Run("file", func(t *testing.T) { test(t, ownedBy) })
	t.Run("sqlite", func(t *testing.T) { test(t, sqliteOwnedBy) })
}

// AC1 and AC2: while the volume awaits its owner every /v1 route but seed
// and init answers 503 awaiting owner; seed and init answer 401 without a
// valid bearer and 403 to any account but the pending owner.
func TestClaimAwaitsOwner(t *testing.T) {
	x := newClaim(t, false)
	for _, r := range []struct{ method, path, bearer string }{
		{"GET", "/v1/snapshot", ""},
		{"GET", "/v1/snapshot", "owner-token"},
		{"GET", "/v1/events?after=0", "owner-token"},
		{"POST", "/v1/command", "owner-token"},
		{"GET", "/v1/blobs/sha256:" + strings.Repeat("0", 64), "carol-token"},
		{"PUT", "/v1/seed", "owner-token"},
		{"GET", "/v1/init", "owner-token"},
	} {
		if code, rep := x.do(r.method, r.path, r.bearer, nil); code != 503 || rep.Error != "awaiting owner" {
			t.Errorf("AC1: %s %s = %d %q, want 503 awaiting owner", r.method, r.path, code, rep.Error)
		}
	}
	for _, r := range []struct{ method, path string }{{"GET", "/v1/seed"}, {"POST", "/v1/seed/sha256:" + strings.Repeat("0", 64)}, {"POST", InitPath}} {
		for bearer, want := range map[string]int{"": 401, "garbage": 401, "stranger-token": 403, "carol-token": 403} {
			if code, rep := x.do(r.method, r.path, bearer, []byte("{}")); code != want {
				t.Errorf("AC2: %s %s as %q = %d %q, want %d", r.method, r.path, bearer, code, rep.Error, want)
			}
		}
	}
	if code, rep := x.do("GET", "/v1/seed", "owner-token", nil); code != 200 || rep.Principal != "bob" {
		t.Fatalf("AC2: the pending owner's seed check: %d %+v", code, rep)
	}
	// No pending owner bound yet: nobody seeds.
	x.owner = ""
	if code, _ := x.do("GET", "/v1/seed", "owner-token", nil); code != 403 {
		t.Errorf("AC2: seed check with no pending owner: %d", code)
	}
	if x.claim.Ready() {
		t.Fatal("ready before a seed")
	}
	if err := Empty(x.volume); err != nil {
		t.Fatalf("AC2: auth/ and lost+found make the volume non-empty: %v", err)
	}
}

// AC3 (hub): a sign-in seed carries no tokens/; the hub accepts it only if
// the pending owner is a person with role owner on the seeded ledger, and
// refuses a tokens/ entry unless started with --token-files. AC5: seeding
// never reopens.
func TestClaimSeedRules(t *testing.T) {
	stores(t, func(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
		x := newClaim(t, false)
		other := owned(t, "alice")
		body, path := archive(t, other, "alice", false)
		if code, rep := x.do("POST", path, "owner-token", body); code != 409 || !strings.Contains(rep.Error, `pending owner "bob"`) {
			t.Errorf("AC3: a ledger not owned by the pending owner: %d %q", code, rep.Error)
		}
		f := owned(t, "alice")
		if err := f.AddPrincipal("alice", "bob", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
			t.Fatal(err)
		}
		body, path = archive(t, f, "alice", false)
		if code, _ := x.do("POST", path, "owner-token", body); code != 409 {
			t.Errorf("AC3: the pending owner without role owner: %d", code)
		}
		f = owned(t, "bob")
		if _, err := AddToken(f, "bob", "bob"); err != nil {
			t.Fatal(err)
		}
		body, path = archive(t, f, "bob", true)
		if code, rep := x.do("POST", path, "owner-token", body); code != 409 || !strings.Contains(rep.Error, "--token-files") {
			t.Errorf("AC3: tokens/ accepted without --token-files: %d %q", code, rep.Error)
		}
		if _, err := os.Stat(filepath.Join(x.volume, "authority")); !os.IsNotExist(err) {
			t.Fatalf("a refused seed published authority/: %v", err)
		}
		body, path = archive(t, f, "bob", false)
		if bytes.Contains(body, []byte("tokens/")) {
			t.Fatal("AC3: the sign-in archive carries tokens/")
		}
		code, rep := x.do("POST", path, "owner-token", body)
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if code != 200 || rep.Position != At(s) || !x.claim.Ready() {
			t.Fatalf("AC3: seed: %d %+v", code, rep)
		}
		if entries, _ := os.ReadDir(filepath.Join(x.volume, "authority", "tokens")); len(entries) != 0 {
			t.Errorf("AC3: token files on the seeded volume: %v", entries)
		}
		for _, p := range []string{"/v1/seed", InitPath} {
			if code, _ := x.do("POST", p, "owner-token", []byte("{}")); code != 404 {
				t.Errorf("AC5: %s after the seed: %d", p, code)
			}
		}
		if _, err := NewClaim(x.volume, claimBearers, func() (string, error) { return "bob", nil }, false, Server{}); err == nil {
			t.Error("AC5: a seeded volume was claimed again")
		}
	})
}

// AC3 (hub): with --token-files a seed may carry token files, which then
// authenticate as before.
func TestClaimSeedWithTokenFiles(t *testing.T) {
	stores(t, func(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
		x := newClaim(t, true)
		f := owned(t, "bob")
		token, err := AddToken(f, "bob", "bob")
		if err != nil {
			t.Fatal(err)
		}
		body, path := archive(t, f, "bob", true)
		if code, rep := x.do("POST", path, "owner-token", body); code != 200 {
			t.Fatalf("AC3: seed with token files under --token-files: %d %q", code, rep.Error)
		}
		if p, err := (TokenFiles{Dir: x.claim.Factory().Dir}).Authenticate(token); err != nil || p != "bob" {
			t.Errorf("AC3: imported token file: %q %v", p, err)
		}
	})
}

// AC4 (hub): init starts a blank schema 3 ledger owned by the pending owner
// with roles owner, operator and intake; it never reopens.
func TestClaimInit(t *testing.T) {
	x := newClaim(t, false)
	if code, _ := x.do("POST", InitPath, "owner-token", []byte(`{"name":"a\u0000b"}`)); code != 409 {
		t.Errorf("init with a control character in the name: %d", code)
	}
	code, rep := x.do("POST", InitPath, "owner-token", []byte(`{"name":"press"}`))
	if code != 200 || rep.Principal != "bob" {
		t.Fatalf("AC4: init: %d %+v", code, rep)
	}
	s, err := x.claim.Factory().Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p := s.Authority["bob"]
	if !s.Blank || s.Schema != factory.Schema || len(s.Authority) != 1 || !p.Person || strings.Join(p.Roles, ",") != "owner,operator,intake" {
		t.Fatalf("AC4: initialised ledger: blank %v schema %d authority %+v", s.Blank, s.Schema, s.Authority)
	}
	if rep.Position != At(s) || s.Events[0].Operation != "init" || !strings.Contains(s.Events[0].Subject, "press") {
		t.Errorf("AC4: init position or event: %+v %+v", rep.Position, s.Events[0])
	}
	if code, _ := x.do("POST", InitPath, "owner-token", []byte(`{}`)); code != 404 {
		t.Errorf("AC5: init reopened: %d", code)
	}
	if code, rep := x.do("GET", "/v1/snapshot", "owner-token", nil); code != 200 || rep.State == nil {
		t.Errorf("AC4: snapshot after init: %d %q", code, rep.Error)
	}
}

// AC6: token-file mode (satelle hub serve) still refuses a volume holding
// auth/, as it always did; only sign-in mode ignores it.
func TestTokenFileEmptinessUnchanged(t *testing.T) {
	volume := t.TempDir()
	if err := os.Mkdir(filepath.Join(volume, AuthDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := EmptyVolume(volume, strings.Repeat("d", 64), Server{}); err == nil {
		t.Error("AC6: token-file mode ignored auth/")
	}
	if err := Empty(volume); err != nil {
		t.Errorf("sign-in mode counts auth/: %v", err)
	}
	if err := os.WriteFile(filepath.Join(volume, "stray"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Empty(volume); err == nil {
		t.Error("a stray file counted as empty")
	}
}

type lapsingDevice struct{ lookups atomic.Int32 }

func (l *lapsingDevice) lapsed() bool { return l.lookups.Add(1) > 1 }

func (l *lapsingDevice) Authenticate(bearer string) (string, error) {
	if l.lapsed() {
		return "", ErrUnauthenticated
	}
	return "bob", nil
}

func (l *lapsingDevice) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	if l.lapsed() {
		return "", "", nil, ErrUnauthenticated
	}
	return "bob", KindDevice, nil, nil
}

func (l *lapsingDevice) AuthenticateGrant(bearer string) (SeedGrant, error) {
	if l.lapsed() {
		return SeedGrant{}, ErrUnauthenticated
	}
	return SeedGrant{ID: "dev_1", Kind: KindDevice, Principal: "bob", Approver: "bob"}, nil
}

func TestAC2ClaimRefusesADeviceGrantThatLapsesAfterItsOneLookup(t *testing.T) {
	volume := t.TempDir()
	auth := &lapsingDevice{}
	c, err := NewClaim(volume, auth, func() (string, error) { return "bob", nil }, false, Server{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest("GET", srv.URL+"/v1/seed", nil)
	req.Header.Set("Authorization", "Bearer device-token")
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(rep.Error, "device credential") {
		t.Fatalf("a device grant lapsing between lookups was not refused: %d %q", resp.StatusCode, rep.Error)
	}
}

func TestAC2ClaimRefusesTheOwnersLeaseCredentialOnEverySeedRoute(t *testing.T) {
	auth := scopedBearers{bearers: claimBearers, scopes: map[string]Scope{"owner-token": {Item: "sto_1", Epoch: 1}}}
	c, err := NewClaim(t.TempDir(), auth, func() (string, error) { return "bob", nil }, false, Server{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	for _, route := range []struct{ method, path string }{
		{"GET", InfoPath},
		{"GET", "/v1/seed"},
		{"POST", "/v1/seed/sha256:" + strings.Repeat("0", 64)},
		{"POST", InitPath},
	} {
		req, _ := http.NewRequest(route.method, srv.URL+route.path, strings.NewReader(`{"name":"test"}`))
		req.Header.Set("Authorization", "Bearer owner-token")
		req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var rep Reply
		_ = json.NewDecoder(resp.Body).Decode(&rep)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || rep.Error != ErrScoped.Error() {
			t.Fatalf("%s %s accepted the owner's lease credential: %d %q", route.method, route.path, resp.StatusCode, rep.Error)
		}
	}
	if c.ready.Load() {
		t.Fatal("a lease credential claimed the volume")
	}
}
