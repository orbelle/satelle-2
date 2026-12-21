package server_test

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/server/auth"
)

const policyRevision = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// leaseVolume is volume with an applied delivery policy (code is a
// worktree station of role developer), the driver principals driver and
// driver2 (role driver), the agents claude and codex (role developer) and
// lazy (role worker only), and two stories placed at code.
func leaseVolume(t *testing.T) (string, []string) {
	t.Helper()
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	return data, leaseFactory(t, f)
}

func leaseFactory(t *testing.T, f *factory.Factory, shapes ...func(*kernel.Process)) []string {
	t.Helper()
	for name, roles := range map[string][]string{
		"driver": {factory.DriverRole}, "driver2": {factory.DriverRole},
		"claude": {"developer"}, "codex": {"developer"}, "lazy": {"worker"},
	} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done", Scope: kernel.Scope{Write: []string{"src/**"}}},
			"done": {Terminal: true},
		}}}}
	proc.Name, proc.Members = "demo", map[string]kernel.Member{"self": {}}
	for _, shape := range shapes {
		shape(&proc)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, policyRevision, nil }); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"one", "two"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

// leaseEnv is satelle-server over leaseVolume, on a hub clock the test moves,
// with device grants for driver and driver2 approved by bob, the owner,
// and a sign-in of bob's.
type leaseEnv struct {
	*env
	x, y                    string // the two stories
	driver, driver2, person string // bearers
	clock                   atomic.Int64
}

func newLeaseEnv(t *testing.T) *leaseEnv {
	t.Helper()
	data, ids := leaseVolume(t)
	return leaseEnvOn(t, newEnv(t, data, nil), ids)
}

func leaseEnvOn(t *testing.T, e *env, ids []string) *leaseEnv {
	t.Helper()
	l := &leaseEnv{env: e, x: ids[0], y: ids[1]}
	l.clock.Store(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC).UnixMilli())
	l.srv.Factory.Clock = func() time.Time { return time.UnixMilli(l.clock.Load()) }
	bobS := l.session(bob)
	grant := func(principal string) string {
		device, code := l.deviceRequest(principal, "nuc-"+principal)
		if status, body := l.decide(bobS, code, "approve"); status != 200 {
			t.Fatalf("approve %s: %d %s", principal, status, body)
		}
		status, out := l.poll(device)
		token, _ := out["access_token"].(string)
		if status != 200 || token == "" {
			t.Fatalf("device grant for %s: %d %v", principal, status, out)
		}
		return token
	}
	l.driver, l.driver2 = grant("driver"), grant("driver2")
	var err error
	if l.person, err = l.srv.Store.IssueToken(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, time.Hour); err != nil {
		t.Fatal(err)
	}
	return l
}

func (l *leaseEnv) advance(d time.Duration) { l.clock.Add(d.Milliseconds()) }

// command sends c with bearer and returns the HTTP status (200 on success).
func (l *leaseEnv) command(bearer string, c hub.Command) (int, hub.Reply) {
	l.t.Helper()
	rep, err := l.client(bearer).Command(context.Background(), c)
	return statusOf(err), rep
}

func statusOf(err error) int {
	if err == nil {
		return 200
	}
	var re pool.RemoteError
	if errors.As(err, &re) {
		return re.StatusCode
	}
	return -1
}

// claim claims item for principal with the driver's bearer and returns
// the epoch.
func (l *leaseEnv) claim(bearer, item, principal string) uint64 {
	l.t.Helper()
	status, rep := l.command(bearer, hub.Command{Op: factory.OpClaim, Item: item, For: principal})
	if status != 200 || rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Lease == nil {
		l.t.Fatalf("claim %s for %s: %d %s", item, principal, status, rep.Error)
	}
	return rep.Result.Item.Lease.Epoch
}

// exchange posts a token exchange of subject for principal's lease
// credential on item at epoch.
func (l *leaseEnv) exchange(subject, principal, item string, epoch uint64) (int, map[string]any) {
	l.t.Helper()
	return l.postForm(auth.TokenPath, url.Values{
		"grant_type": {auth.TokenExchangeGrantType}, "client_id": {"satelle-cli"}, "resource": {l.ts.URL + "/v1"},
		"subject_token": {subject}, "subject_token_type": {auth.AccessTokenType},
		"principal": {principal}, "item": {item}, "epoch": {strconv.FormatUint(epoch, 10)},
	})
}

// mint exchanges the driver's grant for principal's credential on item at
// epoch, and fails the test unless it is minted.
func (l *leaseEnv) mint(principal, item string, epoch uint64) string {
	l.t.Helper()
	status, out := l.exchange(l.driver, principal, item, epoch)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		l.t.Fatalf("exchange for %s on %s epoch %d: %d %v", principal, item, epoch, status, out)
	}
	return token
}

func (l *leaseEnv) leaseGrants() int {
	l.t.Helper()
	all, err := l.srv.Store.Tokens()
	if err != nil {
		l.t.Fatal(err)
	}
	n := 0
	for _, g := range all {
		if g.Kind == auth.KindLease {
			n++
		}
	}
	return n
}

// AC1: a driver holding the driver principal's device grant (its hubs.toml
// entry for (resource, driver)) claims item X for claude, gets epoch E and
// exchanges its own grant at /oauth/token for a credential bound to
// (claude, X, E); any other exchange (no live lease, a lease owned by
// another principal, a dispatcher other than that driver principal, a
// person's sign-in or a lease credential as the subject) is refused with
// 403 and mints nothing.
func TestLeaseCredentialExchange(t *testing.T) {
	l := newLeaseEnv(t)
	ctx := context.Background()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	resource := l.ts.URL + "/v1"
	if err := hub.SaveCredential(hub.Credential{Resource: resource, Principal: "driver", Kind: hub.KindDevice, AccessToken: l.driver}); err != nil {
		t.Fatal(err)
	}

	// The claim names the agent principal it is for: the lease's owner is
	// claude and its dispatcher the driver principal.
	if status, rep := l.command(l.person, hub.Command{Op: factory.OpClaim, Item: l.x, For: "claude"}); status == 200 {
		t.Fatalf("AC1: a person claimed for an agent: %+v", rep.Result)
	}
	if status, _ := l.command(l.driver, hub.Command{Op: factory.OpClaim, Item: l.x, For: "lazy"}); status == 200 {
		t.Fatal("AC1: a claim for a principal lacking the station's role was accepted")
	}
	epoch := l.claim(l.driver, l.x, "claude")
	s, err := l.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if lease := s.Items[l.x].Lease; lease.Owner != "claude" || lease.Dispatcher != "driver" || lease.Epoch != epoch {
		t.Fatalf("AC1: lease %+v, want owner claude dispatched by driver at epoch %d", lease, epoch)
	}

	cred, err := hub.LeaseExchange{Hub: l.ts.URL, Driver: "driver"}.LeaseCredential(ctx, "claude", l.x, epoch)
	if err != nil {
		t.Fatalf("AC1: exchange: %v\n%s", err, l.logs.String())
	}
	if cred == l.driver || cred == l.person {
		t.Fatal("AC1: the exchange returned the driver's grant or a sign-in")
	}
	rep, err := l.client(cred).Snapshot(ctx)
	if err != nil || rep.Principal != "claude" {
		t.Fatalf("AC1: /v1 with the lease credential: %v %q", err, rep.Principal)
	}
	all, err := l.srv.Store.Tokens()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range all {
		if g.Kind == auth.KindLease && (g.Principal != "claude" || g.Item != l.x || g.Epoch != epoch || g.Dispatcher != "driver" || g.Host != "nuc-driver") {
			t.Errorf("AC1: lease grant %+v", g)
		}
	}
	if strings.Contains(l.logs.String(), cred) || strings.Contains(l.logs.String(), l.driver) {
		t.Error("AC1: a bearer appears in the log")
	}

	minted := l.leaseGrants()
	for _, tc := range []struct {
		name, subject, principal, item string
		epoch                          uint64
	}{
		{"no lease on the item", l.driver, "claude", l.y, 1},
		{"another epoch", l.driver, "claude", l.x, epoch + 1},
		{"a lease owned by another principal", l.driver, "codex", l.x, epoch},
		{"a dispatcher other than the lease's", l.driver2, "claude", l.x, epoch},
		{"a person's sign-in as the subject", l.person, "claude", l.x, epoch},
		{"a lease credential as the subject", cred, "claude", l.x, epoch},
	} {
		if status, out := l.exchange(tc.subject, tc.principal, tc.item, tc.epoch); status != 403 || out["access_token"] != nil {
			t.Errorf("AC1: %s: %d %v, want 403 and nothing minted", tc.name, status, out)
		}
	}
	if _, err := (hub.LeaseExchange{Hub: l.ts.URL, Driver: "driver"}).LeaseCredential(ctx, "codex", l.x, epoch); err == nil {
		t.Error("AC1: the client accepted a refused exchange")
	}
	if err := hub.SaveCredential(hub.Credential{Resource: resource, Principal: "bob", Kind: hub.KindPerson, AccessToken: l.person}); err != nil {
		t.Fatal(err)
	}
	if _, err := (hub.LeaseExchange{Hub: l.ts.URL, Driver: "bob"}).LeaseCredential(ctx, "claude", l.x, epoch); err == nil {
		t.Error("AC1: a person's sign-in in hubs.toml was exchanged")
	}
	if n := l.leaseGrants(); n != minted {
		t.Errorf("AC1: refused exchanges minted %d lease grants", n-minted)
	}
	// The lease expires: no exchange for it any more.
	l.advance(factory.LeaseSeconds*time.Second + time.Second)
	if status, _ := l.exchange(l.driver, "claude", l.x, epoch); status != 403 {
		t.Errorf("AC1: an exchange for an expired lease answered %d, want 403", status)
	}
}

// AC2: a lease credential for (claude, X, E) sends commands on X at E; a
// command on another item, at another epoch, or as another principal is
// refused with 403.
func TestLeaseCredentialScope(t *testing.T) {
	l := newLeaseEnv(t)
	epoch := l.claim(l.driver, l.x, "claude")
	l.claim(l.driver, l.y, "codex")
	cred := l.mint("claude", l.x, epoch)
	for _, c := range []hub.Command{
		{Op: "lease.check", Item: l.x, Epoch: epoch},
		{Op: factory.OpRenew, Item: l.x, Epoch: epoch},
	} {
		if status, rep := l.command(cred, c); status != 200 || rep.Principal != "claude" {
			t.Errorf("AC2: %s on its own lease: %d %s", c.Op, status, rep.Error)
		}
	}
	for name, c := range map[string]hub.Command{
		"another item":            {Op: "lease.check", Item: l.y, Epoch: 1},
		"another epoch":           {Op: "lease.check", Item: l.x, Epoch: epoch + 1},
		"no epoch":                {Op: factory.OpRenew, Item: l.x},
		"as another principal":    {Op: "lease.check", Item: l.x, Epoch: epoch, Expected: "codex"},
		"a renewal of another":    {Op: factory.OpRenew, Item: l.y, Epoch: 1},
		"an ask on another item":  {Op: "request.ask", Item: l.y, Epoch: 1, Ask: &factory.AskFile{Item: l.y, Epoch: 1}},
		"a fault on another item": {Op: "fault.record", Item: l.y, Cause: "satelle"},
		// The request is filed under Ask.Item, so naming X only on the
		// command must not pass for an unlinked request or none at all.
		"an ask naming no item":   {Op: "request.ask", Item: l.x, Epoch: epoch, Ask: &factory.AskFile{}},
		"an ask with no request":  {Op: "request.ask", Item: l.x, Epoch: epoch},
		"an ask at another epoch": {Op: "request.ask", Item: l.x, Epoch: epoch, Ask: &factory.AskFile{Item: l.x, Epoch: epoch + 1}},
	} {
		if status, rep := l.command(cred, c); status != 403 {
			t.Errorf("AC2: %s: %d %s, want 403", name, status, rep.Error)
		}
	}
}

// AC3: the credential is refused at the first request after its lease is
// fenced, released or expires; renewing the lease extends it.
func TestLeaseCredentialFollowsTheLease(t *testing.T) {
	l := newLeaseEnv(t)
	ctx := context.Background()
	alive := func(cred string) int {
		_, err := l.client(cred).Snapshot(ctx)
		return statusOf(err)
	}
	epoch := l.claim(l.driver, l.x, "claude")
	cred := l.mint("claude", l.x, epoch)
	if status := alive(cred); status != 200 {
		t.Fatalf("AC3: a fresh credential answered %d", status)
	}

	// Renewed halfway through, the lease (and the credential) outlives its
	// first term.
	l.advance(factory.LeaseSeconds * time.Second / 2)
	if status, rep := l.command(cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch}); status != 200 {
		t.Fatalf("AC3: renew: %d %s", status, rep.Error)
	}
	l.advance(factory.LeaseSeconds*time.Second/2 + 10*time.Second)
	if status := alive(cred); status != 200 {
		t.Errorf("AC3: after a renewal, past the first term, the credential answered %d", status)
	}
	// Expired: refused, reads and commands alike.
	l.advance(factory.LeaseSeconds * time.Second)
	if status := alive(cred); status != 401 {
		t.Errorf("AC3: after the lease expired the credential answered %d, want 401", status)
	}
	if status, _ := l.command(cred, hub.Command{Op: "lease.check", Item: l.x, Epoch: epoch}); status != 401 {
		t.Errorf("AC3: a command after expiry answered %d, want 401", status)
	}

	// Fenced: a new epoch replaces the lease; the old credential is refused
	// and the new one works.
	next := l.claim(l.driver, l.x, "claude")
	if next == epoch {
		t.Fatal("the claim did not move the epoch")
	}
	if status := alive(cred); status != 401 {
		t.Errorf("AC3: a fenced epoch's credential answered %d, want 401", status)
	}
	cred2 := l.mint("claude", l.x, next)
	if status := alive(cred2); status != 200 {
		t.Fatalf("AC3: the new epoch's credential answered %d", status)
	}

	// Released: refused.
	if err := l.srv.Factory.Release("claude", l.x, next); err != nil {
		t.Fatal(err)
	}
	if status := alive(cred2); status != 401 {
		t.Errorf("AC3: a released lease's credential answered %d, want 401", status)
	}

	// Revoking the driver's device grant ends the credentials minted from
	// it at the next request, though their lease lives on.
	third := l.claim(l.driver, l.x, "claude")
	cred3 := l.mint("claude", l.x, third)
	if status := alive(cred3); status != 200 {
		t.Fatalf("AC3: the third epoch's credential answered %d", status)
	}
	grants, err := l.srv.Store.Grants()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.Kind == auth.KindDevice && g.Principal == "driver" {
			if err := l.srv.Store.RevokeGrant(g.ID); err != nil {
				t.Fatalf("revoke: %v", err)
			}
		}
	}
	if status := alive(cred3); status != 401 {
		t.Errorf("AC3: after the driver's grant was revoked its session's credential answered %d, want 401", status)
	}
}

// AC4: a lease credential sending answer, escape, policy.apply, grant
// administration (hub tokens, grants) or invitation commands is refused
// with 403, as is anything else outside a lease's list (default deny). Every surface that knows no
// scopes refuses it too.
func TestLeaseCredentialRefusesPersonActs(t *testing.T) {
	l := newLeaseEnv(t)
	epoch := l.claim(l.driver, l.x, "claude")
	cred := l.mint("claude", l.x, epoch)
	for _, c := range []hub.Command{
		{Op: "request.answer", Item: l.x, Epoch: epoch, Answer: "approve"},
		{Op: "escape", Item: l.x, Epoch: epoch},
		{Op: "policy.apply", Item: l.x, Epoch: epoch, Revision: policyRevision},
		{Op: "policy.apply", Revision: policyRevision},
		{Op: "token.add", Item: "claude"},
		{Op: "token.ls"},
		{Op: "token.rm", Item: "x"},
		{Op: "grants.ls"},
		{Op: "grant.rm", Item: "x"},
		{Op: "invitation.create", Item: "claude"},
		{Op: "principal.add", Item: "mallory", Grant: &kernel.Principal{Roles: []string{"owner"}}},
		{Op: factory.OpClaim, Item: l.y},
		{Op: factory.OpRelease, Item: l.x, Epoch: epoch},
		{Op: "story.done", Item: l.x},
		{Op: "renew.bound", Item: l.x, Epoch: epoch},
	} {
		if status, rep := l.command(cred, c); status != 403 {
			t.Errorf("AC4: %s: %d %s, want 403", c.Op, status, rep.Error)
		}
	}
	if _, err := l.srv.Store.Authenticate(cred); !errors.Is(err, hub.ErrScoped) {
		t.Errorf("AC4: an unscoped surface authenticated a lease credential: %v", err)
	}
	if status, rep := l.command(cred, hub.Command{Op: "lease.check", Item: l.x, Epoch: epoch}); status != 200 {
		t.Errorf("AC4: the credential's own lease.check: %d %s", status, rep.Error)
	}
}

func TestAC4OnlyTheLeaseOwnerOrItsDispatcherHoldsAnItemForContainment(t *testing.T) {
	l := newLeaseEnv(t)
	epoch := l.claim(l.driver, l.x, "claude")
	hold := hub.Command{Op: factory.OpContainment, Item: l.x, Epoch: epoch, Evidence: `{"paths":["/elsewhere"]}`}
	for name, bearer := range map[string]string{"another driver": l.driver2, "a person": l.person} {
		if status, rep := l.command(bearer, hold); status == 200 {
			t.Errorf("AC4: %s held another principal's item: %s", name, rep.Error)
		}
	}
	snap, err := l.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := snap.Items[l.x]; it.Hold != nil || it.Lease == nil {
		t.Fatalf("AC4: a refused containment hold changed the item: %+v", it)
	}
	cred := l.mint("claude", l.x, epoch)
	if status, rep := l.command(cred, hold); status != 200 {
		t.Fatalf("AC4: the lease's own containment hold: %d %s", status, rep.Error)
	}
	snap, err = l.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := snap.Items[l.x]; it.Hold == nil || it.Hold.Obligation != factory.Containment || it.Lease != nil {
		t.Fatalf("AC4: the owner's containment hold: %+v", it)
	}
}
