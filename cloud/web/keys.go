package web

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (w *web) settings(out http.ResponseWriter, r *http.Request, s session) error {
	keys, err := w.store.Keys(r.Context(), s.ID)
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "settings", Session: &s, Keys: keys, Open: r.URL.Query().Get("open")})
}

func (w *web) revokeKey(out http.ResponseWriter, r *http.Request, s session) error {
	err := w.store.RevokeKey(r.Context(), s.ID, r.PostFormValue("key"))
	if err != nil && !errors.Is(err, cloud.ErrNotFound) {
		return err
	}
	http.Redirect(out, r, settingsPath, http.StatusSeeOther)
	return nil
}

func (w *web) credential(do func(http.ResponseWriter, *http.Request, store.Holder) error) service.Do {
	return func(out http.ResponseWriter, r *http.Request) error {
		h, err := w.store.Holder(r.Context(), service.Bearer(r))
		if errors.Is(err, cloud.ErrNotFound) {
			return cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
		}
		if err != nil {
			return err
		}
		if h.Factory != "" {
			return cloud.Refuse(http.StatusForbidden, "this machine is signed in with a key for the factory %s only, and that does not reach the keys of %s", h.Factory, h.Principal)
		}
		return do(out, r, h)
	}
}

func (w *web) listKeys(out http.ResponseWriter, r *http.Request, h store.Holder) error {
	keys, err := w.store.Keys(r.Context(), h.ID)
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, keys)
	return nil
}

func (w *web) askKey(out http.ResponseWriter, r *http.Request, h store.Holder) error {
	var asked cloud.NewKey
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	if !shown(asked.Name) || !shown(asked.Machine) || asked.Factory != "" && !shown(asked.Factory) {
		return cloud.Refuse(http.StatusBadRequest, "the key, its machine or its factory has no name that can be shown")
	}
	if asked.Work && asked.Factory == "" {
		return cloud.Refuse(http.StatusBadRequest, "a key for work only names its factory")
	}
	if len(asked.Public) != ed25519.PublicKeySize {
		return cloud.Refuse(http.StatusBadRequest, "it is not the public half of an Ed25519 key")
	}
	word := newWord()
	made, err := w.store.AskKey(r.Context(), h.ID, asked, word)
	if errors.Is(err, store.ErrName) {
		return cloud.Refuse(http.StatusConflict, "%v", err)
	}
	if err != nil {
		return err
	}
	if made {
		service.Write(out, http.StatusOK, cloud.Device{})
		return nil
	}
	service.Write(out, http.StatusOK, w.waits("", word))
	return nil
}

func (w *web) keyMade(out http.ResponseWriter, r *http.Request, h store.Holder) error {
	key, err := w.store.KeyMade(r.Context(), h.ID, r.URL.Query().Get("fingerprint"))
	switch {
	case errors.Is(err, store.ErrWaiting):
		return cloud.Refuse(http.StatusTooEarly, "%v", err)
	case errors.Is(err, store.ErrRefused):
		return cloud.Refuse(http.StatusForbidden, "the key was refused")
	case errors.Is(err, store.ErrGone):
		return cloud.Refuse(http.StatusGone, "%v", err)
	case err != nil:
		return err
	}
	service.Write(out, http.StatusOK, key)
	return nil
}

func (w *web) dropKey(out http.ResponseWriter, r *http.Request, h store.Holder) error {
	var asked cloud.RevokeKey
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	err := w.store.RevokeKey(r.Context(), h.ID, asked.Key)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "you have no key %s", asked.Key)
	}
	if err != nil {
		return err
	}
	out.WriteHeader(http.StatusNoContent)
	return nil
}

func (w *web) challenge(out http.ResponseWriter, r *http.Request) error {
	value, err := w.store.Challenge(r.Context())
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, cloud.Challenge{Value: value})
	return nil
}

func (w *web) redeemKey(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.Signed
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	refused := func(why cloud.Own) error {
		w.Log.Printf("a sign-in with a key was refused: %s", why)
		return cloud.Refuse(http.StatusForbidden, "the sign-in was refused: the key is not in use here, or what it signed is for another server, is used, or is more than a minute from the server's clock")
	}
	var said cloud.Statement
	if json.Unmarshal([]byte(asked.Statement), &said) != nil || !shown(said.Host) {
		return refused("what was signed cannot be read")
	}
	if said.Server != w.Base {
		return refused("it was signed for another server")
	}
	if time.Since(said.At).Abs() > store.ChallengeLife {
		return refused("it was signed more than a minute from now")
	}
	c, err := w.store.SignInWithKey(r.Context(), said, asked.Replaces, func(public []byte) bool {
		return ed25519.Verify(public, asked.Message(), asked.Signature)
	})
	for _, why := range []error{store.ErrSpent, store.ErrKey} {
		if errors.Is(err, why) {
			return refused(cloud.Own(why.Error()))
		}
	}
	if err != nil {
		return err
	}
	c.Hub = w.Hub
	service.Write(out, http.StatusOK, c)
	return nil
}
