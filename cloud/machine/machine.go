package machine

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

const large = 64 << 20

func New(s *service.Service, held *store.Hub) http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, do func(w http.ResponseWriter, r *http.Request, account int64) (cloud.Head, error)) {
		mux.Handle(pattern, s.Machine(func(w http.ResponseWriter, r *http.Request) error {
			account, err := held.Account(r.Context(), service.Bearer(r))
			if errors.Is(err, cloud.ErrNotFound) {
				return cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
			}
			if err != nil {
				return err
			}
			head, err := do(w, r, account)
			var other store.Mismatch
			switch {
			case errors.Is(err, cloud.ErrNotFound):
				return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
			case errors.As(err, &other):
				return cloud.Refuse(http.StatusConflict, "%s", other)
			case err != nil:
				return err
			}
			service.Write(w, http.StatusOK, head)
			return nil
		}))
	}
	mux.Handle("/", s.Machine(func(http.ResponseWriter, *http.Request) error {
		return cloud.Refuse(http.StatusNotFound, "the hub has nothing here")
	}))
	on("POST "+cloud.FactoriesPath, func(w http.ResponseWriter, r *http.Request, account int64) (cloud.Head, error) {
		var asked cloud.Join
		if err := service.Read(w, r, large, &asked); err != nil {
			return cloud.Head{}, err
		}
		if asked.Name == "" || len(asked.Name) > 255 || strings.ContainsFunc(asked.Name, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return cloud.Head{}, cloud.Refuse(http.StatusBadRequest, "the factory has no name that can be shown")
		}
		return held.Join(r.Context(), account, asked.Name, asked.First)
	})
	on("GET "+cloud.HeadPath, func(_ http.ResponseWriter, r *http.Request, account int64) (cloud.Head, error) {
		return held.Head(r.Context(), account, r.URL.Query().Get("factory"))
	})
	on("POST "+cloud.EventsPath, func(w http.ResponseWriter, r *http.Request, account int64) (cloud.Head, error) {
		var events []ledger.Event
		if err := service.Read(w, r, large, &events); err != nil {
			return cloud.Head{}, err
		}
		return held.Add(r.Context(), account, r.URL.Query().Get("factory"), events)
	})
	return mux
}
