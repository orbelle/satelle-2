package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/server/web"
)

const (
	InvitePath       = "/invite"
	InviteRedeemPath = "/invite/redeem"
)

type redeemOutcome struct {
	status  int
	code    string
	message string
}

// redeem binds account by an invitation: of the factory of a CLI's sign-in
// token (factory), or of any factory for a browser session (anyFactory).
func (s *SignIn) redeem(code, account string, anyFactory bool, factory, via string) (Binding, redeemOutcome) {
	var b Binding
	var err error
	if anyFactory {
		b, err = s.Store.RedeemInvitation(strings.TrimSpace(code), account)
	} else {
		b, err = s.Store.RedeemInvitationFor(strings.TrimSpace(code), account, factory)
	}
	switch {
	case errors.Is(err, ErrInvitationInvalid):
		s.logf("invitation redemption refused (%s): spent, expired or unknown code", via)
		return b, redeemOutcome{http.StatusBadRequest, "invalid_invitation", ErrInvitationInvalid.Error()}
	case errors.Is(err, ErrAccountBound), errors.Is(err, ErrPrincipalBound):
		s.logf("invitation redemption refused (%s): %v", via, err)
		return b, redeemOutcome{http.StatusConflict, "conflict", err.Error()}
	case err != nil:
		s.logf("invitation redemption failed (%s): %v", via, err)
		return b, redeemOutcome{http.StatusInternalServerError, "server_error", "the invitation could not be redeemed"}
	}
	s.logf("invitation redeemed (%s): an account is bound to principal %q", via, b.Principal)
	return b, redeemOutcome{status: http.StatusOK}
}

func (s *SignIn) RedeemInvitation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		tokenError(w, http.StatusMethodNotAllowed, "invalid_request", "POST only")
		return
	}
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || bearer == "" || len(r.Header.Values("Authorization")) != 1 {
		tokenError(w, http.StatusUnauthorized, "invalid_token", "a sign-in access token is required")
		return
	}
	account, factory, err := s.Store.PersonAccount(bearer)
	if err != nil {
		tokenError(w, http.StatusUnauthorized, "invalid_token", "a live sign-in access token is required")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Code == "" {
		tokenError(w, http.StatusBadRequest, "invalid_request", "the body must be {\"code\": CODE}")
		return
	}
	b, out := s.redeem(body.Code, account, false, factory, "CLI")
	if out.status != http.StatusOK {
		tokenError(w, out.status, out.code, out.message)
		return
	}
	reply := map[string]any{"principal": b.Principal}
	// A signed token names the principal it was issued for: the one the
	// client holds names none yet, so it gets one that does.
	if token, expires, err := s.Store.Reissue(bearer); err != nil {
		s.logf("invitation redeemed, but no new access token: %v", err)
	} else if token != "" {
		reply["access_token"], reply["expires_in"] = token, expires
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *SignIn) Invite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	view := web.InviteView{Action: InvitePath, SignIn: LoginPath + "?next=" + InvitePath}
	render := func(status int, step, msg string) {
		view.Step, view.Message = step, msg
		web.Invite(w, status, view)
	}
	c, err := r.Cookie(SessionCookie)
	var account string
	if err == nil {
		account, err = s.Store.Session(c.Value)
	}
	if err != nil {
		if r.Method == http.MethodPost {
			render(http.StatusUnauthorized, web.InviteSignIn, "")
			return
		}
		render(http.StatusOK, web.InviteSignIn, "")
		return
	}
	view.SignedIn, view.CSRF = true, csrfToken(c.Value)
	if b, ok, err := s.Store.Binding(account); err != nil {
		s.logf("invite page: read binding: %v", err)
		http.Error(w, "invitation failed", http.StatusInternalServerError)
		return
	} else if ok {
		view.Principal = b.Principal
	}
	if r.Method != http.MethodPost {
		render(http.StatusOK, web.InviteEnter, "")
		return
	}
	if !s.sameOrigin(w, r, "invite page") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "malformed form", http.StatusBadRequest)
		return
	}
	form := r.PostForm
	if len(form["csrf"]) != 1 || subtle.ConstantTimeCompare([]byte(form.Get("csrf")), []byte(view.CSRF)) != 1 {
		s.logf("invite page refused: missing or wrong CSRF token")
		http.Error(w, "forbidden: missing or wrong CSRF token", http.StatusForbidden)
		return
	}
	if len(form["code"]) != 1 || strings.TrimSpace(form.Get("code")) == "" {
		render(http.StatusBadRequest, web.InviteEnter, "Enter the invitation code you were given.")
		return
	}
	b, out := s.redeem(form.Get("code"), account, true, "", "browser")
	switch out.status {
	case http.StatusOK:
		view.Principal = b.Principal
		render(http.StatusOK, web.InviteDone, "You joined this factory as "+b.Principal+".")
	case http.StatusBadRequest:
		render(out.status, web.InviteEnter, "That invitation is not valid: it is spent, expired or unknown. Ask the owner for a new one.")
	case http.StatusConflict:
		render(out.status, web.InviteError, "Refused: "+out.message+".")
	default:
		http.Error(w, "invitation failed", out.status)
	}
}
