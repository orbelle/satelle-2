package hub

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

// countedOrigins is an OriginAuthenticator that counts its lookups.
type countedOrigins struct {
	bearers
	hosts        map[string]string
	origin, kind atomic.Int64
}

func (c *countedOrigins) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	c.kind.Add(1)
	p, err := c.bearers.Authenticate(bearer)
	return p, KindPerson, nil, err
}

func (c *countedOrigins) AuthenticateOrigin(bearer string) (string, string, *Scope, TokenOrigin, error) {
	c.origin.Add(1)
	p, err := c.bearers.Authenticate(bearer)
	return p, KindPerson, nil, TokenOrigin{Host: c.hosts[bearer], Known: true, Grant: "grant-" + bearer}, err
}

type originHub struct {
	*driverHub
	auth    *countedOrigins
	reports []OriginMismatch
}

func newOriginHub(t *testing.T, enforce bool) *originHub {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	x := &originHub{driverHub: &driverHub{t: t, f: f}}
	x.auth = &countedOrigins{bearers: bearers{"nuc": "bob", "none": "bob"}, hosts: map[string]string{"nuc": "nuc"}}
	h := Server{Factory: f, Auth: Chain{x.auth}, Origin: OriginPolicy{Enforce: enforce, Mismatch: func(m OriginMismatch) { x.reports = append(x.reports, m) }}}
	x.srv = httptest.NewServer(h)
	t.Cleanup(x.srv.Close)
	return x
}

// add sends principal.add of name as bob from the token bearer, the
// command naming host sent, and returns the status, the refusal and the
// host the entry recorded.
func (x *originHub) add(bearer, name, sent string) (int, string, string) {
	x.t.Helper()
	cl, err := NewClient(x.srv.URL, bearer)
	if err != nil {
		x.t.Fatal(err)
	}
	status := 200
	rep, err := cl.Command(context.Background(), Command{Op: "principal.add", Item: name, Grant: &kernel.Principal{Roles: []string{"worker"}}, Origin: factory.Origin{Host: sent}})
	if re := (pool.RemoteError{}); errors.As(err, &re) {
		status, rep.Error = re.StatusCode, err.Error()
	} else if err != nil {
		x.t.Fatal(err)
	}
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	if status != 200 {
		return status, rep.Error, ""
	}
	return status, "", last.Host
}

// A command is authenticated once: its origin comes from the same lookup as
// its principal (the guard under the store lock checks the token again, as
// it always has).
func TestCommandAuthenticatedOnce(t *testing.T) {
	x := newOriginHub(t, false)
	if status, refusal, host := x.add("nuc", "smith", "nuc"); status != 200 || host != "nuc" {
		t.Fatalf("add: %d %s, host %q", status, refusal, host)
	}
	if o, k := x.auth.origin.Load(), x.auth.kind.Load(); o != 1 || k > 1 {
		t.Fatalf("one command took %d origin and %d kind lookups, want 1 and at most 1 (the guard)", o, k)
	}
}

// For one release a mismatch is recorded as sent and reported, never
// refused; a token naming no host records none; once enforced, a mismatch is
// refused naming the repair and writes nothing.
func TestOriginMismatchReportedThenRefused(t *testing.T) {
	x := newOriginHub(t, false)
	if status, refusal, host := x.add("nuc", "smith", ""); status != 200 || host != "nuc" || len(x.reports) != 0 {
		t.Fatalf("a command naming no host: %d %s, host %q, reports %+v", status, refusal, host, x.reports)
	}
	if status, refusal, host := x.add("nuc", "jones", "laptop"); status != 200 || host != "laptop" {
		t.Fatalf("observing, a mismatch: %d %s, host %q, want recorded as sent", status, refusal, host)
	}
	if len(x.reports) != 1 || x.reports[0] != (OriginMismatch{Principal: "bob", Grant: "grant-nuc", Field: "host", Token: "nuc", Sent: "laptop", Recorded: true}) {
		t.Fatalf("the mismatch was reported as %+v", x.reports)
	}
	// A command naming no host records the hub's own, as it always has; a
	// token naming no host makes a command naming one record the same.
	_, _, hubHost := x.add("none", "green", "")
	if status, refusal, host := x.add("none", "brown", "laptop"); status != 200 || host != hubHost {
		t.Fatalf("a token naming no host: %d %s, host %q, want %q, as for a command naming none", status, refusal, host, hubHost)
	}
	if len(x.reports) != 2 || x.reports[1].Token != "" || x.reports[1].Sent != "laptop" || x.reports[1].Recorded || x.reports[1].Refused {
		t.Fatalf("the cleared host was reported as %+v", x.reports)
	}

	x = newOriginHub(t, true)
	s, _ := x.f.Snapshot()
	before := len(s.Events)
	status, refusal, _ := x.add("nuc", "jones", "laptop")
	if status != 403 || !strings.Contains(refusal, "sign in again from this host") || !strings.Contains(refusal, `issued for host "nuc"`) {
		t.Fatalf("enforcing, a mismatch: %d %s", status, refusal)
	}
	if s, _ := x.f.Snapshot(); len(s.Events) != before {
		t.Fatal("a refused command wrote an entry")
	}
	if len(x.reports) != 1 || !x.reports[0].Refused {
		t.Fatalf("the refusal was reported as %+v", x.reports)
	}
	if status, refusal, host := x.add("none", "brown", "laptop"); status != 200 || host == "laptop" {
		t.Fatalf("enforcing, a token naming no host: %d %s, host %q, want the host it named not recorded, and not refused", status, refusal, host)
	}
}
