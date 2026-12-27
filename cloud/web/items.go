package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
)

func (w *web) item(out http.ResponseWriter, r *http.Request) error {
	who, err := w.store.Holder(r.Context(), service.Bearer(r))
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
	}
	if err != nil {
		return err
	}
	account, err := w.store.Reads(r.Context(), who)
	if err != nil {
		return err
	}
	id := r.PathValue("item")
	a := pages.FoundItem{Only: who.Factory}
	ctx := context.WithValue(r.Context(), sessionKey{}, &session{Account: account})
	a.Factories, err = w.pages.Item(ctx, id, func(factory string, err error) {
		w.Log.Printf("the ledger of %s was not read for an item: %v", factory, err)
		a.Unread = append(a.Unread, factory)
	})
	if err != nil {
		return err
	}
	a.Says = saysOf(id, a)
	service.Write(out, http.StatusOK, a)
	return nil
}

func saysOf(id string, a pages.FoundItem) string {
	says := "no factory that this machine may read has " + id
	if len(a.Factories) != 0 {
		var names []string
		for _, in := range a.Factories {
			names = append(names, in.Factory)
		}
		says = id + " is in " + strings.Join(names, ", ")
	}
	if len(a.Unread) != 0 {
		says += fmt.Sprintf("; the ledger of %s could not be read now, so whether it is there is not known", strings.Join(a.Unread, ", "))
	}
	if a.Only != "" {
		says += fmt.Sprintf("; only the factory %s was looked in: this machine is signed in with a key for it", a.Only)
	}
	return says
}
