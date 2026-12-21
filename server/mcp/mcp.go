package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/auth"
)

const (
	ServerName     = "satelle-server"
	ProtocolLatest = "2025-11-25"
	ProtocolHeader = "MCP-Protocol-Version"
	maxBody        = 1 << 20
)

var Protocols = []string{ProtocolLatest, "2025-06-18", "2025-03-26"}

const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	codeForbidden      = -32003
)

// Grant is an MCP grant: the account that consented and the factories it
// reaches. In each factory it acts as the principal the account is bound
// to there (Place.Principal), never by a principal's name from another.
type Grant struct {
	ID        string
	Account   string
	Factories []string
	Scope     string
}

func (g Grant) Can(scope string) bool { return slices.Contains(strings.Fields(g.Scope), scope) }

type Place struct {
	Factory   string                         `json:"factory"`
	Principal string                         `json:"principal"`
	Roles     []string                       `json:"roles"`
	State     *factory.State                 `json:"-"`
	Blob      func(string) ([]byte, error)   `json:"-"`
	Index     *frame.Index                   `json:"-"`
	Apply     Apply                          `json:"-"`
	Current   func() (*factory.State, error) `json:"-"`
	// Bound checks the account is still bound to Principal in the factory.
	Bound func() error `json:"-"`
}

type Apply func(ctx context.Context, by hub.Caller, c hub.Command) (hub.Result, error)

// Reach is the place of an account in the factory a slug names.
type Reach func(factory, account string) (Place, error)

type Call struct {
	Grant     Grant
	Arguments json.RawMessage
	reach     Reach
	live      func(factory string) error
}

func (c Call) Live(factory string) error {
	if c.live == nil {
		return errors.New("this connection cannot re-check its grant, so it writes nothing")
	}
	return c.live(factory)
}

// LiveAt is Live for place's factory, and checks the account is still
// bound to place's principal there.
func (c Call) LiveAt(place Place) error {
	if err := c.Live(place.Factory); err != nil {
		return err
	}
	if place.Bound == nil {
		return errors.New("this connection cannot re-check its binding, so it writes nothing")
	}
	return place.Bound()
}

func (c Call) Bind(v any) error {
	if len(bytes.TrimSpace(c.Arguments)) == 0 || string(bytes.TrimSpace(c.Arguments)) == "null" {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(c.Arguments))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

func (c Call) Factory(name string) (Place, error) {
	if name == "" {
		return Place{}, errors.New("name a factory")
	}
	if !slices.Contains(c.Grant.Factories, name) {
		return Place{}, fmt.Errorf("this connection does not reach factory %q; it reaches %s", name, strings.Join(c.Grant.Factories, ", "))
	}
	if c.reach == nil {
		return Place{}, fmt.Errorf("factory %q is not served here", name)
	}
	return c.reach(name, c.Grant.Account)
}

type Tool struct {
	Name        string
	Title       string
	Description string
	InputSchema map[string]any
	Write       bool
	Run         func(ctx context.Context, c Call) (any, error)
}

func (t Tool) scope() string {
	if t.Write {
		return auth.ScopeWrite
	}
	return auth.ScopeRead
}

type Handler struct {
	Base    string
	Origins []string
	Version string
	Store   *auth.Store
	Reach   Reach
	Tools   []Tool
	Log     *log.Logger
}

func (h *Handler) metadata() string { return h.Base + auth.MCPProtectedResourcePath }

func (h *Handler) logf(format string, args ...any) {
	if h.Log != nil {
		h.Log.Printf("mcp: "+format, args...)
	}
}

func (h *Handler) originAllowed(origin string) bool {
	if origin == "" {
		return true
	}
	o := strings.TrimSuffix(origin, "/")
	return o == h.Base || slices.Contains(h.Origins, o)
}

func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

func (h *Handler) challenge(w http.ResponseWriter, invalid bool) {
	v := `Bearer resource_metadata=` + strconv.Quote(h.metadata()) + `, scope=` + strconv.Quote(strings.Join(auth.Scopes, " "))
	if invalid {
		v = `Bearer error="invalid_token", error_description="the token is unknown, expired or revoked", resource_metadata=` +
			strconv.Quote(h.metadata()) + `, scope=` + strconv.Quote(strings.Join(auth.Scopes, " "))
	}
	w.Header().Set("WWW-Authenticate", v)
	writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token", "error_description": "an MCP bearer token is required"})
}

func (h *Handler) insufficient(w http.ResponseWriter, id json.RawMessage, tool string) {
	w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope=`+strconv.Quote(auth.ScopeRead+" "+auth.ScopeWrite)+
		`, resource_metadata=`+strconv.Quote(h.metadata()))
	writeJSON(w, http.StatusForbidden, response{JSONRPC: "2.0", ID: id, Error: &rpcError{
		Code: codeForbidden, Message: "tool " + tool + " needs scope " + auth.ScopeWrite + "; consent again to grant it"}})
}

func (h *Handler) grant(token string) (Grant, error) {
	g, account, err := h.Store.MCPAccess(token)
	if err != nil {
		return Grant{}, err
	}
	return Grant{ID: g.ID, Account: account, Factories: slices.Clone(g.Factories), Scope: g.Scope}, nil
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	writeJSON(w, status, response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r.Header.Get("Origin")) {
		h.logf("refused origin %q", r.Header.Get("Origin"))
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	token, ok := bearer(r)
	if !ok {
		h.challenge(w, false)
		return
	}
	g, err := h.grant(token)
	switch {
	case errors.Is(err, hub.ErrUnauthenticated), errors.Is(err, hub.ErrNotMember):
		h.challenge(w, true)
		return
	case err != nil:
		h.logf("authenticate: %v", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed: this server offers no stream", http.StatusMethodNotAllowed)
		return
	}
	if v := r.Header.Get(ProtocolHeader); v != "" && !slices.Contains(Protocols, v) {
		fail(w, http.StatusBadRequest, nil, codeInvalidRequest, "unsupported "+ProtocolHeader+" "+strconv.Quote(v)+"; supported: "+strings.Join(Protocols, ", "))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, nil, codeInvalidRequest, "the body is too large")
		return
	}
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '[' {
		fail(w, http.StatusBadRequest, nil, codeInvalidRequest, "batches are not supported: send one JSON-RPC message")
		return
	}
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		fail(w, http.StatusBadRequest, nil, codeParse, "the body is not a JSON-RPC message")
		return
	}
	if req.JSONRPC != "2.0" {
		fail(w, http.StatusBadRequest, req.ID, codeInvalidRequest, `jsonrpc must be "2.0"`)
		return
	}
	if req.Method == "" || len(req.ID) == 0 || string(req.ID) == "null" {
		if req.Method == "" && req.Result == nil && req.Error == nil {
			fail(w, http.StatusBadRequest, req.ID, codeInvalidRequest, "a request names a method")
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	h.dispatch(w, r, g, req)
}

func (h *Handler) dispatch(w http.ResponseWriter, r *http.Request, g Grant, req request) {
	ok := func(result any) { writeJSON(w, http.StatusOK, response{JSONRPC: "2.0", ID: req.ID, Result: result}) }
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := ProtocolLatest
		if slices.Contains(Protocols, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		ok(map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": ServerName, "title": "Satelle", "version": h.Version},
			"instructions":    h.instructions(),
		})
	case "ping":
		ok(map[string]any{})
	case "tools/list":
		ok(map[string]any{"tools": h.list()})
	case "tools/call":
		h.call(w, r, g, req)
	default:
		fail(w, http.StatusOK, req.ID, codeMethodNotFound, "method "+strconv.Quote(req.Method)+" is not offered")
	}
}

func (h *Handler) instructions() string {
	names := make([]string, 0, len(h.Tools))
	for _, t := range h.Tools {
		names = append(names, t.Name)
	}
	return "Satelle factories reachable through this connection. Tools: " + strings.Join(names, ", ") + ". Call get_guide first."
}

func (h *Handler) list() []map[string]any {
	out := make([]map[string]any, 0, len(h.Tools))
	for _, t := range h.Tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		out = append(out, map[string]any{
			"name": t.Name, "title": t.Title, "description": t.Description, "inputSchema": schema,
			"annotations": map[string]any{"readOnlyHint": !t.Write},
		})
	}
	return out
}

func (h *Handler) call(w http.ResponseWriter, r *http.Request, g Grant, req request) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
		fail(w, http.StatusOK, req.ID, codeInvalidParams, "tools/call needs params.name")
		return
	}
	i := slices.IndexFunc(h.Tools, func(t Tool) bool { return t.Name == p.Name })
	if i < 0 {
		fail(w, http.StatusOK, req.ID, codeInvalidParams, "unknown tool "+strconv.Quote(p.Name))
		return
	}
	t := h.Tools[i]
	if !g.Can(t.scope()) {
		h.logf("grant %s refused tool %s: scope %q", g.ID, t.Name, g.Scope)
		h.insufficient(w, req.ID, t.Name)
		return
	}
	out, err := t.Run(r.Context(), Call{Grant: g, Arguments: p.Arguments, reach: h.Reach, live: h.live(g)})
	if err != nil {
		writeJSON(w, http.StatusOK, response{JSONRPC: "2.0", ID: req.ID, Result: toolResult(err.Error(), true)})
		return
	}
	text, merr := json.Marshal(out)
	if merr != nil {
		h.logf("tool %s: encode: %v", t.Name, merr)
		fail(w, http.StatusOK, req.ID, codeInternal, "the tool's answer could not be encoded")
		return
	}
	writeJSON(w, http.StatusOK, response{JSONRPC: "2.0", ID: req.ID, Result: toolResult(string(text), false)})
}

func (h *Handler) live(g Grant) func(string) error {
	if h.Store == nil {
		return nil
	}
	return func(factory string) error { return h.Store.MCPLive(g.ID, factory) }
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}
