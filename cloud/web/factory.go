package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/query"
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
	mail   *post.Office
	slack  *slack.Carrier
	github *github.App
	log    cloud.Log
	web    *web
}

func (o source) Factories(ctx context.Context) ([]pages.Factory, error) {
	return listed(sessionOf(ctx).Factories()), nil
}

func listed(held []cloud.Factory) (list []pages.Factory) {
	for _, f := range held {
		list = append(list, pages.Factory{ID: f.Name, Name: f.Name, Owner: strconv.FormatInt(f.Maker, 10)})
	}
	return list
}

func (o source) Live(ctx context.Context, factory string, dated bool, shown string) (*store.Live, error) {
	return o.store.Live(ctx, sessionOf(ctx).In(factory), dated, shown)
}

func (o source) Asked(ctx context.Context, factory string, q *query.Question, own *string) (*store.Live, error) {
	return o.store.Asked(ctx, sessionOf(ctx).In(factory), q, own)
}

func (source) Sent(l *store.Live, about ...string) ([]cloud.Act, error) { return l.Sent(about...) }

func (source) DetachedIn(l *store.Live) []cloud.Detached { return l.Detached() }

func (source) Shell(ctx context.Context, factory, _ string) *store.Shell {
	if shell := sessionOf(ctx).shell; shell != nil && shell.Factory == factory {
		return shell
	}
	return nil
}

func (source) HostsIn(l *store.Live) ([]cloud.Host, error) { return l.Hosts() }

func (o source) Stamps(ctx context.Context) ([]store.Stamp, error) {
	return o.store.Stamps(ctx, sessionOf(ctx).ID)
}

func (o source) Settings(ctx context.Context, factory string) (ledger.Event, bool, error) {
	return o.store.Settings(ctx, sessionOf(ctx).ID, factory)
}

func (o source) Hosts(ctx context.Context, factory string) ([]cloud.Host, error) {
	return o.reader.Hosts(ctx, sessionOf(ctx).ID, factory)
}

func (o source) Look(ctx context.Context, factory string) func(context.Context, ...string) (pages.Seen, error) {
	person := sessionOf(ctx)
	return func(ctx context.Context, sections ...string) (seen pages.Seen, err error) {
		err = o.report.Task(ctx, service.KindPage, "look", func(ctx context.Context) (err error) {
			seen.Head, seen.Reached, seen.Versions, seen.Hosts, err = o.store.Look(ctx, person.ID, person.In(factory), sections...)
			return err
		})
		return seen, err
	}
}

func (o source) Issue(ctx context.Context, factory, id string) (cloud.Issue, error) {
	return o.store.Issue(ctx, sessionOf(ctx).ID, factory, id)
}

func (o source) Clear(ctx context.Context, factory string, event uint64) error {
	return o.store.Clear(ctx, sessionOf(ctx).ID, factory, event)
}

func (o source) Remove(ctx context.Context, factory string, host int64) error {
	return o.store.Remove(ctx, sessionOf(ctx).ID, factory, host)
}

func (o source) LookAll(ctx context.Context) func(context.Context, ...string) (pages.Seen, error) {
	person := sessionOf(ctx)
	return func(ctx context.Context, _ ...string) (seen pages.Seen, err error) {
		err = o.report.Task(ctx, service.KindPage, "look", func(ctx context.Context) (err error) {
			held, err := o.reader.Factories(ctx, person.ID)
			if err != nil {
				return err
			}
			seen.Factories = listed(held)
			seen.Stamps, err = o.store.Stamps(ctx, person.ID)
			return err
		})
		return seen, err
	}
}

func (o source) Acts(ctx context.Context, factory string, about ...string) ([]cloud.Act, error) {
	return o.reader.Acts(ctx, sessionOf(ctx).ID, factory, about...)
}

func (o source) Send(ctx context.Context, factory string, a cloud.Act) error {
	s := sessionOf(ctx)
	return o.store.SendKept(ctx, s.as(factory), factory, a, s.since)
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
	return pages.Access{Name: a.Name, Rights: a.Rights, Members: a.Members, Out: a.Out, Cleared: a.Cleared}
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
	return pages.New(source{w.reader, w.store, w.Base, w.Report, w.Mail, w.Slack, w.GitHub, w.Log, w}, pages.Site{
		Base:   w.Base,
		Files:  w.Contents != nil,
		Layout: func(r *http.Request) assets.Layout { return w.layout(sessionOf(r.Context()), r.URL.Path) },
		Fault: func(out http.ResponseWriter, r *http.Request, err error) {
			w.Handle(func(http.ResponseWriter, *http.Request) error {
				if errors.Is(err, pages.ErrNotFound) {
					return errNoPage
				}
				return err
			}, w.fault).ServeHTTP(out, r)
		},
	})
}

func visits(r *http.Request) (factory string) {
	path, of := strings.CutPrefix(r.URL.Path, pages.Root)
	if name, at, in := strings.Cut(path, "/"); of && in && at != "changes" && r.Header.Get(pages.Refreshes) == "" && r.Header.Get(pages.Sections) == "" && !r.URL.Query().Has(pages.Whole) {
		factory = name
	}
	return factory
}

func (w *web) opens(r *http.Request) (item string, in bool) {
	if visits(r) == "" || !w.pages.ComesFirst(r) {
		return "", false
	}
	_, at, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, pages.Root), "/")
	item, _ = strings.CutPrefix(at, "stories/")
	return item, true
}

func (w *web) factory(out http.ResponseWriter, r *http.Request, s session) error {
	w.strict(out)
	if visits(r) != "" && s.reader {
		w.visit(r.Context(), service.KindPage, &s, visits(r))
	}
	asked := r.WithContext(context.WithValue(r.Context(), sessionKey{}, &s))
	w.pages.ServeHTTP(out, asked)
	r.Pattern = asked.Pattern
	return nil
}
