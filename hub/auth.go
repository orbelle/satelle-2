package hub

import (
	"errors"
	"os"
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
