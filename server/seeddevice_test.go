package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func (e *env) approvedDevice(id oidctest.Identity, principal, host string, afterSignIn func()) string {
	e.t.Helper()
	token, _ := e.approvedDeviceCredential(id, principal, host, afterSignIn)
	return token
}

// approvedDeviceCredential is approvedDevice's signed device token and the
// device credential the device flow answers as its refresh token: the
// 30-day secret the host exchanges for a fresh signed token once the
// 10-minute one has expired.
func (e *env) approvedDeviceCredential(id oidctest.Identity, principal, host string, afterSignIn func()) (string, string) {
	e.t.Helper()
	device, user := e.deviceRequest(principal, host)
	session := e.session(id)
	if afterSignIn != nil {
		afterSignIn()
	}
	if status, body := e.decide(session, user, "approve"); status != http.StatusOK {
		e.t.Fatalf("approve at /device: %d %s", status, body)
	}
	status, out := e.poll(device)
	token, _ := out["access_token"].(string)
	credential, _ := out["refresh_token"].(string)
	if status != http.StatusOK || token == "" || credential == "" {
		e.t.Fatalf("device token: %d %v", status, out)
	}
	return token, credential
}

func (e *env) later(d time.Duration) { e.clock.Add(int64(d)) }

func seededBy(t *testing.T, s *factory.State) factory.Seeded {
	t.Helper()
	ev := lastEvent(t, s)
	var named factory.Seeded
	if ev.Operation != factory.OpHubSeeded || json.Unmarshal([]byte(ev.Evidence), &named) != nil {
		t.Fatalf("last event %s %s, want hub.seeded", ev.Operation, ev.Evidence)
	}
	return named
}

func getSeed(t *testing.T, e *env, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", e.ts.URL+"/v1/seed", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp := e.do(req)
	defer resp.Body.Close()
	var rep hub.Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep.Error
}

func TestAC1AC3AC5OwnersFreshDeviceGrantSeedsOverABlankHub(t *testing.T) {
	for name, cfg := range map[string]func(t *testing.T) func(*server.Config){
		"volume":   func(*testing.T) func(*server.Config) { return nil },
		"postgres": func(t *testing.T) func(*server.Config) { return withDatabase(pgtest.Schema(t)) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, emptyVolume(t), cfg(t))
			_, blank := blankHub(t, e)
			device := e.approvedDevice(bob, "", "home-box", nil)
			rep, err := e.client(device).Info(t.Context())
			if err != nil {
				t.Fatalf("AC1: info with the device grant: %v\n%s", err, e.logs.String())
			}
			g := rep.Info.Grant
			if rep.Info.Credential != hub.KindDevice || g == nil || g.Refused != "" || !strings.HasPrefix(g.ID, auth.GrantPrefix) ||
				g.Host != "home-box" || g.Principal != "bob" || g.Approver != "bob" || g.Approved.IsZero() || g.SignedIn.After(g.Approved) {
				t.Fatalf("AC1: the hub's account of the device grant: %+v %+v", rep.Info, g)
			}
			local, backup := localLedger(t)
			out, err := e.client(device).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
			if err != nil {
				t.Fatalf("AC5: replace-blank with the owner's device grant: %v\n%s", err, e.logs.String())
			}
			snap, err := e.client(device).Snapshot(t.Context())
			if err != nil || snap.Position != out.Hosted {
				t.Fatalf("AC5: the hub does not serve the seed: %+v %v", snap.Position, err)
			}
			checkSeeded(t, snap.State, blank)
			named := seededBy(t, snap.State)
			if ev := lastEvent(t, snap.State); ev.Actor != "bob" || named.Principal != "bob" || named.GrantKind != hub.KindDevice || named.Host != "home-box" {
				t.Fatalf("AC3: hub.seeded by %s names %+v, want principal bob, grant device, host home-box", ev.Actor, named)
			}
		})
	}
}

func TestAC3PersonsSeedNamesItsGrantKindInHubSeeded(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	token, _ := blankHub(t, e)
	local, backup := localLedger(t)
	if _, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup}); err != nil {
		t.Fatal(err)
	}
	snap, err := e.client(token).Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if named := seededBy(t, snap.State); named.Principal != "bob" || named.GrantKind != hub.KindPerson {
		t.Fatalf("AC3: hub.seeded names %+v", named)
	}
}

func TestAC5OwnersFreshDeviceGrantSeedsAHubAwaitingItsOwner(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	e.accessToken(bob)
	device := e.approvedDevice(bob, "", "home-box", nil)
	rep, err := e.client(device).Info(t.Context())
	if err != nil || rep.Info.State != hub.HubAwaitingOwner || rep.Info.Credential != hub.KindDevice || rep.Info.Grant == nil || rep.Info.Grant.Refused != "" {
		t.Fatalf("AC1: info while awaiting the owner: %+v %v", rep.Info, err)
	}
	local, backup := localLedger(t)
	out, err := e.client(device).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, Backup: backup})
	if err != nil {
		t.Fatalf("AC5: seed with the owner's device grant: %v\n%s", err, e.logs.String())
	}
	if snap, err := e.client(device).Snapshot(t.Context()); err != nil || snap.Position != out.Seeded {
		t.Fatalf("AC5: the hub does not serve the seed: %+v %v", snap.Position, err)
	}
}

func refusedEverywhere(t *testing.T, e *env, device, reason string) {
	t.Helper()
	rep, err := e.client(device).Info(t.Context())
	if err != nil || rep.Info.Credential != hub.KindDevice || rep.Info.Grant == nil || !strings.Contains(rep.Info.Grant.Refused, reason) {
		t.Fatalf("AC2: info names no refusal %q: %+v %+v %v", reason, rep.Info, rep.Info.Grant, err)
	}
	if code, body := postReplace(t, e, device); code != http.StatusForbidden || !strings.Contains(body, reason) || !strings.Contains(body, "fresh sign-in") {
		t.Fatalf("AC2: replace-blank = %d %s", code, body)
	}
	local, backup := localLedger(t)
	_, err = e.client(device).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
	if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "fresh sign-in") {
		t.Fatalf("AC2: the client seeded or named no repair: %v", err)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Fatalf("AC2: a refused seed retired the local writer to %q", target)
	}
}

func TestAC2DeviceGrantOlderThanTheWindowIsRefused(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	blankHub(t, e)
	_, credential := e.approvedDeviceCredential(bob, "", "home-box", nil)
	e.later(hub.SeedSignInWindow + time.Minute)
	// The 10-minute token has expired: the host exchanges its device
	// credential for a fresh one, which still names the old approval.
	device := e.signedDevice(credential)
	refusedEverywhere(t, e, device, "older than the 1h window")
}

func TestAC2DeviceGrantApprovedBeyondTheWindowOfItsSignInIsRefused(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	blankHub(t, e)
	device := e.approvedDevice(bob, "", "home-box", func() { e.later(hub.SeedSignInWindow + time.Minute) })
	refusedEverywhere(t, e, device, "after its approver signed in, beyond the 1h window")
}

func TestAC2DeviceGrantApprovedByAnotherAccountIsRefused(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	blankHub(t, e)
	e.bind(carol, "carol")
	now := e.srv.Store.Now()
	credential, err := e.srv.Store.IssueApprovedDevice(auth.AccountKey(namespace, carol.Subject), "bob", "home-box", auth.DeviceGrantTTL, now, now)
	if err != nil {
		t.Fatal(err)
	}
	device := e.signedDevice(credential)
	refusedEverywhere(t, e, device, "acts as bob but was approved by carol")
}

func TestAC2DeviceGrantWithNoRecordedApprovalIsRefused(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	blankHub(t, e)
	credential, err := e.srv.Store.IssueDeviceToken(auth.AccountKey(namespace, bob.Subject), "bob", "home-box", auth.DeviceGrantTTL)
	if err != nil {
		t.Fatal(err)
	}
	device := e.signedDevice(credential)
	refusedEverywhere(t, e, device, "records no approval by a fresh sign-in")
}

func TestAC2DeviceGrantForAnAgentPrincipalIsRefused(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	e.accessToken(bob)
	now := e.srv.Store.Now()
	credential, err := e.srv.Store.IssueApprovedDevice(auth.AccountKey(namespace, bob.Subject), "driver", "home-box", auth.DeviceGrantTTL, now, now)
	if err != nil {
		t.Fatal(err)
	}
	device := e.signedDevice(credential)
	g, err := e.srv.Store.AuthenticateGrant(device)
	if err != nil || !strings.Contains(g.Refused, "acts as driver but was approved by bob") {
		t.Fatalf("AC2: the agent's device grant: %+v %v", g, err)
	}
	if code, body := getSeed(t, e, device); code != http.StatusForbidden {
		t.Fatalf("AC2: seed with an agent's device grant = %d %s", code, body)
	}
	local, backup := localLedger(t)
	if _, err := e.client(device).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, Backup: backup}); err == nil {
		t.Fatal("AC2: the client seeded with an agent's device grant")
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Fatalf("AC2: a refused seed retired the local writer to %q", target)
	}
}

func TestAC2StaleDeviceGrantCannotSeedAHubAwaitingItsOwner(t *testing.T) {
	e := newEnv(t, emptyVolume(t), nil)
	e.accessToken(bob)
	_, credential := e.approvedDeviceCredential(bob, "", "home-box", nil)
	e.later(hub.SeedSignInWindow + time.Minute)
	device := e.signedDevice(credential)
	if code, body := getSeed(t, e, device); code != http.StatusForbidden || !strings.Contains(body, "older than the 1h window") || !strings.Contains(body, "fresh sign-in") {
		t.Fatalf("AC2: seed with a stale device grant = %d %s", code, body)
	}
	local, backup := localLedger(t)
	if _, err := e.client(device).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, Backup: backup}); err == nil || !strings.Contains(err.Error(), "older than") {
		t.Fatalf("AC2: the client seeded with a stale device grant: %v", err)
	}
	if target, _ := local.RetiredTo(); target != "" {
		t.Fatalf("AC2: a refused seed retired the local writer to %q", target)
	}
}
