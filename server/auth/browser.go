package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
)

type Browser struct {
	Account string
	CSRF    string
	secret  string
}

var ErrSessionEnded = errors.New("the browser session ended or its account is no longer bound to the principal")

func (s *SignIn) Browser(r *http.Request) (Browser, bool) {
	sess, ok := s.session(r)
	if !ok {
		return Browser{}, false
	}
	return Browser{Account: sess.account, CSRF: csrfToken(sess.secret), secret: sess.secret}, true
}

func (b Browser) SessionDigest() string {
	sum := sha256.Sum256([]byte("satelle-web-session\x00" + b.secret))
	return "web-" + hex.EncodeToString(sum[:16])
}

func (s *SignIn) Posted(w http.ResponseWriter, r *http.Request, page string, limit int64) (Browser, bool) {
	if !s.sameOrigin(w, r, page) {
		return Browser{}, false
	}
	sess, ok := s.session(r)
	if !ok {
		http.Error(w, "forbidden: not signed in", http.StatusForbidden)
		return Browser{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "malformed form", http.StatusBadRequest)
		return Browser{}, false
	}
	if len(r.PostForm["csrf"]) != 1 || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(csrfToken(sess.secret))) != 1 {
		s.logf("%s refused: missing or wrong CSRF token", page)
		http.Error(w, "forbidden: missing or wrong CSRF token", http.StatusForbidden)
		return Browser{}, false
	}
	return Browser{Account: sess.account, CSRF: csrfToken(sess.secret), secret: sess.secret}, true
}

func (s *SignIn) Live(b Browser, principal string) error { return s.LiveIn(s.Store, b, principal) }

// LiveIn is Live in the factory of store, a view of the sign-in store.
func (s *SignIn) LiveIn(store *Store, b Browser, principal string) error {
	account, err := s.Store.Session(b.secret)
	if err != nil || account != b.Account {
		return ErrSessionEnded
	}
	bound, ok, err := store.Binding(account)
	if err != nil {
		return fmt.Errorf("read the account's binding: %w", err)
	}
	if !ok || bound.Principal != principal {
		return ErrSessionEnded
	}
	return nil
}
