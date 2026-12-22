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
	s := sessionOf(ctx)
	held, err := o.reader.Factories(ctx, s.ID)
	var list []pages.Factory
	for _, f := range held {
		list = append(list, pages.Factory{ID: f.Name, Name: f.Name, Owner: strconv.FormatInt(s.ID, 10), Principal: s.Principal})
	}
	return list, err
}

func (o source) Events(ctx context.Context, factory string, after uint64, each func(ledger.Event) error) error {
	return o.reader.Follow(ctx, sessionOf(ctx).ID, factory, after, each)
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
	}, w.Kept)
	return func(out http.ResponseWriter, r *http.Request, s session) error {
		w.strict(out)
		asked := r.WithContext(context.WithValue(r.Context(), sessionKey{}, &s))
		show.ServeHTTP(out, asked)
		r.Pattern = asked.Pattern
		return nil
	}
}
