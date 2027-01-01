package web

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	hubAnswers = 3 * time.Second
	healthRead = 64 << 10
)

type hubKey struct{}

var toHub = http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (w *web) services(out http.ResponseWriter, r *http.Request) error {
	s, err := w.asker(r)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusUnauthorized, "nobody is signed in")
	}
	if err != nil {
		return err
	}
	a, err := w.stands(r.Context(), s, r.URL.Query().Get("factory"))
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "no such factory")
	}
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, a)
	return nil
}

func (w *web) asker(r *http.Request) (session, error) {
	secret := service.Bearer(r)
	if secret == "" || strings.HasPrefix(secret, cloud.CheckMark) || strings.HasPrefix(secret, readerMark) {
		return w.opened(r.Context(), cmp.Or(secret, w.get(r, "session")), "")
	}
	who, err := w.store.Holder(r.Context(), secret)
	if err != nil {
		return session{}, err
	}
	account, err := w.store.Reads(r.Context(), who)
	return session{Account: account}, err
}

func (w *web) stands(ctx context.Context, s session, factory string) (a cloud.Services, err error) {
	in := s.In(factory)
	if !in.May(engine.RightSee) {
		return a, cloud.ErrNotFound
	}
	if a, err = w.store.Services(ctx, in); err != nil {
		return a, err
	}
	a.Hub = w.hubStands(ctx)
	return a, nil
}

func (w *web) hubStands(ctx context.Context) (said cloud.HubStands) {
	if said, ok := ctx.Value(hubKey{}).(cloud.HubStands); ok {
		return said
	}
	if w.Hub == w.Base {
		return cloud.HubStands{Own: true}
	}
	took, answers := w.hubTook(ctx)
	if said.Answers = &answers; answers {
		said.MS = &took
	}
	return said
}

func (w *web) withHub(ctx context.Context) (context.Context, error) {
	if w.Hub == w.Base {
		return ctx, nil
	}
	mine, _ := ctx.Value(turnKey{}).(*place)
	if mine != nil {
		mine.leave(false)
	}
	said := w.hubStands(ctx)
	if mine != nil && !mine.take(ctx) {
		return ctx, cloud.Refuse(http.StatusServiceUnavailable, "The server is busy. Ask again in a few seconds.")
	}
	return context.WithValue(ctx, hubKey{}, said), nil
}

func (w *web) hubTook(ctx context.Context) (ms float64, answers bool) {
	ctx, cancel := context.WithTimeout(ctx, hubAnswers)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, w.Hub+cloud.HealthPath, nil)
	if err != nil {
		return 0, false
	}
	r.Close = true
	began := time.Now()
	answer, err := toHub.Do(r)
	if err != nil {
		return 0, false
	}
	defer answer.Body.Close()
	var said cloud.Health
	err = json.NewDecoder(io.LimitReader(answer.Body, healthRead)).Decode(&said)
	return cloud.Milliseconds(time.Since(began)), err == nil && said.Name == cloud.HubName
}
