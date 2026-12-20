package hub

import (
	"errors"
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
)

// The host and session an entry records come from the verified token, never
// from fields the client sends (Fable's split design, section 7): a command
// may leave them out, and the hub fills them from the token; a command that
// names another host or session is refused.

// HostAuthenticator is an Authenticator that knows the host label the grant
// behind a bearer was issued to: a device grant's host, its lease
// credentials', a sign-in's host label; "" when the grant names none.
type HostAuthenticator interface {
	AuthenticateHost(bearer string) (string, error)
}

// ErrHostUnknown is a HostAuthenticator's answer for a bearer that names no
// host it can check: a hub token file, or a signed token exchanged for one.
var ErrHostUnknown = errors.New("the token names no host the hub can check")

// ErrOriginMismatch refuses a command naming a host or session other than
// its token's.
var ErrOriginMismatch = errors.New("the command names a host or session its token was not issued for")

// hostOf is the host of the grant behind bearer; known is false when a can
// not tell (a token file names no host).
func hostOf(a Authenticator, bearer string) (host string, known bool, err error) {
	switch x := a.(type) {
	case Chain:
		for _, one := range x {
			if _, _, _, err := (Chain{one}).AuthenticateKind(bearer); err == nil {
				return hostOf(one, bearer)
			}
		}
		return "", false, ErrUnauthenticated
	case HostAuthenticator:
		h, err := x.AuthenticateHost(bearer)
		if errors.Is(err, ErrHostUnknown) {
			return "", false, nil
		}
		return h, err == nil, err
	}
	return "", false, nil
}

// verifyOrigin makes the host and session c records its token's: the host
// the grant was issued to, and for a lease credential the session bound to
// its lease. It answers the status and message of a refusal, or 0.
func verifyOrigin(a Authenticator, bearer string, scope *Scope, s *factory.State, c *Command) (int, string) {
	host, known, err := hostOf(a, bearer)
	if errors.Is(err, ErrUnauthenticated) || errors.Is(err, ErrNotMember) {
		return 401, ErrUnauthenticated.Error()
	} else if err != nil {
		return 503, err.Error()
	}
	session := ""
	if scope != nil {
		if it := s.Items[scope.Item]; it != nil && it.Lease != nil && it.Lease.Epoch == scope.Epoch {
			session = it.Lease.Session
		}
	}
	if err := c.bindOrigin(host, known, session); err != nil {
		return 403, err.Error()
	}
	return 0, ""
}

// bindOrigin sets every host and session c names that is empty to the
// token's, and refuses one that differs. With known false the token names
// no host the hub can check (a token file), and the hosts stay as sent; a
// session is checked only when the token is bound to one.
func (c *Command) bindOrigin(host string, known bool, session string) error {
	if known {
		hosts := []*string{&c.Origin.Host}
		if c.Driver != nil {
			hosts = append(hosts, &c.Driver.Host)
		}
		for i := range c.Observations {
			hosts = append(hosts, &c.Observations[i].Origin.Host)
		}
		for _, h := range hosts {
			if err := bindField("host", h, host); err != nil {
				return err
			}
		}
		// The host a retired hosted factory went back to is named only by
		// hub retire; it is never filled.
		if c.Host != "" && c.Host != host {
			return mismatch("host", c.Host, host)
		}
	}
	if session != "" {
		sessions := []*string{&c.Origin.Session}
		for i := range c.Observations {
			sessions = append(sessions, &c.Observations[i].Origin.Session)
		}
		for _, sess := range sessions {
			if err := bindField("session", sess, session); err != nil {
				return err
			}
		}
	}
	return nil
}

func bindField(what string, field *string, verified string) error {
	switch {
	case *field == "":
		*field = verified
	case *field != verified:
		return mismatch(what, *field, verified)
	}
	return nil
}

func mismatch(what, named, verified string) error {
	if verified == "" {
		return fmt.Errorf("%w: the token names no %s, and the command names %s %q", ErrOriginMismatch, what, what, named)
	}
	return fmt.Errorf("%w: the token was issued for %s %q, and the command names %s %q", ErrOriginMismatch, what, verified, what, named)
}
