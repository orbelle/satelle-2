package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
)

// DeviceGrantType is RFC 8628's grant type at the token endpoint.
const DeviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// SignedTokenType is RFC 8693's JWT token type: a client of this release
// asks for it when it polls a device login, and is answered a signed access
// token with the device credential as its refresh token. A client of the
// release before asks for none and, while the hub accepts opaque tokens,
// gets the 30-day credential as its access token, as it always did.
const SignedTokenType = "urn:ietf:params:oauth:token-type:jwt"

// TokenExchangeGrantType is RFC 8693's grant type at the token endpoint, by
// which the driver exchanges its device grant for a session's lease
// credential; AccessTokenType is the type of both tokens.
const (
	TokenExchangeGrantType = "urn:ietf:params:oauth:grant-type:token-exchange"
	AccessTokenType        = "urn:ietf:params:oauth:token-type:access_token"
	// TokenFileType is the subject token type of a hub token file
	// exchanged at the token endpoint for a signed token (sto_3491dfaf).
	TokenFileType = "urn:satelle:params:oauth:token-type:token-file"
)

// DevicePrompt is what the CLI shows: the code to enter at the page.
type DevicePrompt struct {
	UserCode        string
	VerificationURI string
	Host            string // this machine's label, as the page shows it
	Principal       string // the principal asked for; "" for the approver's own
	ExpiresIn       time.Duration
}

// DeviceLogin is one device sign-in (RFC 8628, SPEC 17.3) for a machine
// whose browser is elsewhere: the hub returns a user code and <base>/device,
// a signed-in person approves it in any browser, and the machine's poll
// receives a device grant for Principal (or the approver's own principal).
type DeviceLogin struct {
	Hub       string
	CA        string
	Principal string // --as; "" asks for the approving person's own principal
	Host      string // the host label; HostLabel() when empty
	// Show prints the prompt; it must not block.
	Show func(DevicePrompt)
	// Sleep waits between polls; a timer honouring ctx when nil.
	Sleep func(context.Context, time.Duration) error
}

// HostLabel is this machine's label: its host name, printable and at most
// 64 characters.
func HostLabel() string {
	h, err := os.Hostname()
	if err != nil {
		h = ""
	}
	h = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.TrimSpace(h))
	if r := []rune(h); len(r) > 64 {
		h = string(r[:64])
	}
	if h = strings.TrimSpace(h); h == "" {
		h = "unknown host"
	}
	return h
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ErrDeviceDenied and ErrDeviceExpired end a device sign-in nobody approved.
var (
	ErrDeviceDenied  = errors.New("access_denied: the device sign-in was denied")
	ErrDeviceExpired = errors.New("expired_token: nobody approved the device sign-in before its code expired")
)

// Run asks the hub's device authorization endpoint for a code, shows it,
// and polls the token endpoint at the interval the hub returned until the
// request is approved, denied or expires. It returns the hubs.toml entry of
// grant kind device for the principal the token response names.
func (l DeviceLogin) Run(ctx context.Context) (Credential, error) {
	u, err := CheckLoginURL(l.Hub)
	if err != nil {
		return Credential{}, err
	}
	c, err := httpClient(u.Scheme, l.CA)
	if err != nil {
		return Credential{}, err
	}
	d, err := Discover(ctx, c, l.Hub)
	if err != nil {
		return Credential{}, err
	}
	if d.DeviceAuthorizationEndpoint == "" {
		return Credential{}, fmt.Errorf("%s offers no device sign-in", HubURL(l.Hub))
	}
	host := l.Host
	if host == "" {
		host = HostLabel()
	}
	form := url.Values{"client_id": {d.ClientID}, "resource": {d.Resource}, "host": {host}}
	if l.Principal != "" {
		form.Set("principal", l.Principal)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", d.DeviceAuthorizationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Credential{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return Credential{}, fmt.Errorf("device authorization: %w", err)
	}
	var da struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int64  `json:"expires_in"`
		Interval        int64  `json:"interval"`
		Error           string `json:"error"`
		Description     string `json:"error_description"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&da)
	resp.Body.Close()
	if err != nil {
		return Credential{}, fmt.Errorf("device authorization: %s: invalid reply", resp.Status)
	}
	if resp.StatusCode != http.StatusOK || da.Error != "" {
		return Credential{}, fmt.Errorf("device authorization refused: %s %s %s", resp.Status, da.Error, da.Description)
	}
	if da.DeviceCode == "" || da.UserCode == "" {
		return Credential{}, errors.New("device authorization: no device or user code in the reply")
	}
	if _, err := CheckLoginURL(da.VerificationURI); err != nil {
		return Credential{}, fmt.Errorf("device authorization: verification_uri: %w", err)
	}
	interval := time.Duration(da.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second // RFC 8628 section 3.2
	}
	if l.Show != nil {
		l.Show(DevicePrompt{
			UserCode: da.UserCode, VerificationURI: da.VerificationURI, Host: host, Principal: l.Principal,
			ExpiresIn: time.Duration(da.ExpiresIn) * time.Second,
		})
	}
	wait := l.Sleep
	if wait == nil {
		wait = sleep
	}
	poll := url.Values{"grant_type": {DeviceGrantType}, "device_code": {da.DeviceCode}, "client_id": {d.ClientID},
		"requested_token_type": {SignedTokenType}}
	for {
		if err := wait(ctx, interval); err != nil {
			return Credential{}, fmt.Errorf("device sign-in not completed: %w", err)
		}
		tr, err := tokenRequest(ctx, c, d.TokenEndpoint, poll)
		var te *TokenError
		if err != nil && !errors.As(err, &te) {
			return Credential{}, err
		}
		code := ""
		if te != nil {
			code = te.Code
		}
		switch code {
		case "":
			cred, err := tr.credential(d.Resource, KindDevice)
			if err != nil {
				return Credential{}, err
			}
			if l.Principal != "" && cred.Principal != l.Principal {
				return Credential{}, fmt.Errorf("the hub granted %s, not the principal asked for (%s)", cred.Principal, l.Principal)
			}
			if cred.Host == "" {
				cred.Host = host
			}
			return cred, nil
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "access_denied":
			return Credential{}, ErrDeviceDenied
		case "expired_token":
			return Credential{}, ErrDeviceExpired
		default:
			return Credential{}, fmt.Errorf("device sign-in refused: %w", err)
		}
	}
}
