package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

var (
	ada = oidctest.Identity{Subject: "sub-ada", Email: "ada@example.com", EmailVerified: true}
	eve = oidctest.Identity{Subject: "sub-eve", Email: "eve@example.com", EmailVerified: true}
)

func (e *env) invite(owner, principal string, roles ...string) hub.Invitation {
	e.t.Helper()
	inv, err := e.client(owner).Invite(context.Background(), hub.InviteRequest{Principal: principal, Kind: "person", Roles: roles})
	if err != nil {
		e.t.Fatalf("invite %s: %v", principal, err)
	}
	return inv
}

func (e *env) redeemCode(bearer, code string) (int, map[string]any) {
	e.t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code})
	req, _ := http.NewRequest("POST", e.ts.URL+auth.InviteRedeemPath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	resp := e.do(req)
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(raw, &out); err != nil {
		e.t.Fatalf("redeem reply %s: %s", resp.Status, raw)
	}
	return resp.StatusCode, out
}

func (e *env) invitePost(session *http.Cookie, origin string, form url.Values) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+auth.InvitePath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if session != nil {
		req.AddCookie(session)
	}
	resp := e.do(req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(body)
}

func (e *env) inviteCSRF(session *http.Cookie) string {
	e.t.Helper()
	resp, body := e.get(auth.InvitePath, nil, session)
	m := csrfField.FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil {
		e.t.Fatalf("GET /invite: %s %s", resp.Status, body)
	}
	return m[1]
}

func (e *env) browse(authorize string, id oidctest.Identity) {
	e.t.Helper()
	e.iss.SignIn(id)
	var flow *http.Cookie
	next := authorize
	for range 5 {
		req, _ := http.NewRequest("GET", next, nil)
		if flow != nil && strings.HasPrefix(next, e.ts.URL+auth.CallbackPath) {
			req.AddCookie(flow)
		}
		resp := e.do(req)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if c := cookie(resp, auth.FlowCookie); c != nil && c.Value != "" {
			flow = c
		}
		if resp.StatusCode != http.StatusFound {
			return
		}
		next = resp.Header.Get("Location")
	}
	e.t.Fatal("browser: too many redirects")
}

func (e *env) inviteLogin(id oidctest.Identity, code string) (hub.Credential, []string, error) {
	e.t.Helper()
	var urls []string
	cred, err := hub.Login{Hub: e.ts.URL, Invite: code, Timeout: 30 * time.Second, Host: "ada-laptop", Open: func(u string) error {
		urls = append(urls, u)
		go e.browse(u, id)
		return nil
	}}.Run(context.Background())
	return cred, urls, err
}

func (e *env) bindings() map[string]string {
	e.t.Helper()
	all, err := e.srv.Store.Bindings()
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]string{}
	for _, b := range all {
		out[b.Principal] = b.Account
	}
	return out
}

func statusOfErr(err error) int {
	var remote pool.RemoteError
	if errors.As(err, &remote) {
		return remote.StatusCode
	}
	return 0
}

func TestInviteRecordsPrincipalAndCodeAC1(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	owner, _ := e.accessToken(bob)
	inv := e.invite(owner, "ada", "operator", "intake")
	if inv.Principal != "ada" || inv.Page != e.ts.URL+"/invite" {
		t.Errorf("AC1: invitation %+v", inv)
	}
	if !strings.HasPrefix(inv.Code, auth.InvitePrefix) || len(inv.Code) != len(auth.InvitePrefix)+64 {
		t.Errorf("AC1: code %q is not 32 random bytes", inv.Code)
	}
	if left := time.Until(inv.Expires); left < 7*24*time.Hour-time.Minute || left > 7*24*time.Hour {
		t.Errorf("AC1: the code expires in %s, want 7 days", left)
	}
	if strings.Contains(inv.Page, inv.Code) {
		t.Error("AC1: the code is part of the page URL")
	}
	s, err := e.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p := s.Authority["ada"]
	if !p.Person || !slices.Equal(p.Roles, []string{"operator", "intake"}) {
		t.Errorf("AC1: ada on the ledger: %+v", p)
	}
	ref, err := factory.InitOwned(t.TempDir(), "ref", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ref.AddPrincipal("bob", "ada", p); err != nil {
		t.Fatal(err)
	}
	rs, _ := ref.Snapshot()
	got, want := s.Events[len(s.Events)-1], rs.Events[len(rs.Events)-1]
	if got.Operation != "principal.add" || got.Operation != want.Operation || got.Subject != want.Subject || got.Actor != want.Actor ||
		got.ActorKind != want.ActorKind || got.Evidence != want.Evidence {
		t.Errorf("AC1: invite recorded %+v, principal add records %+v", got, want)
	}
	entries, err := os.ReadDir(filepath.Join(e.data, "auth", "invitations"))
	if err != nil || len(entries) != 1 || entries[0].Name() != digestOf(inv.Code)+".json" {
		t.Fatalf("AC1: invitation records %v %v", entries, err)
	}
	raw, _ := os.ReadFile(filepath.Join(e.data, "auth", "invitations", entries[0].Name()))
	if bytes.Contains(raw, []byte(inv.Code)) || strings.Contains(e.logs.String(), inv.Code) {
		t.Error("AC1: the code is stored or logged in plaintext")
	}
}

func TestInviteCLIRedemptionAC2AC3(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	owner, _ := e.accessToken(bob)
	inv := e.invite(owner, "ada", "operator", "intake")
	cred, urls, err := e.inviteLogin(ada, inv.Code)
	if err != nil {
		t.Fatalf("AC2: login --invite: %v\n%s", err, e.logs.String())
	}
	if cred.Principal != "ada" || cred.Kind != hub.KindPerson || cred.Resource != e.ts.URL+"/v1" || cred.RefreshToken == "" {
		t.Errorf("AC2: credential %+v", cred)
	}
	if len(urls) != 1 || strings.Contains(urls[0], inv.Code) || !strings.HasPrefix(urls[0], e.ts.URL+auth.AuthorizePath+"?") {
		t.Errorf("AC2: the browser URLs %v carry the code", urls)
	}
	if strings.Contains(e.logs.String(), inv.Code) {
		t.Errorf("AC2: the code appears in the log:\n%s", e.logs.String())
	}
	if e.bindings()["ada"] != auth.AccountKey(namespace, ada.Subject) {
		t.Errorf("AC2: bindings %v", e.bindings())
	}
	if rep, err := e.client(cred.AccessToken).Snapshot(context.Background()); err != nil || rep.Principal != "ada" || rep.State == nil {
		t.Errorf("AC2: ada reads the ledger: %v", err)
	}
	if status, out := e.redeemCode(cred.AccessToken, inv.Code); status != 400 || out["error"] != "invalid_invitation" {
		t.Errorf("AC2: the invitation was not spent: %d %v", status, out)
	}

	before := len(e.grantRecords())
	for name, code := range map[string]string{
		"spent":   inv.Code,
		"unknown": auth.InvitePrefix + strings.Repeat("0", 64),
	} {
		_, _, err := e.inviteLogin(eve, code)
		if !errors.Is(err, hub.ErrInvitationNotValid) || !strings.Contains(err.Error(), "invitation is not valid") {
			t.Errorf("AC3: %s code: %v", name, err)
		}
	}
	expiring := e.invite(owner, "dora", "reviewer")
	e.at(7 * 24 * time.Hour)
	if _, _, err := e.inviteLogin(eve, expiring.Code); !errors.Is(err, hub.ErrInvitationNotValid) {
		t.Errorf("AC3: expired code: %v", err)
	}
	e.at(0)
	if _, bound := e.bindings()["dora"]; bound || len(e.bindings()) != 2 {
		t.Errorf("AC3: bindings %v", e.bindings())
	}
	if n := len(e.grantRecords()); n != before {
		t.Errorf("AC3: the refused sign-ins left %d grants, want %d", n, before)
	}
}

func TestInvitePageAC2AC3(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	owner, _ := e.accessToken(bob)
	inv := e.invite(owner, "ada", "operator")

	resp, body := e.get(auth.InvitePath, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, auth.LoginPath+"?next=/invite") || strings.Contains(body, `name="code"`) {
		t.Fatalf("AC2: signed out: %s %s", resp.Status, body)
	}
	callback, flow := e.beginNext(ada, auth.InvitePath)
	back, _ := e.get(callback, nil, flow)
	session := cookie(back, auth.SessionCookie)
	if back.Header.Get("Location") != auth.InvitePath || session == nil {
		t.Fatalf("AC2: sign-in returned to %q", back.Header.Get("Location"))
	}
	csrf := e.inviteCSRF(session)

	resp, _ = e.get(auth.InvitePath+"?code="+url.QueryEscape(inv.Code)+"&csrf="+url.QueryEscape(csrf), map[string]string{"Origin": e.ts.URL}, session)
	if resp.StatusCode != 200 || len(e.bindings()) != 1 {
		t.Errorf("AC2: a GET bound: %s %v", resp.Status, e.bindings())
	}
	for name, try := range map[string]struct {
		origin string
		form   url.Values
	}{
		"missing csrf":   {e.ts.URL, url.Values{"code": {inv.Code}}},
		"wrong csrf":     {e.ts.URL, url.Values{"code": {inv.Code}, "csrf": {"x" + csrf}}},
		"foreign origin": {"https://evil.example", url.Values{"code": {inv.Code}, "csrf": {csrf}}},
		"no origin":      {"", url.Values{"code": {inv.Code}, "csrf": {csrf}}},
	} {
		if status, _ := e.invitePost(session, try.origin, try.form); status != http.StatusForbidden {
			t.Errorf("AC2: %s: %d", name, status)
		}
	}
	if status, _ := e.invitePost(nil, e.ts.URL, url.Values{"code": {inv.Code}, "csrf": {csrf}}); status != http.StatusUnauthorized {
		t.Errorf("AC2: no session: %d", status)
	}
	other := e.session(eve)
	if status, _ := e.invitePost(other, e.ts.URL, url.Values{"code": {inv.Code}, "csrf": {csrf}}); status != http.StatusForbidden {
		t.Errorf("AC2: another session's CSRF token: %d", status)
	}
	if len(e.bindings()) != 1 {
		t.Fatalf("AC2: a refused POST bound: %v", e.bindings())
	}

	status, body := e.invitePost(session, e.ts.URL, url.Values{"code": {"sdiv_" + strings.Repeat("1", 64)}, "csrf": {csrf}})
	if status != http.StatusBadRequest || !strings.Contains(body, "not valid") || len(e.bindings()) != 1 {
		t.Errorf("AC3: unknown code at the page: %d %s", status, body)
	}
	status, body = e.invitePost(session, e.ts.URL, url.Values{"code": {inv.Code}, "csrf": {csrf}})
	if status != 200 || !strings.Contains(body, "You joined this factory as ada") {
		t.Fatalf("AC2: redemption at the page: %d %s", status, body)
	}
	if e.bindings()["ada"] != auth.AccountKey(namespace, ada.Subject) {
		t.Errorf("AC2: bindings %v", e.bindings())
	}
	access, principal := e.accessToken(ada)
	if principal != "ada" {
		t.Errorf("AC2: a sign-in after redemption names %q", principal)
	}
	if code, rep := e.bearer("/v1/snapshot", access); code != 200 || rep.Principal != "ada" {
		t.Errorf("AC2: ada at /v1: %d", code)
	}
	otherCSRF := e.inviteCSRF(other)
	status, body = e.invitePost(other, e.ts.URL, url.Values{"code": {inv.Code}, "csrf": {otherCSRF}})
	if status != http.StatusBadRequest || !strings.Contains(body, "not valid") || len(e.bindings()) != 2 {
		t.Errorf("AC3: a spent code at the page: %d %s", status, body)
	}
	if strings.Contains(e.logs.String(), inv.Code) {
		t.Error("AC2: the code appears in the log")
	}
}

func TestInviteConflictsAC4(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	owner, _ := e.accessToken(bob)
	first := e.invite(owner, "ada", "operator")
	if status, out := e.redeemCode(owner, first.Code); status != http.StatusConflict {
		t.Errorf("AC4: the owner's account redeems: %d %v", status, out)
	}
	adaToken, _ := e.accessToken(ada)
	if status, out := e.redeemCode(adaToken, first.Code); status != 200 || out["principal"] != "ada" {
		t.Fatalf("AC4: the refused invitation was spent: %d %v", status, out)
	}
	second := e.invite(owner, "ada", "operator")
	eveToken, _ := e.accessToken(eve)
	if status, out := e.redeemCode(eveToken, second.Code); status != http.StatusConflict {
		t.Errorf("AC4: a principal already bound: %d %v", status, out)
	}
	carolInv := e.invite(owner, "carol", "reviewer")
	if status, out := e.redeemCode(adaToken, carolInv.Code); status != http.StatusConflict {
		t.Errorf("AC4: an account bound to another principal: %d %v", status, out)
	}
	if status, out := e.redeemCode(eveToken, carolInv.Code); status != 200 || out["principal"] != "carol" {
		t.Errorf("AC4: the refused invitation was spent: %d %v", status, out)
	}
	if _, _, err := e.inviteLogin(eve, second.Code); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("AC4: login --invite on a conflict: %v", err)
	}
	if status, _ := e.redeemCode("sdat_"+strings.Repeat("0", 64), second.Code); status != http.StatusUnauthorized {
		t.Errorf("AC2: an unknown bearer redeems: %d", status)
	}
	req, _ := http.NewRequest("GET", e.ts.URL+auth.InviteRedeemPath, nil)
	if resp := e.do(req); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("AC2: GET redeem: %s", resp.Status)
	}
}

func TestInviteRefusalsAC5(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	e.bind(carol, "carol")
	owner, _ := e.accessToken(bob)
	carolToken, _ := e.accessToken(carol)
	agent, err := e.srv.Store.IssueDeviceToken(auth.AccountKey(namespace, bob.Subject), "worker", "nuc", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"a person without owner": carolToken, "an agent principal": agent} {
		_, err := e.client(token).Invite(context.Background(), hub.InviteRequest{Principal: "ada", Kind: "person", Roles: []string{"operator"}})
		if statusOfErr(err) != 403 {
			t.Errorf("AC5: %s invites: %v", name, err)
		}
		if _, err := e.client(token).ListMembers(context.Background()); statusOfErr(err) != 403 {
			t.Errorf("AC5: %s lists members: %v", name, err)
		}
	}
	_, err = e.client(owner).Invite(context.Background(), hub.InviteRequest{Principal: "robot", Kind: "agent", Roles: []string{"worker"}})
	if statusOfErr(err) != 400 || !strings.Contains(err.Error(), "device") {
		t.Errorf("AC5: an agent invitation: %v", err)
	}
	s, _ := e.srv.Factory.Snapshot()
	if _, ok := s.Authority["ada"]; ok {
		t.Error("AC5: a refused invitation recorded the principal")
	}
	if _, ok := s.Authority["robot"]; ok {
		t.Error("AC5: an agent invitation recorded the principal")
	}
	if entries, _ := os.ReadDir(filepath.Join(e.data, "auth", "invitations")); len(entries) != 0 {
		t.Errorf("AC5: refused invitations stored %d records", len(entries))
	}
}

func TestMembersLsRmAC6AC7(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	owner, _ := e.accessToken(bob)
	inv := e.invite(owner, "ada", "operator", "intake")
	cred, _, err := e.inviteLogin(ada, inv.Code)
	if err != nil {
		t.Fatal(err)
	}
	session := e.session(ada)
	c := e.client(owner)
	members, err := c.ListMembers(context.Background())
	if err != nil || len(members) != 2 || members[0].Principal != "ada" || members[0].Owner || members[1].Principal != "bob" || !members[1].Owner {
		t.Fatalf("AC6: members ls %+v %v", members, err)
	}
	if _, err := c.RemoveMember(context.Background(), "bob"); statusOfErr(err) != 409 {
		t.Errorf("AC6: rm the owner: %v", err)
	}
	if _, err := c.RemoveMember(context.Background(), "nobody"); statusOfErr(err) != 404 {
		t.Errorf("AC6: rm unknown: %v", err)
	}
	m, err := c.RemoveMember(context.Background(), "ada")
	if err != nil || m.Principal != "ada" {
		t.Fatalf("AC6: rm ada: %+v %v", m, err)
	}
	if code, _ := e.bearer("/v1/snapshot", cred.AccessToken); code != 401 {
		t.Errorf("AC6: ada's access token after rm: %d", code)
	}
	if status, out := e.redeem(e.refreshForm(cred.RefreshToken)); status != 400 || out["error"] != "invalid_grant" {
		t.Errorf("AC6: ada's refresh token after rm: %d %v", status, out)
	}
	if resp, body := e.get(auth.InvitePath, nil, session); resp.StatusCode != 200 || !strings.Contains(body, auth.LoginPath) {
		t.Errorf("AC6: ada's browser session after rm: %s", resp.Status)
	}
	s, _ := e.srv.Factory.Snapshot()
	if p := s.Authority["ada"]; !p.Person || !slices.Equal(p.Roles, []string{"operator", "intake"}) {
		t.Errorf("AC6: ada left the ledger: %+v", p)
	}
	if members, _ := c.ListMembers(context.Background()); len(members) != 1 || members[0].Principal != "bob" {
		t.Errorf("AC6: members after rm %+v", members)
	}

	rep, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	replica, _ := json.Marshal(rep)
	var ledger bytes.Buffer
	for _, ev := range s.Events {
		b, _ := json.Marshal(ev)
		ledger.Write(b)
	}
	events, _ := c.Events(context.Background(), 0, 0)
	eventsJSON, _ := json.Marshal(events)
	for _, id := range []oidctest.Identity{ada, bob} {
		for _, secret := range []string{id.Subject, id.Email, strings.ToLower(id.Email), auth.AccountKey(namespace, id.Subject)} {
			for where, b := range map[string][]byte{"ledger": ledger.Bytes(), "snapshot": replica, "events": eventsJSON} {
				if bytes.Contains(b, []byte(secret)) {
					t.Errorf("AC7: the %s holds %q", where, secret)
				}
			}
		}
	}
}

func TestTokenFileHubHasNoMembersAC5(t *testing.T) {
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	token, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(h.Close)
	c, err := hub.NewClient(h.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Invite(context.Background(), hub.InviteRequest{Principal: "ada", Kind: "person", Roles: []string{"operator"}}); statusOfErr(err) != 404 {
		t.Errorf("a token-file hub took an invitation: %v", err)
	}
}
