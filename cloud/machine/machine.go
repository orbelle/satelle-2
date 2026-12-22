package machine

import (
	"cmp"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	large = 64 << 20
	small = 1 << 20
)

func New(s *service.Service, held *store.Hub) http.Handler {
	mux := http.NewServeMux()
	on := func(pattern string, do func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error)) {
		mux.Handle(pattern, s.Machine(func(w http.ResponseWriter, r *http.Request) error {
			who, err := held.Who(r.Context(), service.Bearer(r))
			if errors.Is(err, cloud.ErrNotFound) {
				return cloud.Refuse(http.StatusUnauthorized, "this machine is not signed in")
			}
			if err != nil {
				return err
			}
			answer, err := do(w, r, who)
			var other store.Mismatch
			switch {
			case errors.Is(err, cloud.ErrNotFound):
				return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
			case errors.As(err, &other):
				return cloud.Refuse(http.StatusConflict, "%s", other)
			case errors.Is(err, store.ErrNotPrime):
				return cloud.Refuse(http.StatusPreconditionFailed, "%v", err)
			case err != nil:
				return err
			}
			service.Write(w, http.StatusOK, answer)
			return nil
		}))
	}
	mux.Handle("/", s.Machine(func(http.ResponseWriter, *http.Request) error {
		return cloud.Refuse(http.StatusNotFound, "the hub has nothing here")
	}))
	on("POST "+cloud.FactoriesPath, func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		var asked cloud.Join
		if err := service.Read(w, r, large, &asked); err != nil {
			return nil, err
		}
		if asked.Name == "" || len(asked.Name) > 255 || strings.ContainsFunc(asked.Name, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return nil, cloud.Refuse(http.StatusBadRequest, "the factory has no name that can be shown")
		}
		return held.Join(r.Context(), who, asked.Name, asked.First)
	})
	on("GET "+cloud.HeadPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		return held.Head(r.Context(), who, r.URL.Query().Get("factory"))
	})
	on("POST "+cloud.EventsPath, func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		var events []ledger.Event
		if err := service.Read(w, r, large, &events); err != nil {
			return nil, err
		}
		q := r.URL.Query()
		term, err := strconv.ParseUint(cmp.Or(q.Get("term"), "0"), 10, 63)
		if err != nil {
			return nil, cloud.Refuse(http.StatusBadRequest, "the number of the prime cannot be read")
		}
		return held.Add(r.Context(), who, q.Get("factory"), term, events)
	})
	on("GET "+cloud.EventsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		q := r.URL.Query()
		after, err := strconv.ParseUint(cmp.Or(q.Get("after"), "0"), 10, 63)
		if err != nil {
			return nil, cloud.Refuse(http.StatusBadRequest, "the number of the event cannot be read")
		}
		return held.Events(r.Context(), who, q.Get("factory"), after)
	})
	on("GET "+cloud.HostsPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		return held.Hosts(r.Context(), who, r.URL.Query().Get("factory"))
	})
	on("POST "+cloud.PrimePath, func(w http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		var b cloud.Beat
		if err := service.Read(w, r, small, &b); err != nil {
			return nil, err
		}
		return held.Beat(r.Context(), who, r.URL.Query().Get("factory"), b)
	})
	on("POST "+cloud.HandBackPath, func(_ http.ResponseWriter, r *http.Request, who store.Machine) (any, error) {
		return held.HandBack(r.Context(), who, r.URL.Query().Get("factory"))
	})
	return mux
}
