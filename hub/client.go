package hub

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub/hubtoken"
	"github.com/orbelle/satelle/v2/pool"
)

var ErrUnreachable = errors.New("hub unreachable")

func Unreachable(err error) bool { return errors.Is(err, ErrUnreachable) }

// ErrBusy is a hub that answered but would not run the command now: it shed
// it (503 with Retry-After) from a line longer than the client's deadline.
// The hub is up, so a busy error never wraps ErrUnreachable: an outage
// backoff, a stopped-factory spell or an upgrade's health window reads it as
// the hub answering.
var ErrBusy = errors.New("hub busy")

func Busy(err error) bool { return errors.Is(err, ErrBusy) }

type AcceptedError struct {
	Op  string
	Seq uint64
	Err error
}

func (e *AcceptedError) Error() string {
	return fmt.Sprintf("hub accepted %s at %d; local refresh failed, run satelle sync: %v", e.Op, e.Seq, e.Err)
}

func (e *AcceptedError) Unwrap() error { return e.Err }

func AcceptedUnread(err error) bool {
	var a *AcceptedError
	return errors.As(err, &a)
}

func Revoked(err error) bool {
	var remote pool.RemoteError
	return errors.As(err, &remote) && remote.StatusCode == http.StatusForbidden
}

type Client struct {
	url  string
	http *http.Client

	mu    sync.Mutex
	token string
	// refresh, for a sign-in credential, rotates the hubs.toml entry whose
	// access token failed and returns the bearer to retry with (SPEC 17.3).
	refresh func(ctx context.Context, failed string) (string, error)
	skew    func(time.Duration)
	Retry   time.Duration
}

const DefaultRetry = 5 * time.Second

const firstRetryPause = 50 * time.Millisecond

const lastRetryPause = time.Second

func (c *Client) ObserveClock(skew func(time.Duration)) { c.skew = skew }

func NewClient(endpoint, token string) (*Client, error) {
	return NewClientCA(endpoint, token, "")
}

func NewClientCA(endpoint, token, ca string) (*Client, error) {
	if _, err := pool.Endpoint(endpoint); err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("hub token required")
	}
	return newClient(endpoint, token, ca)
}

func AnonymousClient(endpoint, ca string) (*Client, error) { return newClient(endpoint, "", ca) }

func newClient(endpoint, token, ca string) (*Client, error) {
	u, err := pool.Endpoint(endpoint)
	if err != nil {
		return nil, err
	}
	client, err := httpClient(u.Scheme, ca)
	if err != nil {
		return nil, err
	}
	c := &Client{url: strings.TrimRight(u.String(), "/"), token: token, http: client, Retry: DefaultRetry}
	if tokenFileSecret(token) {
		// A hub token file is accepted by a hub on its own volume; a server
		// refuses it on /v1 and exchanges it at its token endpoint for a
		// signed token (sto_3491dfaf AC10), which the first 401 does.
		c.refresh = func(ctx context.Context, _ string) (string, error) { return c.exchangeTokenFile(ctx, token) }
	}
	return c, nil
}

// tokenFileSecret reports whether token is shaped as a hub token file's
// secret (64 hex digits).
func tokenFileSecret(token string) bool {
	if len(token) != 64 {
		return false
	}
	for _, r := range token {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// exchangeTokenFile exchanges a hub token file's secret at the hub's token
// endpoint for a signed token.
func (c *Client) exchangeTokenFile(ctx context.Context, secret string) (string, error) {
	d, err := Discover(ctx, c.http, c.url)
	if err != nil {
		return "", fmt.Errorf("exchange the hub token file: %w", err)
	}
	tr, err := tokenRequest(ctx, c.http, d.TokenEndpoint, neturl.Values{
		"grant_type":         {TokenExchangeGrantType},
		"client_id":          {d.ClientID},
		"resource":           {d.Resource},
		"subject_token":      {secret},
		"subject_token_type": {TokenFileType},
	})
	if err != nil {
		return "", fmt.Errorf("exchange the hub token file: %w", err)
	}
	return tr.AccessToken, nil
}

// httpClient follows no redirects and, with ca, trusts only that PEM CA
// (HTTPS only).
func httpClient(scheme, ca string) (*http.Client, error) {
	client := &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if ca != "" {
		if scheme != "https" {
			return nil, errors.New("--ca requires HTTPS")
		}
		data, err := os.ReadFile(ca)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("expected a PEM CA certificate")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		client.Transport = transport
	}
	return client, nil
}

func (c *Client) bearer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *Client) call(ctx context.Context, method, path string, body io.Reader, blob *[]byte) (Reply, error) {
	_, closes := body.(io.Closer)
	seeker, rewinds := body.(io.Seeker)
	var start int64
	if rewinds {
		var err error
		if start, err = seeker.Seek(0, io.SeekCurrent); err != nil {
			rewinds = false
		}
	}
	resend := body == nil || rewinds && !closes
	var giveUp time.Time
	pause := firstRetryPause
	for {
		rep, err := c.authorized(ctx, method, path, body, blob)
		if err == nil || !resend || !c.retries(ctx, method, rep, err) {
			return rep, err
		}
		if giveUp.IsZero() {
			giveUp = time.Now().Add(c.Retry)
		}
		if time.Now().Add(pause).After(giveUp) {
			return rep, err
		}
		select {
		case <-ctx.Done():
			return rep, err
		case <-time.After(pause):
		}
		pause = min(2*pause, lastRetryPause)
		if rewinds {
			if _, serr := seeker.Seek(start, io.SeekStart); serr != nil {
				return rep, err
			}
		}
	}
}

func (c *Client) retries(ctx context.Context, method string, rep Reply, err error) bool {
	if c.Retry <= 0 || rep.Protocol != 0 || !errors.Is(err, ErrUnreachable) || ctx.Err() != nil {
		return false
	}
	return method != http.MethodPost || commandKey(ctx) != ""
}

type commandKeyOf struct{}

func commandKey(ctx context.Context) string {
	key, _ := ctx.Value(commandKeyOf{}).(string)
	return key
}

// NewCommandKey is a fresh idempotency key.
func NewCommandKey() (string, error) { return newCommandKey() }

// RetryAfterError is a command the hub refused without running it (503)
// and said when to send again: After.
type RetryAfterError struct {
	After time.Duration
	Err   error
}

func (e *RetryAfterError) Error() string {
	return fmt.Sprintf("%v (retry after %s)", e.Err, e.After)
}

func (e *RetryAfterError) Unwrap() error { return e.Err }

// RetryAfter is the wait the hub asked for before err's command is sent
// again, if it asked for one.
func RetryAfter(err error) (time.Duration, bool) {
	var r *RetryAfterError
	if errors.As(err, &r) {
		return r.After, true
	}
	return 0, false
}

func retryAfter(v string) (time.Duration, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0, false
	}
	return time.Duration(n) * time.Second, true
}

func newCommandKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// RefreshTimeout bounds a proactive refresh of a signed token at half its
// life, apart from the command's own deadline.
var RefreshTimeout = 3 * time.Second

// RefreshBackoff is how long, after a proactive refresh failed, no process
// of the host tries it again while the token is still valid: a slow or
// failing token endpoint costs one command RefreshTimeout, not every one.
var RefreshBackoff = 30 * time.Second

// refreshMarker is the file that records a failed proactive refresh of
// token, beside hubs.toml, named by the token's digest; "" when there is
// no place for it.
func refreshMarker(token string) string {
	path, err := CredentialsPath()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return filepath.Join(filepath.Dir(path), "refresh-backoff", hex.EncodeToString(sum[:16]))
}

// refreshBackedOff reports whether a proactive refresh of token failed
// within RefreshBackoff.
func refreshBackedOff(token string, now time.Time) bool {
	m := refreshMarker(token)
	if m == "" {
		return false
	}
	fi, err := os.Stat(m)
	return err == nil && now.Sub(fi.ModTime()) < RefreshBackoff
}

// noteRefreshFailed records a failed proactive refresh of token, dropping
// markers of tokens long expired.
func noteRefreshFailed(token string) {
	m := refreshMarker(token)
	if m == "" {
		return
	}
	dir := filepath.Dir(m)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > hubtoken.TTL {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	_ = os.WriteFile(m, nil, 0o600)
	now := time.Now()
	_ = os.Chtimes(m, now, now)
}

func (c *Client) authorized(ctx context.Context, method, path string, body io.Reader, blob *[]byte) (Reply, error) {
	token := c.bearer()
	if c.refresh != nil && hubtoken.PastHalf(token, time.Now()) && !refreshBackedOff(token, time.Now()) {
		// A signed token is refreshed at half its life, under the host's
		// lock, so every process on the host shares one refresh. The
		// refresh has its own short deadline, not the command's: a slow
		// token endpoint costs the command at most that, and the token,
		// still valid, is used when the refresh fails.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), RefreshTimeout)
		fresh, err := c.refresh(rctx, token)
		cancel()
		if err == nil && fresh != "" {
			c.mu.Lock()
			c.token = fresh
			c.mu.Unlock()
			token = fresh
		} else {
			// Go on with the token, still valid; no process of the host
			// tries again for RefreshBackoff.
			noteRefreshFailed(token)
		}
	}
	var start int64
	seeker, rewind := body.(io.Seeker)
	if rewind {
		var err error
		if start, err = seeker.Seek(0, io.SeekCurrent); err != nil {
			rewind = false
		}
	}
	// http.Client.Do closes a request body that is an io.Closer (an
	// *os.File, say) even on a 401, so the first attempt of a rewindable
	// body that may be resent goes out behind a held wrapper that does not
	// close it; the last attempt sends the body itself.
	first := body
	var held *heldBody
	if rewind && c.refresh != nil {
		if _, ok := body.(io.Closer); ok {
			held = &heldBody{Reader: body, closed: make(chan struct{})}
			first = held
		}
	}
	rep, err := c.once(ctx, method, path, first, blob, token)
	var remote pool.RemoteError
	if c.refresh == nil || !errors.As(err, &remote) || remote.StatusCode != http.StatusUnauthorized || (body != nil && !rewind) {
		if held != nil {
			_ = body.(io.Closer).Close()
		}
		return rep, err
	}
	if held != nil {
		// The transport may finish with a body after Do returns; it always
		// closes it when done, so rewind only after that.
		select {
		case <-held.closed:
		case <-ctx.Done():
			return rep, ctx.Err()
		}
	}
	fresh, rerr := c.refresh(ctx, token)
	if rerr != nil {
		return rep, rerr
	}
	c.mu.Lock()
	c.token = fresh
	c.mu.Unlock()
	if rewind {
		if _, err := seeker.Seek(start, io.SeekStart); err != nil {
			return rep, err
		}
	}
	return c.once(ctx, method, path, body, blob, fresh)
}

// heldBody is a request body whose Close tells call the transport is done
// with it, without closing the rewindable reader beneath, so call can rewind
// and resend that reader after a 401.
type heldBody struct {
	io.Reader
	done   sync.Once
	closed chan struct{}
}

func (b *heldBody) Close() error {
	b.done.Do(func() { close(b.closed) })
	return nil
}

func (c *Client) once(ctx context.Context, method, path string, body io.Reader, blob *[]byte, token string) (Reply, error) {
	var rep Reply
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, body)
	if err != nil {
		return rep, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key := commandKey(ctx); key != "" {
		req.Header.Set(IdempotencyKey, key)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline); left > 0 {
			req.Header.Set(TimeoutHeader, strconv.FormatInt(left.Milliseconds(), 10))
		}
	}
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	req.Header.Set(ReadsRowsHeader, ReadsHostRows)
	if strings.HasPrefix(path, "/v1/seed/") {
		req.Header.Set("Content-Type", "application/x-tar")
	} else if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return rep, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 && blob != nil {
		if v := resp.Header.Get("Satelle-Protocol"); v != strconv.Itoa(Protocol) {
			return rep, fmt.Errorf("protocol mismatch: client %d, hub %s", Protocol, v)
		}
		if *blob, err = io.ReadAll(io.LimitReader(resp.Body, MaxBlob+1)); err != nil {
			return rep, fmt.Errorf("%w: the reply was cut: %w", ErrUnreachable, err)
		}
		return rep, nil
	}
	if hubDown(resp.StatusCode) {
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&rep)
		refusal := pool.RemoteError{StatusCode: resp.StatusCode, Message: cmp.Or(rep.Error, resp.Status)}
		if after, ok := retryAfter(resp.Header.Get("Retry-After")); ok && resp.StatusCode == http.StatusServiceUnavailable {
			// The hub itself answered (its reply names a protocol): it is
			// busy, not down. A 503 from a proxy in front of it is not.
			cause := ErrUnreachable
			if rep.Protocol != 0 {
				cause = ErrBusy
			}
			return rep, &RetryAfterError{After: after, Err: fmt.Errorf("%w: %w", cause, refusal)}
		}
		return rep, fmt.Errorf("%w: %w", ErrUnreachable, refusal)
	}
	replied, err := io.ReadAll(resp.Body)
	if err != nil {
		return rep, fmt.Errorf("%w: hub %s: the reply was cut: %w", ErrUnreachable, resp.Status, err)
	}
	if err := json.Unmarshal(replied, &rep); err != nil {
		return rep, fmt.Errorf("hub %s: invalid reply: %w", resp.Status, err)
	}
	if rep.Protocol != Protocol {
		return rep, protocolMismatch(rep.Protocol, rep.Error)
	}
	if rep.Now != 0 && c.skew != nil {
		c.skew(time.UnixMilli(rep.Now).Sub(time.Now()))
	}
	if resp.StatusCode != 200 || rep.Error != "" {
		if rep.Error == ErrDiverged.Error() {
			return rep, ErrDiverged
		}
		return rep, pool.RemoteError{StatusCode: resp.StatusCode, Message: rep.Error}
	}
	return rep, nil
}

func hubDown(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func protocolMismatch(hubProtocol int, refusal string) error {
	if hubProtocol > 0 && hubProtocol < Protocol {
		return fmt.Errorf("protocol mismatch: client %d, hub %d: %w", Protocol, hubProtocol, ErrHubUpgrade)
	}
	if refusal != "" {
		return fmt.Errorf("protocol mismatch: client %d, hub %d: %s", Protocol, hubProtocol, refusal)
	}
	return fmt.Errorf("protocol mismatch: client %d, hub %d", Protocol, hubProtocol)
}

func (c *Client) Snapshot(ctx context.Context) (Reply, error) {
	return c.call(ctx, "GET", "/v1/snapshot", nil, nil)
}

func (c *Client) Events(ctx context.Context, after uint64, wait int) (Reply, error) {
	return c.EventsFold(ctx, after, wait, FoldFull)
}

func (c *Client) EventsFold(ctx context.Context, after uint64, wait int, fold string) (Reply, error) {
	return c.call(ctx, "GET", fmt.Sprintf("/v1/events?after=%d&wait=%d&fold=%s", after, wait, fold), nil, nil)
}

func (c *Client) EventsSince(ctx context.Context, after uint64, wait int) (Reply, error) {
	if after == 0 {
		return c.EventsFold(ctx, after, wait, FoldActive)
	}
	rep, err := c.EventsFold(ctx, after, wait, FoldChanges)
	var remote pool.RemoteError
	if errors.As(err, &remote) && remote.StatusCode == 400 {
		return c.EventsFold(ctx, after, wait, FoldActive)
	}
	return rep, err
}

func (c *Client) Command(ctx context.Context, cmd Command) (Reply, error) {
	b, err := json.Marshal(cmd)
	if err != nil {
		return Reply{}, err
	}
	key := cmd.Key
	if key == "" {
		if key, err = newCommandKey(); err != nil {
			return Reply{}, err
		}
	}
	rep, err := c.call(context.WithValue(ctx, commandKeyOf{}, key), "POST", "/v1/command", bytes.NewReader(b), nil)
	var remote pool.RemoteError
	if err != nil && max(rep.Commands, 1) < cmd.needs() && errors.As(err, &remote) && (remote.StatusCode == 400 || remote.StatusCode == 409) {
		return rep, UpgradeError{Op: cmd.Op, Protocol: rep.Protocol, Commands: max(rep.Commands, 1), Needs: cmd.needs(), Refusal: remote.Message}
	}
	return rep, err
}

func (c *Client) PutBlob(ctx context.Context, data []byte) (string, error) {
	sum := factory.BlobDigest(data)
	_, err := c.call(ctx, "PUT", "/v1/blobs/"+sum, bytes.NewReader(data), nil)
	return sum, err
}

func (c *Client) Blob(ctx context.Context, sum string) ([]byte, error) {
	if !factory.ValidBlobDigest(sum) {
		return nil, errors.New("invalid blob digest")
	}
	var data []byte
	_, err := c.call(ctx, "GET", "/v1/blobs/"+sum, nil, &data)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBlob || factory.BlobDigest(data) != sum {
		return nil, blobstore.ErrMismatch
	}
	return data, nil
}

// Answers asks the hub at hubURL whether it answers: one HEAD request for
// /healthz, with no credential, following no redirect and trusting only ca
// when one is given, bounded by timeout. Any HTTP reply is an answer; it
// returns the reply's status line. It reads nothing from the ledger.
func Answers(ctx context.Context, hubURL, ca string, timeout time.Duration) (string, error) {
	u, err := pool.Endpoint(HubURL(hubURL))
	if err != nil {
		return "", err
	}
	client, err := httpClient(u.Scheme, ca)
	if err != nil {
		return "", err
	}
	client.Timeout = timeout
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, strings.TrimRight(u.String(), "/")+"/healthz", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	return resp.Status, nil
}
