package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
)

// lastEvent is the newest event of the env's factory.
func (l *leaseEnv) lastEvent() factory.Event {
	l.t.Helper()
	s, err := l.srv.Factory.Snapshot()
	if err != nil {
		l.t.Fatal(err)
	}
	return s.Events[len(s.Events)-1]
}

// The host and session an entry records come from the verified token: a
// command that leaves them out records the token's. For one release a
// command naming another is recorded as sent, counted in
// satelle_origin_mismatch_total and logged with its grant, never refused; a
// token naming no host (a sign-in issued without a host label) records no
// host the command names. A device grant names its host, a lease credential
// its device grant's host and the session bound to its lease.
func TestEntryHostAndSessionComeFromTheToken(t *testing.T) {
	l := newLeaseEnv(t)
	count := func(field, outcome string) int64 { return l.srv.Metrics.Origins("", field, outcome) }

	// The driver's device grant was issued to host nuc-driver.
	epoch := l.claim(l.driver, l.x, "claude")
	if e := l.lastEvent(); e.Host != "nuc-driver" {
		t.Fatalf("the claim recorded host %q, want the device grant's nuc-driver", e.Host)
	}
	if status, rep := l.command(l.driver, hub.Command{Op: factory.OpClaim, Item: l.y, For: "codex", Origin: factory.Origin{Host: "elsewhere"}}); status != 200 {
		t.Fatalf("observing, the driver naming another host was refused: %d %s", status, rep.Error)
	}
	if e := l.lastEvent(); e.Host != "elsewhere" || count("host", "recorded") != 1 {
		t.Fatalf("observing, the mismatch recorded host %q and counted %d, want elsewhere and 1", e.Host, count("host", "recorded"))
	}
	if !strings.Contains(l.logs.String(), `origin recorded: factory  principal driver grant `) || !strings.Contains(l.logs.String(), `the token names host "nuc-driver", the command "elsewhere"`) {
		t.Fatalf("the mismatch was not logged with its grant and hosts:\n%s", l.logs.String())
	}

	// A sign-in issued with no host label names no host: observing, the host
	// a command names is recorded, unvouched, and counted; a command naming
	// none records no host, not the hub machine's.
	if status, rep := l.command(l.person, hub.Command{Op: "principal.add", Item: "smith", Grant: &kernel.Principal{Roles: []string{"worker"}}, Origin: factory.Origin{Host: "laptop"}}); status != 200 {
		t.Fatalf("a sign-in with no host label naming a host: %d %s", status, rep.Error)
	}
	if e := l.lastEvent(); e.Host != "laptop" || count("host", "unvouched") != 1 {
		t.Fatalf("observing, a sign-in with no host label recorded host %q (unvouched %d), want laptop and 1", e.Host, count("host", "unvouched"))
	}
	if status, rep := l.command(l.person, hub.Command{Op: "principal.add", Item: "jones", Grant: &kernel.Principal{Roles: []string{"worker"}}}); status != 200 {
		t.Fatalf("a sign-in with no host label naming none: %d %s", status, rep.Error)
	}
	if e := l.lastEvent(); e.Host != "" {
		t.Fatalf("a sign-in with no host label naming none recorded host %q, want none", e.Host)
	}

	// A lease credential acts as its device grant's host and as the session
	// bound to its lease.
	cred := l.mint("claude", l.x, epoch)
	if status, rep := l.command(cred, hub.Command{Op: factory.OpBind, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-real"}}); status != 200 {
		t.Fatalf("bind the lease to its session: %d %s", status, rep.Error)
	}
	if status, rep := l.command(cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch}); status != 200 {
		t.Fatalf("renew with the lease credential: %d %s", status, rep.Error)
	}
	if e := l.lastEvent(); e.Host != "nuc-driver" || e.Session != "s-real" {
		t.Fatalf("the renewal recorded host %q session %q, want nuc-driver and s-real", e.Host, e.Session)
	}
	if status, rep := l.command(cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-other"}}); status != 200 || count("session", "recorded") != 1 {
		t.Fatalf("observing, a lease credential naming another session: %d %s, counted %d", status, rep.Error, count("session", "recorded"))
	}
	rec := httptest.NewRecorder()
	l.srv.Metrics.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `satelle_origin_mismatch_total{factory="",field="host",outcome="recorded"} 1`) {
		t.Fatalf("/metrics does not count the mismatch:\n%s", rec.Body.String())
	}
}

// Once enforced (SATELLE_SERVER_ENFORCE_ORIGIN=1) a command naming a host
// or session other than its token's is refused, naming the repair, and
// writes nothing; a token naming no host is still not refused.
func TestEntryHostAndSessionEnforced(t *testing.T) {
	l := newLeaseEnvWith(t, func(c *server.Config) { c.EnforceOrigin = true })
	refused := func(what, bearer, repair string, c hub.Command) {
		t.Helper()
		before := l.lastEvent().Hash
		_, err := l.client(bearer).Command(t.Context(), c)
		if statusOf(err) != http.StatusForbidden || !strings.Contains(err.Error(), repair) {
			t.Fatalf("%s: %v", what, err)
		}
		if l.lastEvent().Hash != before {
			t.Fatalf("%s: the refused command wrote an entry", what)
		}
	}
	refused("the driver writing as another host", l.driver, "sign in again from this host", hub.Command{Op: factory.OpClaim, Item: l.x, For: "claude", Origin: factory.Origin{Host: "elsewhere"}})
	refused("the driver claiming the driver lease for another host", l.driver, "sign in again from this host", hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "elsewhere", Version: "test"}})
	if status, rep := l.command(l.person, hub.Command{Op: "principal.add", Item: "smith", Grant: &kernel.Principal{Roles: []string{"worker"}}, Origin: factory.Origin{Host: "laptop"}}); status != 200 || l.lastEvent().Host != "" {
		t.Fatalf("enforcing, a sign-in with no host label naming a host: %d %s, host %q, want none recorded", status, rep.Error, l.lastEvent().Host)
	}
	if n := l.srv.Metrics.Origins("", "host", "cleared"); n != 1 {
		t.Fatalf("cleared hosts counted %d, want 1", n)
	}
	epoch := l.claim(l.driver, l.x, "claude")
	cred := l.mint("claude", l.x, epoch)
	if status, rep := l.command(cred, hub.Command{Op: factory.OpBind, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-real"}}); status != 200 {
		t.Fatalf("bind the lease to its session: %d %s", status, rep.Error)
	}
	refused("a lease credential writing as another session", cred, "act from the session that bound the lease", hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-other"}})
	refused("a lease credential writing as another host", cred, "sign in again from this host", hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch, Origin: factory.Origin{Host: "elsewhere"}})
	refused("a lease credential's late observation from another session", cred, "act from the session that bound the lease", hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch,
		Observations: []factory.LateObservation{{Origin: factory.Origin{Session: "s-other"}}}})
	if n := l.srv.Metrics.Origins("", "session", "refused"); n != 2 {
		t.Fatalf("refused sessions counted %d, want 2", n)
	}
}

// SATELLE_SERVER_ENFORCE_ORIGIN=1 turns enforcement on; unset or any other
// value leaves the hub observing.
func TestEnforceOriginSetting(t *testing.T) {
	for value, want := range map[string]bool{"1": true, "": false, "0": false, "yes": false} {
		cfg := server.FromEnv(func(k string) string {
			if k == server.EnforceOriginSetting {
				return value
			}
			return ""
		})
		if cfg.EnforceOrigin != want {
			t.Errorf("%s=%q: EnforceOrigin %v, want %v", server.EnforceOriginSetting, value, cfg.EnforceOrigin, want)
		}
	}
}
