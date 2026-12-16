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

// Chain tries each authenticator in order. The first that knows the bearer
// answers, so a sign-in record is consulted before token files.
type Chain []Authenticator

func (c Chain) Authenticate(bearer string) (string, error) {
	for _, a := range c {
		principal, err := a.Authenticate(bearer)
		if !errors.Is(err, ErrUnauthenticated) {
			return principal, err
		}
	}
	return "", ErrUnauthenticated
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
// AuthenticateScoped when a knows scopes, else Authenticate with no scope.
func AuthenticateScoped(a Authenticator, bearer string) (string, *Scope, error) {
	if s, ok := a.(ScopedAuthenticator); ok {
		return s.AuthenticateScoped(bearer)
	}
	principal, err := a.Authenticate(bearer)
	return principal, nil, err
}

func (c Chain) AuthenticateScoped(bearer string) (string, *Scope, error) {
	for _, a := range c {
		principal, scope, err := AuthenticateScoped(a, bearer)
		if !errors.Is(err, ErrUnauthenticated) {
			return principal, scope, err
		}
	}
	return "", nil, ErrUnauthenticated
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
// refused with 403 (default deny): the full table, and the test over every
// operation, are docs/stories-self-hosting/21.
var LeaseOps = []string{"lease.check", factory.OpRenew, factory.OpBind, factory.OpPush, factory.OpPushed,
	"push.diverged", factory.OpPresent, "request.ask", "fault.record", "observe"}

// Permit decides whether a lease credential scoped to s may send c: an
// operation of LeaseOps naming s's item, and s's epoch wherever the command
// carries one. It returns ErrScoped, wrapped with the reason, otherwise.
func (s Scope) Permit(c Command) error {
	if !slices.Contains(LeaseOps, c.Op) {
		return fmt.Errorf("%w: %s is not a lease's operation", ErrScoped, c.Op)
	}
	item, epoch := c.Item, c.Epoch
	switch c.Op {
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
