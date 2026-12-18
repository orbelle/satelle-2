// Package pool exposes a single-authority factory over authenticated HTTP.
package pool

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	commandPath  = "/v1/command"
	snapshotPath = "/v1/snapshot"
	defaultLimit = int64(1 << 20)
)

var (
	ErrActorMismatch  = errors.New("actor does not match verified credentials")
	ErrUnsafeEndpoint = errors.New("plain HTTP is allowed only for local or loopback endpoints")
)

// HandlerOption configures NewHandler.
type HandlerOption func(*handlerConfig)

type handlerConfig struct {
	credentials map[string]string
	limit       int64
}

// WithCredentials installs per-actor bearer secrets. Actors not present in the
// map cannot read or mutate the remote authority.
func WithCredentials(credentials map[string]string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.credentials = make(map[string]string, len(credentials))
		for actor, token := range credentials {
			cfg.credentials[actor] = token
		}
	}
}

// WithMaxBodyBytes caps command request bodies.
func WithMaxBodyBytes(n int64) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.limit = n
	}
}

// NewHandler serves commands and snapshots for a single factory authority.
// Identity is always derived from verified per-actor credentials.
func NewHandler(f *factory.Factory, opts ...HandlerOption) http.Handler {
	cfg := handlerConfig{
		credentials: map[string]string{},
		limit:       defaultLimit,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.limit <= 0 {
		cfg.limit = defaultLimit
	}
	h := &handler{factory: f, cfg: cfg}
	mux := http.NewServeMux()
	mux.HandleFunc(commandPath, h.command)
	mux.HandleFunc(snapshotPath, h.snapshot)
	return mux
}

type handler struct {
	factory *factory.Factory
	cfg     handlerConfig
}

func (h *handler) command(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	actor, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid actor credentials")
		return
	}
	var cmd factory.Command
	if err := DecodeCommand(w, r, h.cfg.limit, &cmd); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if prohibitedCommand(cmd.Op) {
		writeError(w, http.StatusForbidden, "remote transport cannot provision, reconfigure authority or run arbitrary commands")
		return
	}
	if h.factory == nil {
		writeError(w, http.StatusServiceUnavailable, "factory authority is unavailable")
		return
	}
	result, err := h.factory.Do(actor, cmd)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handler) snapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	actor, ok := h.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid actor credentials")
		return
	}
	if h.factory == nil {
		writeError(w, http.StatusServiceUnavailable, "factory authority is unavailable")
		return
	}
	state, err := h.factory.Snapshot()
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if _, ok := state.Authority[actor]; !ok {
		writeError(w, http.StatusForbidden, "actor is not registered at this authority")
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (h *handler) authenticate(r *http.Request) (string, bool) {
	actor, token, ok := r.BasicAuth()
	if !ok || actor == "" {
		return "", false
	}
	want, ok := h.cfg.credentials[actor]
	if !ok || want == "" {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		return "", false
	}
	return actor, true
}

// DecodeCommand applies the same strict framing to both generations of /v1.
func DecodeCommand(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	if limit <= 0 {
		limit = defaultLimit
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return requireEOF(dec)
}

func requireEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err == io.EOF {
		return nil
	}
	return errors.New("request body contains more than one JSON value")
}

func prohibitedCommand(op string) bool {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "authority", "config", "configure", "exec", "provision", "run", "runner", "shell":
		return true
	default:
		return false
	}
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorResponse{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Client is a remote authority client. Its actor is fixed by its credentials.
type Client struct {
	endpoint *url.URL
	http     *http.Client
	actor    string
	token    string
}

// ClientOption configures NewClient.
type ClientOption func(*clientConfig)

type clientConfig struct {
	http  *http.Client
	actor string
	token string
}

// WithClientCredentials sets the actor credential used for every request.
func WithClientCredentials(actor, token string) ClientOption {
	return func(cfg *clientConfig) {
		cfg.actor = actor
		cfg.token = token
	}
}

// WithHTTPClient installs a custom HTTP client.
func WithHTTPClient(client *http.Client) ClientOption {
	return func(cfg *clientConfig) {
		cfg.http = client
	}
}

// NewClient creates a remote authority client. Plain HTTP is accepted only for
// local or loopback targets; remote endpoints must use HTTPS.
func NewClient(endpoint string, opts ...ClientOption) (*Client, error) {
	parsed, err := Endpoint(endpoint)
	if err != nil {
		return nil, err
	}
	cfg := clientConfig{http: http.DefaultClient}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.http == nil {
		cfg.http = http.DefaultClient
	}
	if cfg.actor == "" || cfg.token == "" {
		return nil, errors.New("client credentials are required")
	}
	client := *cfg.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if client.Timeout == 0 {
		client.Timeout = 15 * time.Minute
	}
	return &Client{
		endpoint: parsed,
		http:     &client,
		actor:    cfg.actor,
		token:    cfg.token,
	}, nil
}

// Do sends a command as the actor verified by this client's credentials.
func (c *Client) Do(actor string, cmd factory.Command) (factory.Result, error) {
	if actor != c.actor {
		return factory.Result{}, ErrActorMismatch
	}
	var result factory.Result
	err := c.roundTrip(http.MethodPost, commandPath, cmd, &result)
	return result, err
}

// Snapshot reads the remote factory state using this client's verified actor.
func (c *Client) Snapshot() (*factory.State, error) {
	var state factory.State
	if err := c.roundTrip(http.MethodGet, snapshotPath, nil, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func (c *Client) roundTrip(method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.join(path), reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.actor, c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var remote errorResponse
		if err := json.NewDecoder(resp.Body).Decode(&remote); err != nil || remote.Error == "" {
			return RemoteError{StatusCode: resp.StatusCode, Message: resp.Status}
		}
		return RemoteError{StatusCode: resp.StatusCode, Message: remote.Error}
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) join(path string) string {
	u := *c.endpoint
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// RemoteError reports an error returned by the remote authority.
type RemoteError struct {
	StatusCode int
	Message    string
}

func (e RemoteError) Error() string {
	return fmt.Sprintf("remote authority returned %d: %s", e.StatusCode, e.Message)
}

// Is matches target when the remote message is target's text, or ends with
// it after ": " as a local fmt.Errorf("...: %w", target) would print, or
// starts with it before ": " as fmt.Errorf("%w: ...", target) would, so a
// sentinel wrapped by the authority survives the wire.
func (e RemoteError) Is(target error) bool {
	if target == nil {
		return false
	}
	want := target.Error()
	return e.Message == want || (want != "" && (strings.HasSuffix(e.Message, ": "+want) || strings.HasPrefix(e.Message, want+": ")))
}

// Endpoint checks the transport boundary shared by legacy and bearer clients.
func Endpoint(endpoint string) (*url.URL, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported endpoint scheme %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New("expected a server URL without credentials, query or fragment")
	}
	if parsed.Scheme == "http" && !plainHTTPAllowed(parsed.Hostname()) {
		return nil, ErrUnsafeEndpoint
	}
	return parsed, nil
}

func plainHTTPAllowed(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
