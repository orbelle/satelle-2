package auth

import (
	"cmp"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/server/web"
)

type browserSession struct {
	secret  string
	account string
}

func (s *SignIn) session(r *http.Request) (browserSession, bool) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return browserSession{}, false
	}
	account, err := s.Store.Session(c.Value)
	if err != nil {
		return browserSession{}, false
	}
	return browserSession{secret: c.Value, account: account}, true
}

func (s *SignIn) Account(r *http.Request) (string, bool) {
	sess, ok := s.session(r)
	return sess.account, ok
}

func SignInFor(next string) string {
	return SignInPath + "?" + url.Values{"next": {next}}.Encode()
}

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func SameOriginPost(r *http.Request, base string) bool {
	origin := r.Header.Get("Origin")
	if origin == base {
		return true
	}
	return (origin == "" || origin == "null") && r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func (s *SignIn) sameOrigin(w http.ResponseWriter, r *http.Request, page string) bool {
	if SameOriginPost(r, s.Base) {
		return true
	}
	s.logf("%s refused: Origin %q with Sec-Fetch-Site %q is not %s", page, r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site"), s.Base)
	http.Error(w, "forbidden: cross-origin request", http.StatusForbidden)
	return false
}

func (s *SignIn) checkCSRF(w http.ResponseWriter, r *http.Request, sess browserSession, page string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "malformed form", http.StatusBadRequest)
		return false
	}
	form := r.PostForm
	if len(form["csrf"]) != 1 || subtle.ConstantTimeCompare([]byte(form.Get("csrf")), []byte(csrfToken(sess.secret))) != 1 {
		s.logf("%s refused: missing or wrong CSRF token", page)
		http.Error(w, "forbidden: missing or wrong CSRF token", http.StatusForbidden)
		return false
	}
	return true
}

func (s *SignIn) Home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.session(r); ok {
		http.Redirect(w, r, web.FactoriesPath, http.StatusFound)
		return
	}
	view := web.HomeView{Site: s.Site, SignIn: SignInPath}
	web.Home(w, http.StatusOK, view)
}

func (s *SignIn) SignOut(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		view := web.SignOutView{Action: SignOutPath, SignIn: SignInPath}
		if sess, ok := s.session(r); ok {
			view.SignedIn, view.CSRF = true, csrfToken(sess.secret)
		}
		web.SignOut(w, http.StatusOK, view)
		return
	case http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.sameOrigin(w, r, "sign-out") {
		return
	}
	sess, ok := s.session(r)
	if !ok {
		clearSession(w)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !s.checkCSRF(w, r, sess, "sign-out") {
		return
	}
	if err := s.Store.EndSession(sess.secret); err != nil {
		s.logf("sign-out failed: end session: %v", err)
		http.Error(w, "sign-out failed", http.StatusInternalServerError)
		return
	}
	clearSession(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func connectionKind(kind string) string {
	switch kind {
	case KindDevice:
		return "device"
	case KindMCP:
		return "AI client"
	}
	return "CLI"
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

func connection(g GrantRecord) web.Connection {
	c := web.Connection{ID: g.ID, Kind: connectionKind(g.Kind), Principal: g.Principal, Host: g.Host, Created: stamp(g.Created), LastUsed: stamp(g.LastUsed),
		Factories: strings.Join(g.Factories, ", "), Scope: g.Scope}
	if g.Kind == KindMCP {
		c.Client = cmp.Or(g.ClientName, g.ClientID)
	}
	return c
}

func (s *SignIn) Connections(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodPost && !s.sameOrigin(w, r, "connections") {
		return
	}
	sess, ok := s.session(r)
	if !ok {
		if r.Method == http.MethodPost {
			http.Error(w, "forbidden: not signed in", http.StatusForbidden)
			return
		}
		http.Redirect(w, r, SignInPath+"?"+url.Values{"next": {ConnectionsPath}}.Encode(), http.StatusFound)
		return
	}
	view := web.ConnectionsView{Action: ConnectionsPath, CSRF: csrfToken(sess.secret)}
	if r.Method == http.MethodPost {
		if !s.checkCSRF(w, r, sess, "connections") {
			return
		}
		form := r.PostForm
		if len(form["grant"]) != 1 {
			http.Error(w, "malformed form", http.StatusBadRequest)
			return
		}
		err := s.Store.RevokeAccountGrant(sess.account, form.Get("grant"))
		if errors.Is(err, ErrUnknownGrant) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			s.logf("connections: revoke: %v", err)
			http.Error(w, "revoke failed", http.StatusInternalServerError)
			return
		}
		s.logf("connections: grant %s revoked by its account", form.Get("grant"))
		http.Redirect(w, r, ConnectionsPath, http.StatusSeeOther)
		return
	}
	if id := r.URL.Query().Get("revoke"); id != "" {
		g, err := s.Store.AccountGrant(sess.account, id)
		if errors.Is(err, ErrUnknownGrant) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			s.logf("connections: read grant: %v", err)
			http.Error(w, "server error", http.StatusInternalServerError)
			return
		}
		c := connection(g)
		view.Confirm = &c
		web.Connections(w, http.StatusOK, view)
		return
	}
	grants, err := s.Store.AccountGrants(sess.account)
	if err != nil {
		s.logf("connections: list grants: %v", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	for _, g := range grants {
		view.Connections = append(view.Connections, connection(g))
	}
	web.Connections(w, http.StatusOK, view)
}
