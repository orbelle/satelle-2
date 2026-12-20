package hub

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The CLI side of sign-in (SPEC 17.3): RFC 9728 discovery from the hub URL,
// RFC 8414 metadata of the authorization server it names, PKCE S256 with a
// loopback callback on 127.0.0.1, and the code exchange. The result is a
// hubs.toml entry; the bearer never goes to a file under .satelle/.

// CheckLoginURL refuses a hub URL that is not HTTPS, except plain HTTP to a
// loopback host.
func CheckLoginURL(raw string) (*url.URL, error) {
	u, err := url.Parse(HubURL(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, fmt.Errorf("%q is not a hub URL (scheme, host, optional port and path)", raw)
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if loopbackHost(u.Hostname()) {
			return u, nil
		}
	}
	return nil, fmt.Errorf("satelle login requires HTTPS: %s (plain http only to a loopback host)", raw)
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// WellKnown inserts the well-known path between the origin of raw and its
// path (RFC 9728 section 3.1, RFC 8414 section 3.1).
func WellKnown(raw, name string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a URL", raw)
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	return u.Scheme + "://" + u.Host + "/.well-known/" + name + path, nil
}

// Discovery is what the CLI learns before it signs in.
type Discovery struct {
	Resource              string
	ClientID              string
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	RevocationEndpoint    string // RFC 7009; empty when not advertised
	// DeviceAuthorizationEndpoint is RFC 8628's, empty when the
	// authorization server offers no device sign-in.
	DeviceAuthorizationEndpoint string
	InvitationEndpoint          string
}

func getJSON(ctx context.Context, c *http.Client, endpoint string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("hub unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", endpoint, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// Discover reads the hub's protected-resource metadata and the metadata of
// the authorization server it names.
func Discover(ctx context.Context, c *http.Client, hubURL string) (Discovery, error) {
	d := Discovery{Resource: ResourceOf(hubURL)}
	prURL, err := WellKnown(d.Resource, "oauth-protected-resource")
	if err != nil {
		return d, err
	}
	var pr struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ClientID             string   `json:"satelle_client_id"`
	}
	if err := getJSON(ctx, c, prURL, &pr); err != nil {
		return d, fmt.Errorf("sign-in discovery: %w (does this hub offer sign-in?)", err)
	}
	if pr.Resource != d.Resource {
		return d, fmt.Errorf("sign-in discovery: the hub names resource %q, want %q", pr.Resource, d.Resource)
	}
	if len(pr.AuthorizationServers) == 0 || pr.ClientID == "" {
		return d, errors.New("sign-in discovery: the hub names no authorization server or client id")
	}
	d.ClientID, d.Issuer = pr.ClientID, pr.AuthorizationServers[0]
	if _, err := CheckLoginURL(d.Issuer); err != nil {
		return d, fmt.Errorf("authorization server: %w", err)
	}
	asURL, err := WellKnown(d.Issuer, "oauth-authorization-server")
	if err != nil {
		return d, err
	}
	var as struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		RevocationEndpoint    string   `json:"revocation_endpoint"`
		DeviceEndpoint        string   `json:"device_authorization_endpoint"`
		InvitationEndpoint    string   `json:"satelle_invitation_endpoint"`
		Methods               []string `json:"code_challenge_methods_supported"`
	}
	if err := getJSON(ctx, c, asURL, &as); err != nil {
		return d, fmt.Errorf("authorization server metadata: %w", err)
	}
	if as.Issuer != d.Issuer {
		return d, fmt.Errorf("authorization server metadata names issuer %q, want %q", as.Issuer, d.Issuer)
	}
	if !slices.Contains(as.Methods, "S256") {
		return d, errors.New("the authorization server does not support PKCE S256")
	}
	endpoints := []string{as.AuthorizationEndpoint, as.TokenEndpoint}
	if as.RevocationEndpoint != "" {
		endpoints = append(endpoints, as.RevocationEndpoint)
	}
	for _, e := range endpoints {
		if _, err := CheckLoginURL(e); err != nil {
			return d, fmt.Errorf("authorization server endpoint: %w", err)
		}
	}
	d.AuthorizationEndpoint, d.TokenEndpoint, d.RevocationEndpoint = as.AuthorizationEndpoint, as.TokenEndpoint, as.RevocationEndpoint
	if as.DeviceEndpoint != "" {
		if _, err := CheckLoginURL(as.DeviceEndpoint); err != nil {
			return d, fmt.Errorf("authorization server endpoint: %w", err)
		}
		d.DeviceAuthorizationEndpoint = as.DeviceEndpoint
	}
	if as.InvitationEndpoint != "" {
		if _, err := CheckLoginURL(as.InvitationEndpoint); err != nil {
			return d, fmt.Errorf("authorization server endpoint: %w", err)
		}
		d.InvitationEndpoint = as.InvitationEndpoint
	}
	return d, nil
}

// Login is one sign-in to a hub.
type Login struct {
	Hub string // the hub URL; its resource is Hub/v1
	CA  string // a private CA's PEM certificate, as hub join takes
	// Open shows the authorization URL: it opens a browser, or prints it for
	// a person to open (--no-browser). It must not block until sign-in ends.
	Open func(authorizeURL string) error
	// Timeout bounds the wait for the browser; 5 minutes when zero.
	Timeout time.Duration
	// Host labels the grant (hub grants ls shows it); the hostname when empty.
	Host string
	// Progress receives the wait's messages: when it starts, that the
	// browser must run on this machine and the time limit; with Remind,
	// the time left once a minute. Nil writes nothing.
	Progress io.Writer
	// Remind adds the once-a-minute lines; the CLI sets it only when
	// stderr is a terminal.
	Remind bool
	// Clock times the reminders; the real clock when nil.
	Clock  Clock
	Invite string
}

// Clock is the time source of the sign-in wait's reminders.
type Clock interface {
	Now() time.Time
	// Ticker returns a channel that receives every d, and its stop.
	Ticker(d time.Duration) (<-chan time.Time, func())
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) Ticker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// ShortDuration renders d without trailing zero units: 5m, 90s, 1h30m.
func ShortDuration(d time.Duration) string {
	if d >= time.Second {
		d = d.Round(time.Second)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// ErrSignInCancelled is a sign-in wait ended by its context (Ctrl-C).
var ErrSignInCancelled = errors.New("sign-in cancelled")

func randomString() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// callback is the loopback listener's handler. It accepts one callback
// whose state equals the one sent; any other is answered 400 and ignored,
// so it never leads to a token request.
type callback struct {
	state string
	once  sync.Once
	done  chan callbackResult
}

type callbackResult struct {
	code string
	err  error
}

func (cb *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/callback" || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(cb.state)) != 1 {
		http.Error(w, "sign-in refused: the state is missing or differs from the one sent", http.StatusBadRequest)
		return
	}
	res := callbackResult{code: q.Get("code")}
	if e := q.Get("error"); e != "" {
		if len(e) > 64 {
			e = e[:64]
		}
		res = callbackResult{err: fmt.Errorf("sign-in failed: %s", strings.ToValidUTF8(e, "?"))}
	} else if res.code == "" || len(q["code"]) != 1 {
		res = callbackResult{err: errors.New("sign-in failed: no authorization code")}
	}
	claimed := false
	cb.once.Do(func() { claimed = true })
	if !claimed {
		http.Error(w, "sign-in already completed", http.StatusBadRequest)
		return
	}
	// Write and flush the browser's answer before signalling Run, so the
	// response is on the wire before Run moves on and shuts the listener
	// down; Run's graceful Shutdown then waits for this handler to return.
	w.Header().Set("Connection", "close")
	if res.err != nil {
		http.Error(w, res.err.Error(), http.StatusBadRequest)
	} else {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "Signed in. You can close this window and return to the terminal.")
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	cb.done <- res // buffered (1) and reached once, so it never blocks
}

// Run discovers the authorization server, runs PKCE S256 with a loopback
// callback on 127.0.0.1, exchanges the code and returns the hubs.toml entry
// for the principal the token response names. It refuses an account bound
// to no principal of the factory.
func (l Login) Run(ctx context.Context) (Credential, error) {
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
	verifier, err := randomString()
	if err != nil {
		return Credential{}, err
	}
	state, err := randomString()
	if err != nil {
		return Credential{}, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Credential{}, fmt.Errorf("loopback callback: %w", err)
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)
	cb := &callback{state: state, done: make(chan callbackResult, 1)}
	srv := &http.Server{Handler: cb, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer shutdownLoopback(srv)

	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {d.ClientID},
		"redirect_uri":          {redirect},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {d.Resource},
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	if l.Open == nil {
		return Credential{}, errors.New("no way to show the sign-in URL")
	}
	if l.Invite != "" && d.InvitationEndpoint == "" {
		return Credential{}, errors.New("this hub takes no invitations")
	}
	if err := l.Open(d.AuthorizationEndpoint + sep + q.Encode()); err != nil {
		return Credential{}, err
	}
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	res, err := l.wait(ctx, cb.done, timeout, ln.Addr().String())
	if err != nil {
		return Credential{}, err
	}
	if res.err != nil {
		return Credential{}, res.err
	}
	host := l.Host
	if host == "" {
		host, _ = os.Hostname()
	}
	tr, err := exchange(ctx, c, d, res.code, verifier, redirect, host)
	if err != nil {
		return Credential{}, err
	}
	if l.Invite != "" {
		principal, access, err := redeemInvitation(ctx, c, d.InvitationEndpoint, tr.AccessToken, l.Invite)
		if err != nil {
			discard := Credential{Resource: d.Resource, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
			if rerr := RevokeCredential(ctx, discard, l.Hub, l.CA); rerr != nil {
				return Credential{}, fmt.Errorf("%w (the new sign-in's grant was not revoked: %v)", err, rerr)
			}
			return Credential{}, err
		}
		tr.Principal = principal
		if access.AccessToken != "" {
			// The token signed in with names no principal yet.
			tr.AccessToken, tr.ExpiresIn = access.AccessToken, access.ExpiresIn
		}
	}
	return tr.credential(d.Resource, KindPerson)
}

var ErrInvitationNotValid = errors.New("the invitation is not valid")

func redeemInvitation(ctx context.Context, c *http.Client, endpoint, bearer, code string) (string, tokenReply, error) {
	var fresh tokenReply
	body, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return "", fresh, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fresh, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return "", fresh, fmt.Errorf("signed in, but the invitation was not redeemed: hub unreachable: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Principal   string `json:"principal"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fresh, fmt.Errorf("signed in, but the invitation was not redeemed: %s: invalid reply", resp.Status)
	}
	desc := strings.ToValidUTF8(out.Description, "?")
	if len(desc) > 200 {
		desc = desc[:200]
	}
	switch {
	case resp.StatusCode == http.StatusOK && out.Principal != "":
		fresh.AccessToken, fresh.ExpiresIn = out.AccessToken, out.ExpiresIn
		return out.Principal, fresh, nil
	case resp.StatusCode == http.StatusBadRequest && out.Error == "invalid_invitation":
		return "", fresh, fmt.Errorf("signed in, but %w (spent, expired or unknown); no binding was made: ask the owner for a new invitation", ErrInvitationNotValid)
	case resp.StatusCode == http.StatusConflict:
		return "", fresh, fmt.Errorf("signed in, but the invitation was refused (409): %s; the invitation is not spent", desc)
	}
	return "", fresh, fmt.Errorf("signed in, but the invitation was not redeemed: %s %s %s", resp.Status, out.Error, desc)
}

// wait waits for the loopback callback, at most timeout. It tells Progress
// that the browser must run on this machine and the time limit, and with
// Remind the time left once a minute.
func (l Login) wait(ctx context.Context, done <-chan callbackResult, timeout time.Duration, callback string) (callbackResult, error) {
	clock := l.Clock
	if clock == nil {
		clock = realClock{}
	}
	say := func(format string, args ...any) {
		if l.Progress != nil {
			fmt.Fprintf(l.Progress, format, args...)
		}
	}
	// The deadline and the ticker are fixed before the start message, so a
	// reader that acts on that message (a clock moved on) cannot shift them.
	deadline := clock.Now().Add(timeout)
	var tick <-chan time.Time
	if l.Remind && l.Progress != nil {
		c, stop := clock.Ticker(time.Minute)
		defer stop()
		tick = c
	}
	say("Waiting for the browser: it must run on this machine, as sign-in returns to %s.\n"+
		"Waiting up to %s; press Ctrl-C to cancel.\n", callback, ShortDuration(timeout))
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		select {
		case res := <-done:
			return res, nil
		case <-tick:
			if left := deadline.Sub(clock.Now()); left > 0 {
				say("Still waiting for the browser: %s left.\n", ShortDuration(left))
			}
		case <-wait.Done():
			if err := ctx.Err(); err != nil {
				if errors.Is(err, context.Canceled) {
					return callbackResult{}, ErrSignInCancelled
				}
				return callbackResult{}, fmt.Errorf("sign-in not completed: %w", err)
			}
			return callbackResult{}, fmt.Errorf("sign-in not completed within %s: no browser reached this machine; "+
				"use satelle login %s --device if the browser is elsewhere", ShortDuration(timeout), HubURL(l.Hub))
		}
	}
}

// shutdownLoopback stops the loopback listener gracefully: it lets an
// in-flight callback handler finish writing its response, and forces the
// close only if that takes longer than a few seconds.
func shutdownLoopback(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
}

// TokenError is an OAuth error answer of the token endpoint.
type TokenError struct {
	Status      string
	Code        string
	Description string
}

func (e *TokenError) Error() string {
	msg := "token request refused: " + e.Status + " " + e.Code
	if e.Description != "" {
		msg += ": " + e.Description
	}
	return msg
}

// tokenReply is the token endpoint's answer.
type tokenReply struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Principal    string `json:"principal"`
	Kind         string `json:"kind"` // person or device
	Host         string `json:"host"` // a device grant's host label
}

// expiry is when the access token lapses; zero when the reply names none.
func (tr tokenReply) expiry() time.Time {
	if tr.ExpiresIn <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).UTC().Truncate(time.Second)
}

// tokenRequest posts form to the token endpoint and returns a bearer
// reply, or a *TokenError for an OAuth error answer.
func tokenRequest(ctx context.Context, c *http.Client, endpoint string, form url.Values) (tokenReply, error) {
	var tr tokenReply
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tr, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return tr, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		tokenReply
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return tr, fmt.Errorf("token request: %s: invalid reply", resp.Status)
	}
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		desc := strings.ToValidUTF8(out.Description, "?")
		if len(desc) > 200 {
			desc = desc[:200]
		}
		return tr, &TokenError{Status: resp.Status, Code: out.Error, Description: desc}
	}
	tr = out.tokenReply
	if tr.AccessToken == "" || !strings.EqualFold(tr.TokenType, "bearer") {
		return tr, errors.New("token request: no bearer token in the reply")
	}
	return tr, nil
}

func exchange(ctx context.Context, c *http.Client, d Discovery, code, verifier, redirect, host string) (tokenReply, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirect},
		"client_id":     {d.ClientID},
		"resource":      {d.Resource},
	}
	if host != "" {
		form.Set("host_label", host)
	}
	return tokenRequest(ctx, c, d.TokenEndpoint, form)
}

// credential is the hubs.toml entry of a successful reply for a grant of
// kind.
func (tr tokenReply) credential(resource, kind string) (Credential, error) {
	if tr.Principal == "" {
		return Credential{}, errors.New("signed in, but this account is " + ErrNotMember.Error())
	}
	if tr.Kind != "" && tr.Kind != kind {
		return Credential{}, fmt.Errorf("token request: a grant of kind %q, want %q", tr.Kind, kind)
	}
	return Credential{
		Resource: resource, Principal: tr.Principal, Kind: kind, Host: tr.Host,
		AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken, Expires: tr.expiry(),
	}, nil
}
