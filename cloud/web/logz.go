package web

import (
	"net/http"

	"github.com/orbelle/satelle/v2/cloud"
)

func (w *web) logz(out http.ResponseWriter, r *http.Request, s session) error {
	if !s.Owner {
		return cloud.Refuse(http.StatusForbidden, "Only the owner of this server may read how its services do.")
	}
	copies, err := w.store.Copies(r.Context())
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "logz", Session: &s, Copies: copies})
}
