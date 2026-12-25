package web

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	resourcePath  = "/.well-known/oauth-protected-resource"
	issuerPath    = "/.well-known/oauth-authorization-server"
	registerPath  = "/oauth/register"
	authorizePath = "/oauth/authorize"
	tokenPath     = "/oauth/token"

	scope       = "read"
	longestAsk  = 2500
	longestID   = 1 << 10
	longestName = 80
)

var (
	plainHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)
	hashed    = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

type registered struct {
	Name      string   `json:"n,omitempty"`
	Redirects []string `json:"r"`
}

type oauthFault struct {
	Code string `json:"error"`
	Text string `json:"error_description"`
}

type field struct{ Name, Value string }

type asking struct {
	registered
	To       string
	Resource string
	values   url.Values
}

var askFields = []string{"response_type", "client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "resource"}

func (a asking) Fields() (all []field) {
	for _, name := range askFields {
		if value := a.values.Get(name); value != "" {
			all = append(all, field{name, value})
		}
	}
	return all
}

func (a asking) origin() string {
	if u, err := url.Parse(a.To); err == nil && u.Host != "" {
		return " " + u.Scheme + "://" + u.Host
	}
	return ""
}

func (w *web) resource(out http.ResponseWriter, _ *http.Request) error {
	service.Write(out, http.StatusOK, map[string]any{"resource": w.Base + mcpPath, "authorization_servers": []string{w.Base},
		"scopes_supported": []string{scope}, "bearer_methods_supported": []string{"header"}, "resource_name": "Satelle"})
	return nil
}

func (w *web) issuer(out http.ResponseWriter, _ *http.Request) error {
	service.Write(out, http.StatusOK, map[string]any{"issuer": w.Base, "authorization_endpoint": w.Base + authorizePath,
		"token_endpoint": w.Base + tokenPath, "registration_endpoint": w.Base + registerPath, "scopes_supported": []string{scope},
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"authorization_response_iss_parameter_supported": true})
	return nil
}

func loopback(u *url.URL) bool {
	return u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

func redirectOf(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || !shown(raw) || !plainHost.MatchString(u.Host) || u.User != nil || u.Fragment != "" || u.Scheme != "https" && !loopback(u) {
		return nil
	}
	return u
}

func where(redirect string) string {
	u, err := url.Parse(redirect)
	if err != nil || loopback(u) {
		return "a program on this machine"
	}
	return u.Host
}

func (c registered) fault() *oauthFault {
	if c.Name != "" && (!shown(c.Name) || len([]rune(c.Name)) > longestName) {
		return &oauthFault{"invalid_client_metadata", "client_name cannot be shown, or is longer than " + strconv.Itoa(longestName) + " characters"}
	}
	if len(c.Redirects) == 0 || slices.ContainsFunc(c.Redirects, func(raw string) bool { return redirectOf(raw) == nil }) {
		return &oauthFault{"invalid_redirect_uri", "each of redirect_uris must be https, or http on localhost or 127.0.0.1"}
	}
	return nil
}

func (c registered) id() string {
	data, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(data)
}

func clientOf(id string) (c registered, ok bool) {
	data, err := base64.RawURLEncoding.DecodeString(id)
	ok = err == nil && len(id) <= longestID && json.Unmarshal(data, &c) == nil && c.fault() == nil
	return c, ok
}

func (c registered) answersAt(raw string) bool {
	to := redirectOf(raw)
	return to != nil && slices.ContainsFunc(c.Redirects, func(known string) bool {
		u := redirectOf(known)
		if !loopback(u) || !loopback(to) {
			return known == raw
		}
		u.Host, to.Host = u.Hostname(), to.Hostname()
		return u.String() == to.String()
	})
}

func (w *web) register(out http.ResponseWriter, r *http.Request) error {
	var asked struct {
		Name      string   `json:"client_name"`
		Redirects []string `json:"redirect_uris"`
	}
	refused := func(f *oauthFault) error {
		service.Write(out, http.StatusBadRequest, f)
		return nil
	}
	if err := service.Read(out, r, small, &asked); err != nil {
		return refused(&oauthFault{"invalid_client_metadata", err.Error()})
	}
	c := registered{asked.Name, asked.Redirects}
	if f := c.fault(); f != nil {
		return refused(f)
	}
	id := c.id()
	if len(id) > longestID {
		return refused(&oauthFault{"invalid_client_metadata", "the name and the redirect addresses are too long"})
	}
	answer := map[string]any{"client_id": id, "redirect_uris": c.Redirects, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "scope": scope}
	if c.Name != "" {
		answer["client_name"] = c.Name
	}
	service.Write(out, http.StatusCreated, answer)
	return nil
}

func (w *web) brief(do service.Do) service.Do {
	return func(out http.ResponseWriter, r *http.Request) error {
		if len(r.URL.RequestURI()) > longestAsk {
			return cloud.Refuse(http.StatusRequestURITooLong, "What the client asks is longer than %d bytes, and more is not taken. Nothing was allowed.", longestAsk)
		}
		return do(out, r)
	}
}

func (w *web) asked(q url.Values) (a asking, f *oauthFault, err error) {
	client, ok := clientOf(q.Get("client_id"))
	if !ok {
		return a, nil, cloud.Refuse(http.StatusBadRequest, "This server does not know the client that asks. Connect it again.")
	}
	a = asking{registered: client, To: q.Get("redirect_uri"), Resource: w.Base + mcpPath, values: q}
	if !client.answersAt(a.To) {
		return a, nil, cloud.Refuse(http.StatusBadRequest, "The client asks for an answer at an address that it did not register. Nothing was allowed.")
	}
	switch {
	case q.Get("response_type") != "code":
		f = &oauthFault{"unsupported_response_type", "response_type must be code"}
	case q.Get("code_challenge_method") != "S256" || !hashed.MatchString(q.Get("code_challenge")):
		f = &oauthFault{"invalid_request", "a code_challenge of the method S256 is needed"}
	case !w.serves(q):
		f = &oauthFault{"invalid_target", "resource must be " + a.Resource}
	}
	return a, f, nil
}

func (w *web) serves(q url.Values) bool {
	return cmp.Or(q.Get("resource"), w.Base+mcpPath) == w.Base+mcpPath
}

func (w *web) back(out http.ResponseWriter, r *http.Request, a asking, more url.Values) error {
	to, err := url.Parse(a.To)
	if err != nil {
		return err
	}
	q := to.Query()
	for name, values := range more {
		q[name] = values
	}
	q.Set("iss", w.Base)
	if state := a.values.Get("state"); state != "" {
		q.Set("state", state)
	}
	to.RawQuery = q.Encode()
	http.Redirect(out, r, to.String(), http.StatusSeeOther)
	return nil
}

func (f *oauthFault) values() url.Values {
	return url.Values{"error": {f.Code}, "error_description": {f.Text}}
}

func (w *web) authorize(out http.ResponseWriter, r *http.Request, s session) error {
	a, f, err := w.asked(r.URL.Query())
	if err != nil {
		return err
	}
	if f != nil {
		return w.back(out, r, a, f.values())
	}
	return w.show(out, http.StatusOK, view{Page: "allow", Session: &s, Asking: a})
}

func (w *web) allow(out http.ResponseWriter, r *http.Request, s session) error {
	a, f, err := w.asked(r.PostForm)
	if err != nil {
		return err
	}
	switch decision := r.PostFormValue("decision"); {
	case f != nil:
	case decision == "allow":
		code, err := w.store.Allow(r.Context(), s.ID, a.Name, a.values.Get("client_id"), a.To, a.values.Get("code_challenge"))
		if err != nil {
			return err
		}
		return w.back(out, r, a, url.Values{"code": {code}})
	case decision == "deny":
		f = &oauthFault{"access_denied", "the person did not allow it"}
	default:
		return cloud.Refuse(http.StatusBadRequest, "The answer is neither allow nor deny.")
	}
	return w.back(out, r, a, f.values())
}

func (w *web) token(out http.ResponseWriter, r *http.Request) error {
	refused := func(code, text string) error {
		service.Write(out, http.StatusBadRequest, oauthFault{code, text})
		return nil
	}
	r.Body = http.MaxBytesReader(out, r.Body, small)
	if err := r.ParseForm(); err != nil {
		return refused("invalid_request", "the form cannot be read")
	}
	q := r.PostForm
	if !w.serves(q) {
		return refused("invalid_target", "resource must be "+w.Base+mcpPath)
	}
	var t store.Tokens
	var err error
	switch q.Get("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(q.Get("code_verifier")))
		t, err = w.store.RedeemCode(r.Context(), q.Get("code"), q.Get("client_id"), q.Get("redirect_uri"), base64.RawURLEncoding.EncodeToString(sum[:]))
	case "refresh_token":
		t, err = w.store.Renew(r.Context(), q.Get("refresh_token"), q.Get("client_id"))
	default:
		return refused("unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
	}
	if errors.Is(err, cloud.ErrNotFound) {
		return refused("invalid_grant", "what was given is not good, was used before, is too old, or belongs to another client")
	}
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, map[string]any{"access_token": t.Access, "token_type": "Bearer", "expires_in": int(store.AccessLife.Seconds()), "refresh_token": t.Refresh, "scope": scope})
	return nil
}

func (w *web) clients(out http.ResponseWriter, r *http.Request, s session) error {
	clients, err := w.store.Clients(r.Context(), s.ID)
	if err != nil {
		return err
	}
	factories, err := w.reader.Factories(r.Context(), s.ID)
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "clients", Session: &s, Clients: clients, Factories: factories, Asking: asking{Resource: w.Base + mcpPath}, Open: r.URL.Query().Get("open")})
}

func (w *web) endClient(out http.ResponseWriter, r *http.Request, s session) error {
	id, err := strconv.ParseInt(r.PostFormValue("client"), 10, 64)
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "There is no such client.")
	}
	if err := w.store.EndClient(r.Context(), s.ID, id); err != nil {
		return err
	}
	http.Redirect(out, r, clientsPath, http.StatusSeeOther)
	return nil
}

func changeAt(client int64, factory string) string {
	return changePath + "?" + url.Values{"client": {strconv.FormatInt(client, 10)}, "factory": {factory}}.Encode()
}

func (w *web) changing(r *http.Request, s session, asked url.Values) (c store.Client, factory string, err error) {
	clients, err := w.store.Clients(r.Context(), s.ID)
	if err != nil {
		return c, "", err
	}
	factories, err := w.reader.Factories(r.Context(), s.ID)
	if err != nil {
		return c, "", err
	}
	i := slices.IndexFunc(clients, func(c store.Client) bool { return strconv.FormatInt(c.ID, 10) == asked.Get("client") })
	if i < 0 || !slices.ContainsFunc(factories, func(f cloud.Factory) bool { return f.Name == asked.Get("factory") }) {
		return c, "", cloud.Refuse(http.StatusNotFound, "There is no such client, or no such factory.")
	}
	return clients[i], asked.Get("factory"), nil
}

func (w *web) askChange(out http.ResponseWriter, r *http.Request, s session) error {
	c, factory, err := w.changing(r, s, r.URL.Query())
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "change", Session: &s, Clients: []store.Client{c}, Factory: factory})
}

func (w *web) letChange(out http.ResponseWriter, r *http.Request, s session) error {
	c, factory, err := w.changing(r, s, r.PostForm)
	if err != nil {
		return err
	}
	decision := r.PostFormValue("decision")
	if decision != "allow" && decision != "deny" {
		return cloud.Refuse(http.StatusBadRequest, "The answer is neither allow nor deny.")
	}
	if err := w.store.LetChange(r.Context(), s.ID, c.ID, factory, decision == "allow"); err != nil {
		return err
	}
	http.Redirect(out, r, clientsPath, http.StatusSeeOther)
	return nil
}
