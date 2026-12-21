package hub

import (
	"errors"
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
)

// The host and session an entry records come from the verified token, never
// from fields the client sends (Fable's split design, section 7). A command
// may leave them out, and the hub fills them from the token; an entry whose
// token names no host and whose command names none records no host, never
// the hub machine's name. A command naming another host or session than its
// token's is a mismatch, and one naming a host its token does not name is
// unvouched: for one release both are counted and logged
// (OriginPolicy.Mismatch) and recorded as sent. Once OriginPolicy.Enforce is
// set a mismatch is refused with 403 naming the repair, and an unvouched
// host is not recorded (the person is never refused for it).

// TokenOrigin is what the token behind a bearer says of where it acts: the
// host label its grant was issued to (a device grant's, its lease
// credentials', a sign-in's host label; "" when it names none) and the grant
// it belongs to, for the log. Known is false when the authenticator cannot
// tell (a token file), and the command's hosts then stay as sent.
type TokenOrigin struct {
	Host  string
	Known bool
	Grant string
}

// OriginAuthenticator is a KindAuthenticator that also reports, from the
// same lookup, the token's origin, so a command is authenticated once.
type OriginAuthenticator interface {
	AuthenticateOrigin(bearer string) (principal, kind string, scope *Scope, origin TokenOrigin, err error)
}

// OriginPolicy decides what the hub does with a command naming a host or
// session other than its token's.
type OriginPolicy struct {
	// Enforce refuses such a command (403); otherwise it is recorded as sent.
	Enforce bool
	// Mismatch, when set, is told of every mismatch, refused or not, and of
	// a host recorded as none because the token names none.
	Mismatch func(OriginMismatch)
}

// OriginMismatch is one field of a command that its token does not vouch
// for: Field is host, session, driver host or retire host; Token what the
// token names ("" for none: the host is unvouched) and Sent what the
// command named.
type OriginMismatch struct {
	Principal, Grant  string
	Field             string
	Token, Sent       string
	Refused, Recorded bool // Recorded: the entry records Sent
}

// ErrOriginMismatch refuses a command naming a host or session its token
// was not issued for.
var ErrOriginMismatch = errors.New("the command names a host or session its token was not issued for")

// authenticateOrigin is authenticate that also answers the token's origin,
// in the one lookup when a knows it.
func authenticateOrigin(a Authenticator, bearer string) (string, string, *Scope, TokenOrigin, error) {
	switch x := a.(type) {
	case Chain:
		// The last refusal that says more than ErrUnauthenticated is kept
		// (an expired signed token, or an opaque one after the opaque-token
		// setting), as Chain.AuthenticateKind keeps it.
		last := ErrUnauthenticated
		for _, one := range x {
			principal, kind, scope, origin, err := authenticateOrigin(one, bearer)
			if !errors.Is(err, ErrUnauthenticated) {
				return principal, kind, scope, origin, err
			}
			if err != ErrUnauthenticated {
				last = err
			}
		}
		return "", "", nil, TokenOrigin{}, last
	case OriginAuthenticator:
		return x.AuthenticateOrigin(bearer)
	}
	principal, kind, scope, err := authenticate(a, bearer)
	return principal, kind, scope, TokenOrigin{}, err
}

// bindOrigin makes the hosts and session c records its token's. session is
// the session bound to a lease credential's lease ("" for any other token).
// It returns the refusal, when p enforces and c names another.
func (p OriginPolicy) bindOrigin(c *Command, principal string, o TokenOrigin, session string) error {
	var refusal error
	check := func(field string, sent *string, verified string, fill, clear bool) {
		switch {
		case *sent == verified:
		case *sent == "" && fill:
			*sent = verified
		case verified == "" && clear:
			// The token names no host, and the person is never locked out
			// for it. For one release the host sent is recorded, unvouched,
			// and reported; once enforced the entry records no host.
			p.report(OriginMismatch{Principal: principal, Grant: o.Grant, Field: field, Sent: *sent, Recorded: !p.Enforce})
			if p.Enforce {
				*sent = ""
			}
		default:
			m := OriginMismatch{Principal: principal, Grant: o.Grant, Field: field, Token: verified, Sent: *sent, Refused: p.Enforce, Recorded: !p.Enforce}
			p.report(m)
			if p.Enforce && refusal == nil {
				refusal = m.err()
			}
		}
	}
	if o.Known {
		check("host", &c.Origin.Host, o.Host, true, true)
		c.Origin.Unhosted = c.Origin.Host == ""
		for i := range c.Observations {
			check("host", &c.Observations[i].Origin.Host, o.Host, true, true)
			c.Observations[i].Origin.Unhosted = c.Observations[i].Origin.Host == ""
		}
		// The driver's host and the host hub retire hands the factory back
		// to are arguments the command needs: never filled or cleared, and
		// checked only against a token that names a host.
		if c.Driver != nil && o.Host != "" {
			check("driver host", &c.Driver.Host, o.Host, false, false)
		}
		if c.Host != "" && o.Host != "" {
			check("retire host", &c.Host, o.Host, false, false)
		}
	}
	if session != "" {
		check("session", &c.Origin.Session, session, true, false)
		for i := range c.Observations {
			check("session", &c.Observations[i].Origin.Session, session, true, false)
		}
	}
	return refusal
}

func (p OriginPolicy) report(m OriginMismatch) {
	if p.Mismatch != nil {
		p.Mismatch(m)
	}
}

// err is the refusal of m, naming the repair.
func (m OriginMismatch) err() error {
	if m.Field == "session" {
		return fmt.Errorf("%w: this lease credential is bound to session %q and the command names session %q; act from the session that bound the lease, or release the lease and claim it again from this one",
			ErrOriginMismatch, m.Token, m.Sent)
	}
	return fmt.Errorf("%w: the token was issued for host %q and the command names %s %q; sign in again from this host (satelle login, or satelle login --device for an agent host) so its token is issued for %q, and make the host in hub.local.toml, when set, the same name",
		ErrOriginMismatch, m.Token, m.Field, m.Sent, m.Sent)
}

// verifyOrigin binds c's origin to its token's under h's policy, and answers
// the status and message of a refusal, or 0.
func (h Server) verifyOrigin(principal string, o TokenOrigin, scope *Scope, s *factory.State, c *Command) (int, string) {
	session := ""
	if scope != nil {
		if it := s.Items[scope.Item]; it != nil && it.Lease != nil && it.Lease.Epoch == scope.Epoch {
			session = it.Lease.Session
		}
	}
	if err := h.Origin.bindOrigin(c, principal, o, session); err != nil {
		return 403, err.Error()
	}
	return 0, ""
}
