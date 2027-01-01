package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const readerMark = "reader."

var (
	errOnlyReads = cloud.Refuse(http.StatusForbidden, "This sign-in only reads.")
	errReaderKey = cloud.Refuse(http.StatusForbidden, "This is not the key of a reader, or it was replaced or taken away.")
)

func (view) ReaderSignIn() string { return readerPath }

func reads(r *http.Request) bool {
	return r.Method != http.MethodPost && (strings.HasPrefix(r.URL.Path, pages.Root) || r.URL.Path == eventsPath)
}

func (w *web) askReaderKey(out http.ResponseWriter, _ *http.Request) error {
	return w.show(out, http.StatusOK, view{Page: "key"})
}

func (w *web) readerSignIn() service.Do {
	foreign := http.NewCrossOriginProtection()
	return func(out http.ResponseWriter, r *http.Request) error {
		if err := foreign.Check(r); err != nil {
			return cloud.Refuse(http.StatusForbidden, "A page of another site may not sign in here.")
		}
		r.Body = http.MaxBytesReader(out, r.Body, small)
		secret, factory, err := w.store.Read(r.Context(), strings.TrimSpace(r.PostFormValue("key")))
		if errors.Is(err, cloud.ErrNotFound) {
			return errReaderKey
		}
		if err != nil {
			return err
		}
		w.set(out, "session", readerMark+secret, store.ReadingLife)
		http.Redirect(out, r, pages.Address(factory), http.StatusSeeOther)
		return nil
	}
}
