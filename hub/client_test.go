package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// AC2: a 401 on a call whose body is a rewindable closer (the seed upload's
// *os.File) refreshes once and resends the whole body: http.Client.Do must
// not close the file on the first attempt.
func TestRefreshRetryKeepsReadSeekCloserBody(t *testing.T) {
	const payload = "seed tarball bytes"
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Header.Get("Authorization")+" "+string(b))
		status := 200
		if r.Header.Get("Authorization") != "Bearer fresh" {
			status = 401
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(Reply{Protocol: Protocol, Principal: "bob"})
	}))
	defer srv.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "body"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	var refreshes atomic.Int32
	c := &Client{url: srv.URL, http: srv.Client(), token: "stale", refresh: func(ctx context.Context, failed string) (string, error) {
		refreshes.Add(1)
		return "fresh", nil
	}}
	var body io.ReadSeekCloser = file
	rep, err := c.call(t.Context(), "POST", "/v1/seed/sha256:00", body, nil)
	if err != nil || rep.Principal != "bob" {
		t.Fatalf("AC2: retry with a ReadSeekCloser body: %v %+v", err, rep)
	}
	if n := refreshes.Load(); n != 1 {
		t.Errorf("AC2: %d refreshes, want 1", n)
	}
	want := []string{"Bearer stale " + payload, "Bearer fresh " + payload}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("AC2: hub received %q, want %q", got, want)
	}
}

// kinded is a sign-in authenticator that reports its credential kind at
// authentication, as server/auth.Store does.
type kinded struct{ principal, kind string }

func (a kinded) Authenticate(bearer string) (string, error) {
	p, _, _, err := a.AuthenticateKind(bearer)
	return p, err
}

func (a kinded) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	if bearer != "sat_live" {
		return "", "", nil, ErrUnauthenticated
	}
	return a.principal, a.kind, nil, nil
}

// noKind is an authenticator that cannot report a credential kind.
type noKind struct{ principal string }

func (a noKind) Authenticate(string) (string, error) { return a.principal, nil }

type staticGrants struct{ all []GrantInfo }

func (g staticGrants) ListGrants() ([]GrantInfo, error)      { return g.all, nil }
func (g staticGrants) RevokeGrant(string) error              { return nil }
func (g staticGrants) ReleaseGrant(string) ([]string, error) { return nil, nil }

// AC6, AC7: the credential kind of whoami and the /v1/grants lease check
// come from authentication itself, so a lease credential acting for a
// person never reads as a token file; an authenticator that reports no kind
// is refused at /v1/grants (fail closed).
func TestCredentialKindFromAuthentication(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	grants := staticGrants{all: []GrantInfo{{ID: "g1", Principal: "bob", Kind: KindPerson}}}
	get := func(auth Authenticator, path string) (int, Reply) {
		srv := httptest.NewServer(Server{Factory: f, Auth: auth, Grants: grants})
		defer srv.Close()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer sat_live")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rep Reply
		_ = json.NewDecoder(resp.Body).Decode(&rep)
		return resp.StatusCode, rep
	}
	lease := Chain{kinded{principal: "bob", kind: KindLease}}
	if code, rep := get(lease, "/v1/whoami"); code != 200 || rep.Identity == nil || rep.Identity.Credential != KindLease {
		t.Errorf("AC6: whoami of a lease credential: %d %+v", code, rep.Identity)
	}
	if code, _ := get(lease, "/v1/grants"); code != 403 {
		t.Errorf("AC7: a lease credential listed grants: %d", code)
	}
	if code, rep := get(noKind{principal: "bob"}, "/v1/whoami"); code != 200 || rep.Identity == nil || rep.Identity.Credential != "unknown" {
		t.Errorf("AC6: whoami of a credential of unknown kind: %d %+v", code, rep.Identity)
	}
	if code, _ := get(noKind{principal: "bob"}, "/v1/grants"); code != 403 {
		t.Errorf("AC7: a credential of unknown kind listed grants: %d", code)
	}
	person := Chain{kinded{principal: "bob", kind: KindPerson}}
	if code, rep := get(person, "/v1/grants"); code != 200 || len(rep.Grants) != 1 {
		t.Errorf("AC7: a person's sign-in listing grants: %d %+v", code, rep.Grants)
	}
}
