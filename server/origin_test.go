package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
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

// The host and session an entry records come from the verified token, never
// from fields the client sends: a command that leaves them out records the
// token's, and one naming another host or session is refused and writes
// nothing. A device grant names its host, a lease credential its device
// grant's host and the session bound to its lease, and a sign-in issued
// without a host label names none.
func TestEntryHostAndSessionComeFromTheToken(t *testing.T) {
	l := newLeaseEnv(t)
	refused := func(what string, bearer string, c hub.Command) {
		t.Helper()
		before := l.lastEvent().Hash
		status, rep := l.command(bearer, c)
		if status != http.StatusForbidden || !strings.Contains(rep.Error+errorText(l, bearer, c), "its token was not issued for") {
			t.Fatalf("%s: %d %q", what, status, rep.Error)
		}
		if l.lastEvent().Hash != before {
			t.Fatalf("%s: the refused command wrote an entry", what)
		}
	}

	// The driver's device grant was issued to host nuc-driver.
	refused("the driver writing as another host", l.driver, hub.Command{Op: factory.OpClaim, Item: l.x, For: "claude", Origin: factory.Origin{Host: "elsewhere"}})
	refused("the driver claiming the driver lease for another host", l.driver, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "elsewhere", Version: "test"}})
	epoch := l.claim(l.driver, l.x, "claude")
	if e := l.lastEvent(); e.Host != "nuc-driver" {
		t.Fatalf("the claim recorded host %q, want the device grant's nuc-driver", e.Host)
	}

	// A sign-in issued with no host label names no host: a command naming
	// one is refused.
	refused("a sign-in with no host label naming a host", l.person, hub.Command{Op: "principal.add", Item: "smith", Origin: factory.Origin{Host: "laptop"}})

	// A lease credential acts as its device grant's host and, once its lease
	// is bound to a session, as that session only.
	cred := l.mint("claude", l.x, epoch)
	if status, rep := l.command(cred, hub.Command{Op: factory.OpBind, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-real"}}); status != 200 {
		t.Fatalf("bind the lease to its session: %d %s", status, rep.Error)
	}
	refused("a lease credential writing as another session", cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch, Origin: factory.Origin{Session: "s-other"}})
	refused("a lease credential writing as another host", cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch, Origin: factory.Origin{Host: "elsewhere"}})
	refused("a lease credential's late observation from another session", cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch,
		Observations: []factory.LateObservation{{Origin: factory.Origin{Session: "s-other"}}}})
	if status, rep := l.command(cred, hub.Command{Op: factory.OpRenew, Item: l.x, Epoch: epoch}); status != 200 {
		t.Fatalf("renew with the lease credential: %d %s", status, rep.Error)
	}
	if e := l.lastEvent(); e.Host != "nuc-driver" || e.Session != "s-real" {
		t.Fatalf("the renewal recorded host %q session %q, want nuc-driver and s-real", e.Host, e.Session)
	}
}

// errorText is the error of a refused command as the client reports it.
func errorText(l *leaseEnv, bearer string, c hub.Command) string {
	_, err := l.client(bearer).Command(l.t.Context(), c)
	if err == nil {
		return ""
	}
	return err.Error()
}
