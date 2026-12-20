package hub

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/orbelle/satelle/v2/factory"
)

// ErrUnauthenticated is a bearer no authenticator knows (401).
var ErrUnauthenticated = errors.New("invalid hub token")

// ErrNotMember is a valid sign-in bearer whose account is bound to no
// principal of this factory (403). Such a bearer reads nothing.
var ErrNotMember = errors.New("not a member of this factory")

// Authenticator decides which principal a bearer is (SPEC 17.3). The hub
// never decides roles: a principal and its roles stay on the ledger.
type Authenticator interface {
	// Authenticate returns the principal of bearer, ErrUnauthenticated when
	// it knows no such bearer, or ErrNotMember for a known but unbound one.
	Authenticate(bearer string) (string, error)
}

// CredentialTokenFile is the credential kind of a hub token file (hub
// token add), as GET /v1/whoami reports it.
const CredentialTokenFile = "token-file"

// KindAuthenticator is an Authenticator that also reports, in the same
// lookup, the kind of credential the bearer is (person, device or lease for
// a sign-in grant; token-file for a hub token file) and, for a lease
// credential, its scope. The hub decides credential-kind checks from this
// answer only, so a credential that lapses after authentication cannot be
// mistaken for another kind.
type KindAuthenticator interface {
	AuthenticateKind(bearer string) (principal, kind string, scope *Scope, err error)
}

// authenticate asks a for bearer's principal, credential kind and scope. An
// authenticator that cannot report a kind answers kind "" (KindLease for a
// scoped bearer), which every kind check treats as unknown and refuses.
func authenticate(a Authenticator, bearer string) (string, string, *Scope, error) {
	if k, ok := a.(KindAuthenticator); ok {
		return k.AuthenticateKind(bearer)
	}
	if s, ok := a.(ScopedAuthenticator); ok {
		principal, scope, err := s.AuthenticateScoped(bearer)
		if scope != nil {
			return principal, KindLease, scope, err
		}
		return principal, "", nil, err
	}
	principal, err := a.Authenticate(bearer)
	return principal, "", nil, err
}

// TokenFiles authenticates today's hub token files: one file per SHA-256
// digest under Dir/tokens holding its principal (hub token add).
type TokenFiles struct{ Dir string }

func (t TokenFiles) Authenticate(bearer string) (string, error) {
	if len(bearer) != 64 {
		return "", ErrUnauthenticated
	}
	principal, err := os.ReadFile(tokenPath(t.Dir, bearer))
	if err != nil || len(principal) == 0 {
		return "", ErrUnauthenticated
	}
	return string(principal), nil
}

func (t TokenFiles) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	principal, err := t.Authenticate(bearer)
	if err != nil {
		return "", "", nil, err
	}
	return principal, CredentialTokenFile, nil, nil
}

// Chain tries each authenticator in order. The first that knows the bearer
// answers, so a sign-in record is consulted before token files.
type Chain []Authenticator

func (c Chain) Authenticate(bearer string) (string, error) {
	principal, _, scope, err := c.AuthenticateKind(bearer)
	if err == nil && scope != nil {
		return "", ErrScoped
	}
	return principal, err
}

func (c Chain) AuthenticateKind(bearer string) (string, string, *Scope, error) {
	last := ErrUnauthenticated
	for _, a := range c {
		principal, kind, scope, err := authenticate(a, bearer)
		if !errors.Is(err, ErrUnauthenticated) {
			return principal, kind, scope, err
		}
		if err.Error() != ErrUnauthenticated.Error() {
			last = err // a reason worth saying (expired, revoked, ...)
		}
	}
	return "", "", nil, last
}

// ErrScoped refuses a lease credential (SPEC 17.3, 22.5 decision 2) where it
// may not act: an operation outside its lease's list, another item or epoch,
// or any surface that only a person or the driver uses (403).
var ErrScoped = errors.New("a lease credential acts only on its own item and epoch, and never as a person or the driver")

// Scope is what a lease credential is bound to: its principal holds it only
// while the lease of Item at Epoch is live (owner, epoch and expiry by the
// hub's clock), so it ends when the lease is fenced, released or expires and
// lives as long as the lease is renewed.
type Scope struct {
	Item  string
	Epoch uint64
}

// ScopedAuthenticator is an Authenticator that also knows lease credentials.
// AuthenticateScoped returns the principal and, for a lease credential, its
// scope (nil for any other bearer). Authenticate refuses a lease credential
// with ErrScoped, so a surface that knows nothing of scopes never accepts
// one.
type ScopedAuthenticator interface {
	Authenticator
	AuthenticateScoped(bearer string) (string, *Scope, error)
}

// AuthenticateScoped asks a for bearer's principal and scope: through
// AuthenticateKind or AuthenticateScoped when a knows scopes, else
// Authenticate with no scope.
func AuthenticateScoped(a Authenticator, bearer string) (string, *Scope, error) {
	principal, _, scope, err := authenticate(a, bearer)
	return principal, scope, err
}

func (c Chain) AuthenticateScoped(bearer string) (string, *Scope, error) {
	principal, _, scope, err := c.AuthenticateKind(bearer)
	return principal, scope, err
}

// Live reports why the lease scope s of principal no longer holds in state
// at now (Unix milliseconds on the hub's clock), or nil while it does.
func (s Scope) Live(state *factory.State, principal string, now int64) error {
	it := state.Items[s.Item]
	switch {
	case it == nil || it.Lease == nil:
		return fmt.Errorf("lease credential: %s holds no lease (released, presented or settled)", s.Item)
	case it.Lease.Epoch != s.Epoch:
		return fmt.Errorf("lease credential: %s epoch %d is fenced (the lease is at epoch %d)", s.Item, s.Epoch, it.Lease.Epoch)
	case it.Lease.Owner != principal:
		return fmt.Errorf("lease credential: %s epoch %d is not %s's", s.Item, s.Epoch, principal)
	case it.Lease.Until <= now:
		return fmt.Errorf("lease credential: the lease of %s epoch %d expired", s.Item, s.Epoch)
	}
	return nil
}

// LeaseOps are the /v1 commands a lease credential may send, each on its
// own item and live epoch (SPEC 22.5 decision 2). Everything else is
// refused with 403 (default deny).
var LeaseOps = []string{"lease.check", factory.OpRenew, factory.OpBind, factory.OpPush, factory.OpPushed,
	"push.diverged", factory.OpPresent, "request.ask", "fault.record", "observe", OpObserveBatch, factory.OpContainment, OpRecordAttach, factory.OpCannot}

// Permit decides whether a lease credential scoped to s may send c: an
// operation of LeaseOps naming s's item, and s's epoch wherever the command
// carries one. It returns ErrScoped, wrapped with the reason, otherwise.
func (s Scope) Permit(c Command) error {
	if !slices.Contains(LeaseOps, c.Op) {
		return fmt.Errorf("%w: %s is not a lease's operation", ErrScoped, c.Op)
	}
	item, epoch := c.Item, c.Epoch
	switch c.Op {
	case OpObserveBatch:
		if len(c.Observations) == 0 {
			return fmt.Errorf("%w: missing observations", ErrScoped)
		}
		for _, o := range c.Observations {
			if err := s.Permit(Command{Op: "observe", Observation: &o.Observation}); err != nil {
				return err
			}
		}
		return nil
	case "observe":
		if c.Observation == nil {
			return fmt.Errorf("%w: missing observation", ErrScoped)
		}
		if o := c.Observation; o.LeaseItem != "" && o.LeaseItem != o.Item {
			return fmt.Errorf("%w: observe names %q under the lease of %q", ErrScoped, o.Item, o.LeaseItem)
		}
		item, epoch = c.Observation.Item, c.Observation.Epoch
	case "request.ask":
		// Apply files the request under c.Ask.Item (not c.Item) at
		// c.Ask.Epoch, or c.Epoch when the request carries none, so those
		// are what the scope is checked against.
		if c.Ask == nil {
			return fmt.Errorf("%w: missing request", ErrScoped)
		}
		item, epoch = c.Ask.Item, cmp.Or(c.Ask.Epoch, epoch)
	}
	switch {
	case item != s.Item:
		return fmt.Errorf("%w: %s names %q, the credential's item is %s", ErrScoped, c.Op, item, s.Item)
	case epoch != 0 && epoch != s.Epoch:
		return fmt.Errorf("%w: %s names epoch %d, the credential's epoch is %d", ErrScoped, c.Op, epoch, s.Epoch)
	case epoch == 0 && c.Op != "fault.record" && c.Op != "observe":
		return fmt.Errorf("%w: %s needs the lease epoch", ErrScoped, c.Op)
	}
	return nil
}

var (
	_ KindAuthenticator = TokenFiles{}
	_ KindAuthenticator = Chain{}
)
