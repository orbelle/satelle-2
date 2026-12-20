package hub

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// LeaseExchange mints agent sessions' lease credentials for the driver
// (SPEC 17.3, 22.5 decision 2): it reads the driver principal's own device
// grant, its hubs.toml entry for (Hub's resource, Driver), and exchanges it
// at the hub's token endpoint (RFC 8693) for a credential bound to the agent
// principal, item and epoch the driver claimed. The device grant never
// leaves the driver; the session receives only what this returns.
type LeaseExchange struct {
	Hub    string // the hub URL; its resource is Hub/v1
	CA     string // a private CA's PEM certificate, as hub join takes
	Driver string // the driver principal whose device grant is exchanged
}

// LeaseCredential exchanges the driver's device grant for principal's lease
// credential on item at epoch. The hub refuses (403) unless that lease is
// live, owned by principal and dispatched by the driver principal.
func (x LeaseExchange) LeaseCredential(ctx context.Context, principal, item string, epoch uint64) (string, error) {
	if x.Driver == "" {
		return "", errors.New("lease credential: no driver principal")
	}
	grant, err := SignedIn(x.Hub, x.Driver)
	if err != nil {
		return "", fmt.Errorf("lease credential: %w", err)
	}
	if grant.Kind != KindDevice {
		return "", fmt.Errorf("lease credential: hubs.toml holds a %s sign-in for %s, not the driver's device grant (satelle login %s --device --as %s)", grant.Kind, x.Driver, HubURL(x.Hub), x.Driver)
	}
	u, err := CheckLoginURL(x.Hub)
	if err != nil {
		return "", err
	}
	c, err := httpClient(u.Scheme, x.CA)
	if err != nil {
		return "", err
	}
	if hubtoken.PastHalf(grant.AccessToken, time.Now()) {
		// The driver's signed device token is refreshed first (under the
		// host's lock), so the exchange presents a live one.
		if grant, err = RefreshCredential(ctx, c, x.Hub, x.Driver, grant.AccessToken); err != nil {
			return "", fmt.Errorf("lease credential: %w", err)
		}
	}
	d, err := Discover(ctx, c, x.Hub)
	if err != nil {
		return "", err
	}
	tr, err := tokenRequest(ctx, c, d.TokenEndpoint, url.Values{
		"grant_type":           {TokenExchangeGrantType},
		"client_id":            {d.ClientID},
		"resource":             {d.Resource},
		"subject_token":        {grant.AccessToken},
		"subject_token_type":   {AccessTokenType},
		"requested_token_type": {AccessTokenType},
		"principal":            {principal},
		"item":                 {item},
		"epoch":                {strconv.FormatUint(epoch, 10)},
	})
	var refused *TokenError
	if errors.As(err, &refused) {
		return "", fmt.Errorf("lease credential refused: %s %s", refused.Status, refused.Code)
	}
	if err != nil {
		return "", fmt.Errorf("lease credential: %w", err)
	}
	if tr.AccessToken == "" || tr.Principal != principal || tr.Kind != "lease" {
		return "", errors.New("lease credential: the hub's reply names no lease credential for " + principal)
	}
	return tr.AccessToken, nil
}
