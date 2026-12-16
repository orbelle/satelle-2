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

// CredentialTokenFile is the credential kind of a hub token file (hub
// token add), as GET /v1/whoami reports it.
const CredentialTokenFile = "token-file"

// KindAuthenticator is an Authenticator that also reports, in the same
// lookup, the kind of credential the bearer is (person, device or lease for
// a sign-in grant; token-file for a hub token file). The hub decides
// credential-kind checks from this answer only, so a credential that lapses
// after authentication cannot be mistaken for another kind.
type KindAuthenticator interface {
	AuthenticateKind(bearer string) (principal, kind string, err error)
}

// authenticate asks a for bearer's principal and credential kind. An
// authenticator that cannot report a kind answers kind "", which every
// kind check treats as unknown and refuses.
func authenticate(a Authenticator, bearer string) (string, string, error) {
	if k, ok := a.(KindAuthenticator); ok {
		return k.AuthenticateKind(bearer)
	}
	principal, err := a.Authenticate(bearer)
	return principal, "", err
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

func (t TokenFiles) AuthenticateKind(bearer string) (string, string, error) {
	principal, err := t.Authenticate(bearer)
	if err != nil {
		return "", "", err
	}
	return principal, CredentialTokenFile, nil
}

// Chain tries each authenticator in order. The first that knows the bearer
// answers, so a sign-in record is consulted before token files.
type Chain []Authenticator

func (c Chain) Authenticate(bearer string) (string, error) {
	principal, _, err := c.AuthenticateKind(bearer)
	return principal, err
}

func (c Chain) AuthenticateKind(bearer string) (string, string, error) {
	for _, a := range c {
		principal, kind, err := authenticate(a, bearer)
		if !errors.Is(err, ErrUnauthenticated) {
			return principal, kind, err
		}
	}
	return "", "", ErrUnauthenticated
}
