package hub

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"
)

const SeedSignInWindow = time.Hour

type SeedGrant struct {
	ID        string    `json:"id,omitempty"`
	Kind      string    `json:"kind"`
	Principal string    `json:"principal"`
	Host      string    `json:"host,omitempty"`
	Approver  string    `json:"approver,omitempty"`
	SignedIn  time.Time `json:"signed_in,omitzero"`
	Approved  time.Time `json:"approved,omitzero"`
	Refused   string    `json:"refused,omitempty"`
}

type GrantAuthenticator interface {
	AuthenticateGrant(bearer string) (SeedGrant, error)
}

func SeedWindow() string {
	return strings.TrimSuffix(strings.TrimSuffix(SeedSignInWindow.String(), "0s"), "0m")
}

func (g SeedGrant) Judged(now time.Time) SeedGrant {
	g.Refused = ""
	if g.Kind != KindDevice {
		return g
	}
	switch {
	case g.Approver != g.Principal:
		g.Refused = fmt.Sprintf("device grant %s acts as %s but was approved by %s, not by %s's own account", g.ID, g.Principal, cmp.Or(g.Approver, "an account bound to no principal"), g.Principal)
	case g.SignedIn.IsZero() || g.Approved.IsZero():
		g.Refused = fmt.Sprintf("device grant %s records no approval by a fresh sign-in", g.ID)
	case g.Approved.Sub(g.SignedIn) > SeedSignInWindow:
		g.Refused = fmt.Sprintf("device grant %s was approved %s after its approver signed in, beyond the %s window", g.ID, g.Approved.Sub(g.SignedIn).Round(time.Second), SeedWindow())
	case now.Sub(g.Approved) > SeedSignInWindow:
		g.Refused = fmt.Sprintf("device grant %s was approved at %s, older than the %s window", g.ID, g.Approved.UTC().Format(time.RFC3339), SeedWindow())
	}
	return g
}

func (g *SeedGrant) SeedsAsOwner(credential string) bool {
	return credential == KindPerson || credential == KindDevice && g != nil && g.Kind == KindDevice && g.Refused == ""
}

func SeedCredentialRefusal(lead error, credential string, g *SeedGrant) string {
	msg := fmt.Sprintf("%v: it needs the owner's own sign-in, or a device grant the owner approved for their own principal within %s of a fresh sign-in and used within %s of that approval, not a %s credential",
		lead, SeedWindow(), SeedWindow(), cmp.Or(credential, "unknown"))
	if g != nil && g.Refused != "" {
		msg += ": " + g.Refused
	}
	return msg
}

func (c Chain) AuthenticateGrant(bearer string) (SeedGrant, error) {
	for _, a := range c {
		g, ok := a.(GrantAuthenticator)
		if !ok {
			continue
		}
		out, err := g.AuthenticateGrant(bearer)
		if !errors.Is(err, ErrUnauthenticated) {
			return out, err
		}
	}
	return SeedGrant{}, ErrUnauthenticated
}

func seedGrant(a Authenticator, bearer string) *SeedGrant {
	g, ok := a.(GrantAuthenticator)
	if !ok {
		return nil
	}
	out, err := g.AuthenticateGrant(bearer)
	if err != nil {
		return nil
	}
	return &out
}

var _ GrantAuthenticator = Chain{}
