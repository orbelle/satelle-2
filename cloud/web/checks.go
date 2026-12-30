package web

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

var (
	errCheck    = cloud.Refuse(http.StatusForbidden, "The sign-in of the check was refused.")
	fingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
)

func (w *web) checkSignIn() service.Do {
	foreign := http.NewCrossOriginProtection()
	return func(out http.ResponseWriter, r *http.Request) error {
		r.Body = http.MaxBytesReader(out, r.Body, small)
		var said cloud.Statement
		statement := r.PostFormValue("statement")
		unread := json.Unmarshal([]byte(statement), &said)
		signature, unsigned := base64.StdEncoding.DecodeString(r.PostFormValue("signature"))
		key := cloud.Own("no key that is named")
		if fingerprint.MatchString(said.Key) {
			key = cloud.Own("the key " + said.Key)
		}
		refused := func(why cloud.Own) error {
			w.Log.Printf("a sign-in of a check with %s was refused: %s", key, why)
			return errCheck
		}
		switch {
		case foreign.Check(r) != nil:
			return refused("it came from a page of another site")
		case unread != nil || unsigned != nil:
			return refused("what was signed cannot be read")
		case said.Server != w.Base:
			return refused("it was signed for another server")
		}
		secret, factory, err := w.store.SignInCheck(r.Context(), said, func(public []byte) bool {
			return ed25519.Verify(public, cloud.CheckMessage(statement), signature)
		})
		for _, why := range []error{store.ErrSpent, store.ErrKey, store.ErrNoFactory} {
			if errors.Is(err, why) {
				return refused(cloud.Own(why.Error()))
			}
		}
		if err != nil {
			return err
		}
		w.Log.Printf("a check signed in with %s to the factory %s", key, factory)
		w.set(out, "session", cloud.CheckMark+secret, store.ReadingLife)
		http.Redirect(out, r, pages.Address(factory), http.StatusSeeOther)
		return nil
	}
}
