package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

// Story 02: refresh token
// rotation, server-side revocation, whoami and hub grants.

// pair signs in as id through the CLI flow and returns its token reply.
func (e *env) pair(id oidctest.Identity) (access, refresh string) {
	e.t.Helper()
	status, out := e.redeem(e.tokenForm(e.code(id)))
	access, _ = out["access_token"].(string)
	refresh, _ = out["refresh_token"].(string)
	if status != 200 || access == "" || refresh == "" {
		e.t.Fatalf("token: %d %v", status, out)
	}
	return access, refresh
}

func (e *env) refreshForm(refresh string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {"satelle-cli"}, "resource": {e.ts.URL + "/v1"}}
}

// at moves satelle-server's token clock by d (until the test ends).
func (e *env) at(d time.Duration) { e.clock.Store(int64(d)) }

func (e *env) grantRecords() []auth.GrantRecord {
	e.t.Helper()
	all, err := e.srv.Store.Grants()
	if err != nil {
		e.t.Fatal(err)
	}
	return all
}

func digestOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hexDigest(sum[:])
}

// signedInHome points hubs.toml at a fresh $XDG_CONFIG_HOME and saves a
// person entry for bob's sign-in, returning the entry.
func (e *env) signedInHome(id oidctest.Identity, principal string) hub.Credential {
	e.t.Helper()
	e.t.Setenv("XDG_CONFIG_HOME", e.t.TempDir())
	access, refresh := e.pair(id)
	c := hub.Credential{Resource: e.ts.URL + "/v1", Principal: principal, Kind: hub.KindPerson, AccessToken: access, RefreshToken: refresh, Expires: time.Now().Add(time.Hour).UTC().Truncate(time.Second)}
	if err := hub.SaveCredential(c); err != nil {
		e.t.Fatal(err)
	}
	return c
}

// AC1: a completed sign-in gets an opaque access token valid 1h and an
// opaque refresh token; both are stored only as SHA-256 digests naming
// their grant, whose metadata (account, principal, kind, host label,
// created, last used) sits beside them; no secret is in a file or a log.
func TestTokenPairAndGrantRecord(t *testing.T) {
	data := volume(t)
	e := newEnv(t, data, nil)
	code := e.code(bob)
	form := e.tokenForm(code)
	form.Set("host_label", "bob-laptop\t\x01")
	status, out := e.redeem(form)
	if status != 200 {
		t.Fatalf("AC1: token: %d %v", status, out)
	}
	access, _ := out["access_token"].(string)
	refresh, _ := out["refresh_token"].(string)
	claims, lives := signedClaims(t, access)
	if claims.Subject != "bob" || claims.Kind != auth.KindPerson || claims.Grant == "" || claims.Host != "bob-laptop" || lives != hubtoken.TTL {
		t.Errorf("AC1: signed access token claims %+v, lives %s", claims, lives)
	}
	if !strings.HasPrefix(refresh, auth.RefreshPrefix) || len(refresh) != len(auth.RefreshPrefix)+64 {
		t.Errorf("AC1: refresh token %q is not opaque", refresh)
	}
	if out["expires_in"] != float64(600) || out["principal"] != "bob" {
		t.Errorf("AC1: reply %v", out)
	}
	// sto_3491dfaf: a signed access token is not stored; its grant is named
	// in its claims.
	if _, err := os.Stat(filepath.Join(data, "auth", "tokens", digestOf(access)+".json")); !os.IsNotExist(err) {
		t.Errorf("AC1: a signed access token has a record under its digest: %v", err)
	}
	tok := auth.Grant{GrantID: claims.Grant}
	var rt auth.Refresh
	raw, err := os.ReadFile(filepath.Join(data, "auth", "refresh", digestOf(refresh)+".json"))
	if err != nil || json.Unmarshal(raw, &rt) != nil {
		t.Fatalf("AC1: no refresh token record under its digest: %v", err)
	}
	if rt.Grant != tok.GrantID || rt.Expires.Sub(rt.Created) != 30*24*time.Hour || !rt.Rotated.IsZero() {
		t.Errorf("AC1: refresh record %+v", rt)
	}
	grants := e.grantRecords()
	if len(grants) != 1 {
		t.Fatalf("AC1: grants %+v", grants)
	}
	g := grants[0]
	if g.ID != tok.GrantID || g.Account != auth.AccountKey(namespace, bob.Subject) || g.Principal != "bob" || g.Kind != "person" ||
		g.Host != "bob-laptop" || g.Created.IsZero() || g.LastUsed.IsZero() {
		t.Errorf("AC1: grant record %+v", g)
	}
	if code, _ := e.bearer("/v1/snapshot", access); code != 200 {
		t.Errorf("AC1: access token at /v1: %d", code)
	}
	err = filepath.WalkDir(filepath.Join(data, "auth"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		for _, secret := range []string{access, refresh, code} {
			if bytes.Contains(b, []byte(secret)) || strings.Contains(path, secret) {
				t.Errorf("AC1: %s holds a token in plaintext", path)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	// A refresh and a revocation log nothing secret either.
	if status, out := e.redeem(e.refreshForm(refresh)); status != 200 {
		t.Fatalf("AC1: refresh: %d %v", status, out)
	} else if newAccess, _ := out["access_token"].(string); newAccess != "" {
		resp, err := http.PostForm(e.ts.URL+auth.RevokePath, url.Values{"token": {newAccess}})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		access = access + " " + newAccess + " " + out["refresh_token"].(string)
	}
	logs := e.logs.String()
	for _, secret := range append(strings.Fields(access), refresh, code) {
		if strings.Contains(logs, secret) {
			t.Errorf("AC1: a token appears in the log:\n%s", logs)
		}
	}
	if !strings.Contains(logs, "refreshed") || !strings.Contains(logs, "revoked") {
		t.Errorf("AC1: the log records neither the refresh nor the revocation:\n%s", logs)
	}
}

// AC3: a refresh token rotates on use; presenting the rotated one again is
// invalid_grant and revokes every access and refresh token of the grant.
func TestRefreshRotationAndReuse(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	access1, refresh1 := e.pair(bob)
	status, out := e.redeem(e.refreshForm(refresh1))
	if status != 200 || out["principal"] != "bob" {
		t.Fatalf("AC3: first refresh: %d %v", status, out)
	}
	access2, _ := out["access_token"].(string)
	refresh2, _ := out["refresh_token"].(string)
	if access2 == access1 || refresh2 == refresh1 || refresh2 == "" {
		t.Fatalf("AC3: refresh did not rotate: %v", out)
	}
	if code, _ := e.bearer("/v1/snapshot", access2); code != 200 {
		t.Fatalf("AC3: rotated access token: %d", code)
	}
	// Reuse of the rotated token.
	status, out = e.redeem(e.refreshForm(refresh1))
	if status != 400 || out["error"] != "invalid_grant" || out["access_token"] != nil {
		t.Errorf("AC3: reused refresh token: %d %v", status, out)
	}
	for _, a := range []string{access1, access2} {
		if code, _ := e.bearer("/v1/snapshot", a); code != 401 {
			t.Errorf("AC3: an access token of the revoked grant: %d", code)
		}
	}
	if status, out := e.redeem(e.refreshForm(refresh2)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC3: the live refresh token of the revoked grant: %d %v", status, out)
	}
	if g := e.grantRecords(); len(g) != 0 {
		t.Errorf("AC3: grant still listed: %+v", g)
	}
	// Other refusals of the refresh grant.
	_, refresh3 := e.pair(bob)
	bad := e.refreshForm(refresh3)
	bad.Set("client_id", "someone-else")
	if status, out := e.redeem(bad); status != 400 || out["error"] != "invalid_client" {
		t.Errorf("refresh with another client_id: %d %v", status, out)
	}
	bad = e.refreshForm(refresh3)
	bad.Set("resource", "https://other.example/v1")
	if status, out := e.redeem(bad); status != 400 || out["error"] != "invalid_target" {
		t.Errorf("refresh for another resource: %d %v", status, out)
	}
	if status, out := e.redeem(e.refreshForm(auth.RefreshPrefix + strings.Repeat("0", 64))); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("unknown refresh token: %d %v", status, out)
	}
	if status, _ := e.redeem(e.refreshForm(refresh3)); status != 200 {
		t.Errorf("refusals spent the refresh token: %d", status)
	}
}

// AC4: a refresh token unused for 30 days is refused, and the CLI says to
// run satelle login URL.
func TestRefreshLapsesAfter30Days(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	_, refresh := e.pair(bob)
	e.at(30*24*time.Hour + time.Minute)
	if status, out := e.redeem(e.refreshForm(refresh)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC4: a refresh token after 30 days: %d %v", status, out)
	}
	e.at(0)
	// Through the CLI: the access token has expired too, so /v1 answers 401
	// and the refresh is refused.
	cred := e.signedInHome(bob, "bob")
	e.at(30*24*time.Hour + time.Minute)
	c, _, err := hub.SignInClient(e.ts.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Snapshot(t.Context())
	want := "run satelle login " + e.ts.URL
	if !errors.Is(err, hub.ErrSignInEnded) || err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("AC4: CLI error %v, want one naming %q", err, want)
	}
	if err != nil && (strings.Contains(err.Error(), cred.RefreshToken) || strings.Contains(err.Error(), cred.AccessToken)) {
		t.Errorf("AC4: the error shows a token: %v", err)
	}
	// Within 30 days a refresh succeeds.
	e2 := newEnv(t, volume(t), nil)
	_, refresh = e2.pair(bob)
	e2.at(29 * 24 * time.Hour)
	if status, out := e2.redeem(e2.refreshForm(refresh)); status != 200 {
		t.Errorf("AC4: a refresh token after 29 days: %d %v", status, out)
	}
}

// AC2: with an expired access token in hubs.toml, a 401 on any /v1 call
// (long poll included) refreshes under the sibling hubs.toml.lock, writes
// the rotated pair and retries once; two clients that get 401 together end
// with one rotation and a live grant.
func TestCLIRefreshOn401(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	old := e.signedInHome(bob, "bob")
	path, err := hub.CredentialsPath()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Two hours on: the access token is expired, the refresh token is not.
	e.at(2 * time.Hour)
	const n = 2
	clients := make([]*hub.Client, n)
	for i := range clients {
		if clients[i], _, err = hub.SignInClient(e.ts.URL, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	principals := make([]string, n)
	for i, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep, err := c.Snapshot(t.Context())
			errs[i], principals[i] = err, rep.Principal
		}()
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil || principals[i] != "bob" {
			t.Fatalf("AC2: client %d after 401: %v %q", i, errs[i], principals[i])
		}
	}
	if got := strings.Count(e.logs.String(), "refreshed"); got != 1 {
		t.Errorf("AC2: %d rotations, want 1:\n%s", got, e.logs.String())
	}
	all, err := hub.LoadCredentials()
	if err != nil || len(all) != 1 {
		t.Fatalf("AC2: hubs.toml %v %+v", err, all)
	}
	rotated := all[0]
	if rotated.AccessToken == old.AccessToken || rotated.RefreshToken == old.RefreshToken || rotated.RefreshToken == "" {
		t.Errorf("AC2: hubs.toml not rotated")
	}
	if g := e.grantRecords(); len(g) != 1 {
		t.Fatalf("AC2: the grant is not live: %+v", g)
	}
	if code, _ := e.bearer("/v1/snapshot", rotated.AccessToken); code != 200 {
		t.Errorf("AC2: the rotated access token: %d", code)
	}
	// The lock is the sibling file; hubs.toml was replaced by rename.
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Errorf("AC2: no sibling lock file: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil || os.SameFile(before, after) || after.Mode().Perm() != 0o600 {
		t.Errorf("AC2: hubs.toml not replaced atomically with mode 0600: %v %v", err, after.Mode())
	}
	// The long poll: another two hours on, /v1/events?wait refreshes too.
	e.at(4 * time.Hour)
	c, _, err := hub.SignInClient(e.ts.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err := clients[0].Snapshot(t.Context()) // its token expired as well
	if err != nil {
		t.Fatalf("AC2: retry with the rotated pair: %v", err)
	}
	rep, err := c.Events(t.Context(), snap.Head.Seq, 1)
	if err != nil || rep.Principal != "bob" {
		t.Errorf("AC2: long poll after 401: %v %+v", err, rep.Position)
	}
	if got := strings.Count(e.logs.String(), "refreshed"); got != 2 {
		t.Errorf("AC2: %d rotations after the long poll, want 2", got)
	}
	// A command body is resent on the retry.
	e.at(6 * time.Hour)
	if _, err := c.Command(t.Context(), hub.Command{Op: "token.ls"}); err != nil {
		t.Errorf("AC2: command after 401: %v", err)
	}
}

// AC5: logout posts the refresh token to the advertised /oauth/revoke
// (RFC 7009); the grant's tokens are refused at the next request.
func TestRevocationEndpoint(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	_, body := e.get(auth.ServerMetadataPath, nil)
	var md map[string]any
	if err := json.Unmarshal([]byte(body), &md); err != nil || md["revocation_endpoint"] != e.ts.URL+auth.RevokePath {
		t.Errorf("AC5: metadata does not advertise the revocation endpoint: %s", body)
	}
	cred := e.signedInHome(bob, "bob")
	removed, err := hub.RemoveCredential(cred.Resource, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.RevokeCredential(t.Context(), removed, e.ts.URL, ""); err != nil {
		t.Fatalf("AC5: revoke: %v", err)
	}
	if code, _ := e.bearer("/v1/snapshot", cred.AccessToken); code != 401 {
		t.Errorf("AC5: access token after revocation: %d", code)
	}
	if status, out := e.redeem(e.refreshForm(cred.RefreshToken)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC5: refresh token after revocation: %d %v", status, out)
	}
	if all, _ := hub.LoadCredentials(); len(all) != 0 {
		t.Errorf("AC5: hubs.toml still holds %+v", all)
	}
	// RFC 7009: an unknown token answers 200; a missing one is a bad request.
	for form, want := range map[string]int{"token=" + auth.RefreshPrefix + strings.Repeat("1", 64): 200, "client_id=satelle-cli": 400, "token=x&client_id=other": 401} {
		resp, err := http.Post(e.ts.URL+auth.RevokePath, "application/x-www-form-urlencoded", strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("AC5: revoke %q: %s, want %d", form, resp.Status, want)
		}
	}
	// Revoking by access token ends the whole grant as well.
	access, refresh := e.pair(bob)
	if resp, err := http.PostForm(e.ts.URL+auth.RevokePath, url.Values{"token": {access}, "token_type_hint": {"access_token"}}); err != nil || resp.StatusCode != 200 {
		t.Fatalf("AC5: revoke by access token: %v", err)
	}
	if status, _ := e.redeem(e.refreshForm(refresh)); status != 400 {
		t.Errorf("AC5: refresh after revoking its access token: %d", status)
	}
	// An unreachable hub: the revocation is not confirmed.
	if err := hub.RevokeCredential(t.Context(), removed, "http://127.0.0.1:1", ""); err == nil {
		t.Error("AC5: revocation at an unreachable hub confirmed")
	}
}

// AC6: /v1/whoami names the principal, its kind, roles and credential.
func TestWhoami(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	e.signedInHome(bob, "bob")
	c, _, err := hub.SignInClient(e.ts.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.Whoami(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if id.Principal != "bob" || id.Kind != "person" || id.Credential != "person" || !strings.Contains(strings.Join(id.Roles, ","), "owner") {
		t.Errorf("AC6: whoami %+v", id)
	}
}

// bindGrant binds the account of subject to principal (invitations, story 03,
// will do this through the hub) and starts a grant of kind for it.
func (e *env) bindGrant(subject, principal, kind string) auth.TokenPair {
	e.t.Helper()
	acct := auth.AccountKey(namespace, subject)
	b, _ := json.Marshal(auth.Binding{Account: acct, Principal: principal, Created: time.Now().UTC()})
	if err := os.WriteFile(filepath.Join(e.data, "auth", "bindings", acct+".json"), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
	p, err := e.srv.Store.IssueGrant(acct, kind, subject+"-host")
	if err != nil {
		e.t.Fatal(err)
	}
	return p
}

func status(err error) int {
	var remote pool.RemoteError
	if errors.As(err, &remote) {
		return remote.StatusCode
	}
	if err == nil {
		return 200
	}
	return -1
}

// AC7: an owner lists every grant of the factory; another person sees
// only their own and gets 403 removing another's; an agent principal or a
// lease credential gets 403 for both; hub grants rm revokes a grant so the
// next request with any of its tokens gets 401.
func TestGrantsAdministration(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	bobAccess, bobRefresh := e.pair(bob)
	bobGrant := e.grantRecords()[0]
	carol := e.bindGrant("sub-carol", "carol", "person")
	carolOther, err := e.srv.Store.IssueGrant(auth.AccountKey(namespace, "sub-carol"), "person", "carol-desktop")
	if err != nil {
		t.Fatal(err)
	}
	worker := e.bindGrant("sub-worker", "worker", "device")
	ctx := t.Context()
	owner := e.client(bobAccess)
	all, err := owner.ListGrants(ctx)
	if err != nil {
		t.Fatalf("AC7: owner lists: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("AC7: owner sees %d grants, want 4: %+v", len(all), all)
	}
	for _, g := range all {
		// bob's sign-in sent no host_label; every other grant carries one.
		if g.ID == "" || g.Principal == "" || g.Kind == "" || g.Host == "" && g.ID != bobGrant.ID || g.Created.IsZero() || g.LastUsed.IsZero() {
			t.Errorf("AC7: listed grant lacks a field: %+v", g)
		}
	}
	other := e.client(carol.AccessToken)
	mine, err := other.ListGrants(ctx)
	if err != nil {
		t.Fatalf("AC7: carol lists: %v", err)
	}
	if len(mine) != 2 || mine[0].Principal != "carol" || mine[1].Principal != "carol" {
		t.Errorf("AC7: carol sees %+v", mine)
	}
	if _, err := other.RevokeGrant(ctx, bobGrant.ID); status(err) != 403 {
		t.Errorf("AC7: carol removing bob's grant: %v", err)
	}
	if code, _ := e.bearer("/v1/snapshot", bobAccess); code != 200 {
		t.Errorf("AC7: bob's grant was revoked by carol: %d", code)
	}
	c := e.client(worker.AccessToken)
	if _, err := c.ListGrants(ctx); status(err) != 403 {
		t.Errorf("AC7: agent principal lists: %v", err)
	}
	if _, err := c.RevokeGrant(ctx, carol.Grant.ID); status(err) != 403 {
		t.Errorf("AC7: agent principal removes: %v", err)
	}
	// carol revokes her own other grant; bob revokes carol's first one.
	if g, err := other.RevokeGrant(ctx, carolOther.Grant.ID); err != nil || g.ID != carolOther.Grant.ID {
		t.Errorf("AC7: carol removing her own grant: %v", err)
	}
	if code, _ := e.bearer("/v1/snapshot", carolOther.AccessToken); code != 401 {
		t.Errorf("AC7: a token of carol's revoked grant: %d", code)
	}
	if _, err := owner.RevokeGrant(ctx, carol.Grant.ID); err != nil {
		t.Errorf("AC7: owner removing carol's grant: %v", err)
	}
	if code, _ := e.bearer("/v1/snapshot", carol.AccessToken); code != 401 {
		t.Errorf("AC7: carol's access token after rm: %d", code)
	}
	if status, _ := e.redeem(e.refreshForm(carol.RefreshToken)); status != 400 {
		t.Errorf("AC7: carol's refresh token after rm: %d", status)
	}
	if _, err := owner.RevokeGrant(ctx, "grt_0000000000000000"); status(err) != 404 {
		t.Errorf("AC7: unknown grant: %v", err)
	}
	// The owner may revoke their own grant; its tokens then get 401.
	if _, err := owner.RevokeGrant(ctx, bobGrant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Snapshot(ctx); status(err) != 401 {
		t.Errorf("AC7: owner's own revoked grant: %v", err)
	}
	if status, _ := e.redeem(e.refreshForm(bobRefresh)); status != 400 {
		t.Errorf("AC7: owner's refresh token after rm: %d", status)
	}
}

// TestMain runs the child process of TestTwoProcessesRefreshOnce when
// SATELLE_TEST_REFRESH_CHILD names a hub, and the tests otherwise. The child
// is dispatched here, not as a test that skips in the normal run, so the
// release check sees no skipped test.
// refreshChild is one CLI process making a /v1 call with the hubs.toml entry.
func refreshChild(url string) int {
	c, _, err := hub.SignInClient(url, "", "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "child:", err)
		return 1
	}
	rep, err := c.Snapshot(context.Background())
	if err != nil || rep.Principal != "bob" {
		fmt.Fprintf(os.Stderr, "child: %v %q\n", err, rep.Principal)
		return 1
	}
	fmt.Println(refreshChildOK)
	return 0
}

const refreshChildOK = "refresh child ok"

// AC2: two CLI processes that get HTTP 401 together on the same grant end
// with one rotation and a live grant.
func TestTwoProcessesRefreshOnce(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	e.signedInHome(bob, "bob")
	e.at(2 * time.Hour)
	var wg sync.WaitGroup
	outs := make([][]byte, 2)
	errs := make([]error, 2)
	for i := range outs {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "SATELLE_TEST_REFRESH_CHILD="+e.ts.URL)
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], errs[i] = cmd.CombinedOutput()
		}()
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil || !bytes.Contains(outs[i], []byte(refreshChildOK)) {
			t.Fatalf("AC2: process %d: %v\n%s", i, errs[i], outs[i])
		}
	}
	if got := strings.Count(e.logs.String(), "refreshed"); got != 1 {
		t.Errorf("AC2: %d rotations by two processes, want 1", got)
	}
	all, err := hub.LoadCredentials()
	if err != nil || len(all) != 1 {
		t.Fatalf("AC2: hubs.toml %v %+v", err, all)
	}
	if code, _ := e.bearer("/v1/snapshot", all[0].AccessToken); code != 200 || len(e.grantRecords()) != 1 {
		t.Errorf("AC2: the grant is not live after two processes refreshed: %d", code)
	}
}

// AC7: a live lease credential (story login-06) gets 403 listing grants and
// removing one, and the grant it tried to remove stays live.
func TestGrantsRefuseLeaseCredential(t *testing.T) {
	l := newLeaseEnv(t)
	ctx := t.Context()
	cred := l.mint("claude", l.x, l.claim(l.driver, l.x, "claude"))
	if _, err := l.client(cred).Snapshot(ctx); err != nil {
		t.Fatalf("AC7: the lease credential is not live: %v", err)
	}
	grants, err := l.srv.Store.Grants()
	if err != nil || len(grants) == 0 {
		t.Fatalf("grants %+v %v", grants, err)
	}
	c := l.client(cred)
	if _, err := c.ListGrants(ctx); status(err) != 403 {
		t.Errorf("AC7: lease credential lists: %v", err)
	}
	if _, err := c.RevokeGrant(ctx, grants[0].ID); status(err) != 403 {
		t.Errorf("AC7: lease credential removes: %v", err)
	}
	if after, err := l.srv.Store.Grants(); err != nil || len(after) != len(grants) {
		t.Errorf("AC7: a lease credential's removal took effect: %+v %v", after, err)
	}
	if _, err := l.client(l.person).Snapshot(ctx); err != nil {
		t.Errorf("AC7: bob's sign-in after the refused removal: %v", err)
	}
}
