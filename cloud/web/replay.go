package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
)

var errOwnerReplays = cloud.Refuse(http.StatusForbidden, "Only the owner of this server may write the live rows of a factory anew.")

func (w *web) replayable(out http.ResponseWriter, r *http.Request, s session) error {
	if !s.Owner {
		return errOwnerReplays
	}
	replays, err := w.store.Replays(r.Context())
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "replay", Session: &s, Replays: replays})
}

func (w *web) startsReplay() bool {
	w.starting.Lock()
	defer w.starting.Unlock()
	if w.over.Err() != nil {
		return false
	}
	w.replays.Add(1)
	return true
}

func (w *web) replay(out http.ResponseWriter, r *http.Request, s session) error {
	if !s.Owner {
		return errOwnerReplays
	}
	factory, err := strconv.ParseInt(r.PostFormValue("factory"), 10, 64)
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "This form does not say which factory is meant. Open the page again.")
	}
	if !w.startsReplay() {
		return cloud.Refuse(http.StatusServiceUnavailable, "The server is ending. Try again in a moment.")
	}
	run, err := w.store.Replay(r.Context(), factory)
	if err != nil {
		w.replays.Done()
		if errors.Is(err, cloud.ErrNotFound) {
			return cloud.Refuse(http.StatusNotFound, "There is no such factory.")
		}
		return err
	}
	go func() {
		defer w.replays.Done()
		ctx := w.Report.Under(w.over, service.KindService, "replay")
		if err := run(ctx, pages.Rests(ctx)); err != nil {
			w.Log.Printf("the live rows of a factory were not written anew: %v", err)
			service.Fail(ctx, err)
		}
	}()
	http.Redirect(out, r, replayPath, http.StatusSeeOther)
	return nil
}
