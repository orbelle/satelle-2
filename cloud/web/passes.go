package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func (w *web) ofMachine(out http.ResponseWriter, r *http.Request, asked any) (who store.Holder, err error) {
	who, err = w.store.Holder(r.Context(), service.Bearer(r))
	if errors.Is(err, cloud.ErrNotFound) {
		return who, cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
	}
	if err != nil {
		return who, err
	}
	return who, service.Read(out, r, small, asked)
}

func (w *web) ofPrime(out http.ResponseWriter, r *http.Request, asked any) (token string, err error) {
	_, err = w.ofMachine(out, r, asked)
	return service.Bearer(r), err
}

func notPrime(err error, factory string) error {
	if errors.Is(err, store.ErrNotPrime) {
		return cloud.Refuse(http.StatusPreconditionFailed, "this machine is not prime of the factory %s now", factory)
	}
	return err
}

func (w *web) askPass(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.AskPass
	token, err := w.ofPrime(out, r, &asked)
	if err != nil {
		return err
	}
	life := time.Duration(asked.Milliseconds) * time.Millisecond
	if !shown(asked.Remote) || life <= 0 {
		return cloud.Refuse(http.StatusBadRequest, "the remote has no name that can be shown, or its life is over")
	}
	pass, err := w.store.GivePass(r.Context(), token, asked.Factory, asked.Remote, life)
	if err != nil {
		return notPrime(err, asked.Factory)
	}
	service.Write(out, http.StatusOK, cloud.Pass{Pass: pass})
	return nil
}

func (w *web) endPass(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.EndPass
	token, err := w.ofPrime(out, r, &asked)
	if err != nil {
		return err
	}
	if err := w.store.EndRemote(r.Context(), token, asked.Factory, asked.Remote); err != nil {
		return notPrime(err, asked.Factory)
	}
	out.WriteHeader(http.StatusNoContent)
	return nil
}

func (w *web) passRefused(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.EndPass
	token, err := w.ofPrime(out, r, &asked)
	if err != nil {
		return err
	}
	refused, err := w.store.PassRefused(r.Context(), token, asked.Factory, asked.Remote)
	if err != nil {
		return notPrime(err, asked.Factory)
	}
	service.Write(out, http.StatusOK, cloud.PassRefused{Refused: refused})
	return nil
}

func (w *web) redeemPass(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.RedeemPass
	if err := service.Read(out, r, small, &asked); err != nil {
		return err
	}
	if !shown(asked.Machine) {
		return cloud.Refuse(http.StatusBadRequest, "the machine has no name that can be shown")
	}
	c, err := w.store.SignInWithPass(r.Context(), asked.Pass, asked.Remote, asked.Machine, asked.Replaces)
	if errors.Is(err, store.ErrPass) {
		w.Log.Print("a sign-in with a pass was refused")
		return cloud.Refuse(http.StatusForbidden, "the sign-in was refused: %v", err)
	}
	if err != nil {
		return err
	}
	c.Hub = w.Hub
	service.Write(out, http.StatusOK, c)
	return nil
}
