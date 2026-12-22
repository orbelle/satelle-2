package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type sessionKey struct{}

func sessionOf(ctx context.Context) *session {
	s, _ := ctx.Value(sessionKey{}).(*session)
	return s
}

type source struct{ reader cloud.Reader }

func (o source) Factories(ctx context.Context) ([]pages.Factory, error) {
	account := sessionOf(ctx).ID
	held, err := o.reader.Factories(ctx, account)
	var list []pages.Factory
	for _, f := range held {
		list = append(list, pages.Factory{ID: f.Name, Name: f.Name, Owner: strconv.FormatInt(account, 10)})
	}
	return list, err
}

func (o source) Events(ctx context.Context, factory string, after uint64) ([]ledger.Event, error) {
	return o.reader.Events(ctx, sessionOf(ctx).ID, factory, after)
}

func (o source) Hosts(ctx context.Context, factory string) ([]cloud.Host, error) {
	return o.reader.Hosts(ctx, sessionOf(ctx).ID, factory)
}

func (w *web) factory() func(http.ResponseWriter, *http.Request, session) error {
	show := pages.New(source{w.reader}, pages.Site{
		Layout: func(r *http.Request) assets.Layout { return w.layout(sessionOf(r.Context())) },
		Fault: func(out http.ResponseWriter, r *http.Request, err error) {
			w.Handle(func(http.ResponseWriter, *http.Request) error {
				if errors.Is(err, pages.ErrNotFound) {
					return errNoPage
				}
				return err
			}, w.fault).ServeHTTP(out, r)
		},
	})
	return func(out http.ResponseWriter, r *http.Request, s session) error {
		w.strict(out)
		show.ServeHTTP(out, r.WithContext(context.WithValue(r.Context(), sessionKey{}, &s)))
		return nil
	}
}
