package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type sessionKey struct{}

func sessionOf(ctx context.Context) *session {
	s, _ := ctx.Value(sessionKey{}).(*session)
	return s
}

type source struct {
	reader cloud.Reader
	store  *store.Server
	base   string
	report *service.Report
	mail   bool
	slack  *slack.Carrier
	github *github.App
	log    *log.Logger
}

func (o source) Factories(ctx context.Context) ([]pages.Factory, error) {
	account := sessionOf(ctx).ID
	held, err := o.reader.Factories(ctx, account)
	var list []pages.Factory
	for _, f := range held {
		list = append(list, pages.Factory{ID: f.Name, Name: f.Name, Owner: strconv.FormatInt(f.Maker, 10)})
	}
	return list, err
}

func (o source) Events(ctx context.Context, factory string, after uint64, each func(ledger.Event) error) error {
	return o.reader.Follow(ctx, sessionOf(ctx).ID, factory, after, each)
}

func (o source) Ledger(ctx context.Context, factory string, span ledger.Span, most int, each func(ledger.Event) bool) error {
	return o.store.Ledger(ctx, sessionOf(ctx).ID, factory, span, most, each)
}

func (o source) Hosts(ctx context.Context, factory string) ([]cloud.Host, error) {
	return o.reader.Hosts(ctx, sessionOf(ctx).ID, factory)
}

func (o source) Look(ctx context.Context, factory string) func(context.Context) (pages.Seen, error) {
	account := sessionOf(ctx).ID
	return func(ctx context.Context) (seen pages.Seen, err error) {
		err = o.report.Task(ctx, service.KindPage, "look", func(ctx context.Context) error {
			head, err := o.reader.Head(ctx, account, factory)
			if err != nil {
				return err
			}
			seen.Head = head.Sequence
			seen.Hosts, err = o.reader.Hosts(ctx, account, factory)
			return err
		})
		return seen, err
	}
}

func (o source) Issues(ctx context.Context, factory string) []cloud.Issue {
	return sessionOf(ctx).In(factory).Issues
}

func (o source) Issue(ctx context.Context, factory, id string) (cloud.Issue, error) {
	return o.store.Issue(ctx, sessionOf(ctx).ID, factory, id)
}

func (o source) Ended(ctx context.Context, factory string, skip, most int) ([]cloud.Issue, error) {
	return o.store.Ended(ctx, sessionOf(ctx).ID, factory, skip, most)
}

func (o source) Clear(ctx context.Context, factory, id string, level int) error {
	return o.store.Clear(ctx, sessionOf(ctx).ID, factory, id, level)
}

func (o source) Remove(ctx context.Context, factory string, host int64) error {
	return o.store.Remove(ctx, sessionOf(ctx).ID, factory, host)
}

func (o source) Noting(ctx context.Context, factory string) ([]cloud.Issue, int64, error) {
	return o.store.Noting(ctx, sessionOf(ctx).ID, factory)
}

func (o source) Note(ctx context.Context, factory string, turn int64, begun, changed, ended []cloud.Issue) (bool, error) {
	return o.store.Note(ctx, sessionOf(ctx).ID, factory, turn, begun, changed, ended)
}

func (o source) Watched(ctx context.Context, each func(ctx context.Context, factory string)) error {
	return o.report.Task(ctx, service.KindPage, "settle", func(ctx context.Context) error {
		all, err := o.store.Watched(ctx)
		for _, account := range all {
			for _, a := range account.Access {
				each(context.WithValue(ctx, sessionKey{}, &session{Account: account}), a.Factory)
			}
		}
		return err
	})
}

func (o source) LookAll(ctx context.Context) func(context.Context) (pages.Seen, error) {
	person := sessionOf(ctx)
	return func(ctx context.Context) (seen pages.Seen, err error) {
		err = o.report.Task(ctx, service.KindPage, "look", func(ctx context.Context) (err error) {
			seen.Factories, err = o.Factories(context.WithValue(ctx, sessionKey{}, person))
			return err
		})
		return seen, err
	}
}

func (o source) Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error) {
	return o.reader.Acts(ctx, sessionOf(ctx).ID, factory, about...)
}

func (o source) Send(ctx context.Context, factory string, a cloud.Act) error {
	return o.store.Send(ctx, sessionOf(ctx).as(factory), factory, a)
}

func (o source) TakeBack(ctx context.Context, factory, act string) error {
	return o.store.TakeBack(ctx, sessionOf(ctx).as(factory), factory, act)
}

func (o source) Who(ctx context.Context, factory string) (client, person string) {
	s := sessionOf(ctx)
	return s.maker(factory), s.as(factory).Principal
}

func (o source) Account(ctx context.Context) string {
	return strconv.FormatInt(sessionOf(ctx).ID, 10)
}

func (o source) Access(ctx context.Context, factory string) pages.Access {
	a := sessionOf(ctx).In(factory)
	return pages.Access{Name: a.Name, Rights: a.Rights, Members: a.Members, Out: a.Out}
}

func (o source) SendFor(ctx context.Context, factory string, a cloud.Act, proposed bool) error {
	s := sessionOf(ctx)
	return o.mayChange(s, factory, o.store.SendFor(ctx, s.client.ID, s.as(factory), s.maker(factory), factory, a, proposed))
}

func (o source) TakeBackFor(ctx context.Context, factory, act string) error {
	s := sessionOf(ctx)
	return o.mayChange(s, factory, o.store.TakeBackFor(ctx, s.client.ID, s.as(factory), s.maker(factory), factory, act))
}

func (o source) Post(ctx context.Context, head uint64, place func([]cloud.Act, bool) (cloud.Act, error)) (string, time.Duration, error) {
	return o.store.Post(ctx, sessionOf(ctx).service, head, place)
}

func (o source) Posts(ctx context.Context, request string) ([]cloud.Act, error) {
	return o.store.Posts(ctx, sessionOf(ctx).service, request)
}

func (o source) mayChange(s *session, factory string, err error) error {
	if errors.Is(err, store.ErrNoChange) {
		return cloud.Refuse(http.StatusForbidden, "%s has not let this client change %s, and nothing was sent. They give or refuse that access at %s", s.as(factory).Principal, factory, o.base+changeAt(s.client.ID, factory))
	}
	return err
}

func (w *web) newPages() *pages.Pages {
	return pages.New(source{w.reader, w.store, w.Base, w.Report, w.Mail != nil, w.Slack, w.GitHub, w.Log}, pages.Site{
		Base:   w.Base,
		Layout: func(r *http.Request) assets.Layout { return w.layout(sessionOf(r.Context()), r.URL.Path) },
		Fault: func(out http.ResponseWriter, r *http.Request, err error) {
			w.Handle(func(http.ResponseWriter, *http.Request) error {
				if errors.Is(err, pages.ErrNotFound) {
					return errNoPage
				}
				return err
			}, w.fault).ServeHTTP(out, r)
		},
	}, w.Kept)
}

func (w *web) factory(out http.ResponseWriter, r *http.Request, s session) error {
	w.strict(out)
	name, at, in := strings.Cut(strings.TrimPrefix(r.URL.Path, pages.Root), "/")
	if in && at != "changes" && r.Header.Get(pages.Refreshes) == "" {
		w.visit(r.Context(), service.KindPage, &s, name)
	}
	asked := r.WithContext(context.WithValue(r.Context(), sessionKey{}, &s))
	w.pages.ServeHTTP(out, asked)
	r.Pattern = asked.Pattern
	return nil
}
