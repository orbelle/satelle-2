package web

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

var channelID = regexp.MustCompile(`^[CG][A-Z0-9]{2,30}$`)

func (w *web) hears(out http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(out, r.Body, written))
	if errors.As(err, new(*http.MaxBytesError)) {
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "the event is larger than %d bytes", written)
	}
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the event cannot be read")
	}
	if !w.Slack.App.Signed(r.Header, body, time.Now()) {
		return cloud.Refuse(http.StatusUnauthorized, "this is not signed by Slack")
	}
	heard, err := slack.Read(body)
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the event is not JSON")
	}
	if heard.Challenge != "" {
		out.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(out, heard.Challenge)
		return nil
	}
	if heard.TS != "" {
		kept, err := w.Slack.Store.Take(r.Context(), heard.Team, store.SlackWord{Channel: heard.Channel, TS: heard.TS, Thread: heard.Thread, Person: heard.Person, Text: heard.Text})
		if err != nil {
			return err
		}
		if kept {
			w.Slack.Wake()
		}
	}
	out.WriteHeader(http.StatusOK)
	return nil
}

func stateFor(s *session, site, factory string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(factory)) + "." + derived(s.secret, site+" "+factory)
}

func (s session) began(site, state string) (factory string, ok bool) {
	of, _, _ := strings.Cut(state, ".")
	name, err := base64.RawURLEncoding.DecodeString(of)
	return string(name), err == nil && same(state, stateFor(&s, site, string(name)))
}

func (w *web) slackConnected(out http.ResponseWriter, r *http.Request, s session) error {
	q := r.URL.Query()
	factory, ok := s.began(cloud.Slack, q.Get("state"))
	if !ok {
		return cloud.Refuse(http.StatusBadRequest, "This was not started in this browser. Open the page Slack of the factory, and connect the workspace there.")
	}
	if !s.In(factory).May(staff.Manage) {
		return errNoPage
	}
	if q.Get("code") == "" {
		return cloud.Refuse(http.StatusBadRequest, "Slack did not let the app into the workspace, and nothing was changed.")
	}
	at, err := w.Slack.App.Exchange(r.Context(), q.Get("code"), w.Base+cloud.SlackConnectedPath)
	if err != nil {
		w.Log.Printf("a workspace was not connected: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusBadGateway, "Slack did not confirm the workspace. Connect it again.")
	}
	if err := w.Slack.Store.Connect(r.Context(), s.ID, factory, at.Team, at.Name, at.Bot, at.Key); err != nil {
		return err
	}
	w.Slack.Wake()
	http.Redirect(out, r, pages.SlackAt(factory), http.StatusSeeOther)
	return nil
}

func (o source) Slack(ctx context.Context, factory string) (cloud.SlackLink, error) {
	if o.slack == nil {
		return cloud.SlackLink{}, cloud.ErrNotFound
	}
	s := sessionOf(ctx)
	l, err := o.slack.Store.Link(ctx, s.ID, factory)
	l.Connect = o.slack.App.SignIn(o.base+cloud.SlackConnectedPath, stateFor(s, cloud.Slack, factory))
	return l, err
}

func (o source) ChangeSlack(ctx context.Context, factory string, c cloud.SlackChange) error {
	if o.slack == nil {
		return cloud.ErrNotFound
	}
	account := sessionOf(ctx).ID
	switch c.Do {
	case pages.DoListen:
		return o.listen(ctx, account, factory, c.Channel)
	case pages.DoLeave:
		return o.slack.Store.Leave(ctx, account, factory, c.Channel)
	case pages.DoDisconnect:
		return o.slack.Store.Disconnect(ctx, account, factory)
	}
	return cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked. Open the page again.")
}

func (o source) listen(ctx context.Context, account int64, factory, named string) error {
	id := strings.TrimSpace(named)
	if _, after, link := strings.Cut(id, "/archives/"); link {
		id = strings.FieldsFunc(after+"/", func(r rune) bool { return r == '/' || r == '?' || r == '#' })[0]
	}
	if !channelID.MatchString(id) {
		return cloud.Refuse(http.StatusConflict, "That is neither the link nor the ID of a channel. In Slack, open the menu of the channel, and copy its link.")
	}
	team, key, err := o.slack.Store.Key(ctx, account, factory)
	if errors.Is(err, store.ErrSlackKey) {
		return cloud.Refuse(http.StatusConflict, "The key of the workspace is not good any more. Connect the workspace again.")
	}
	if err != nil {
		return err
	}
	channel, err := o.slack.App.Channel(ctx, key, id)
	var refused slack.Refusal
	switch {
	case errors.As(err, &refused) && refused.Class == slack.GivesUp, err == nil && (channel.ID != id || !channel.Member):
		return cloud.Refuse(http.StatusConflict, "The app is not in that channel. Invite it there in Slack, and name the channel again.")
	case err == nil && channel.Archived:
		return cloud.Refuse(http.StatusConflict, "That channel is archived.")
	case refused.Class == slack.Stops:
		return cloud.Refuse(http.StatusConflict, "%s. Connect the workspace again.", refused)
	case err != nil:
		return cloud.Refuse(http.StatusBadGateway, "Slack does not answer now, so the channel could not be checked. Try it again in a minute.")
	}
	return o.slack.Store.Listen(ctx, account, factory, team, cloud.SlackChannel{ID: channel.ID, Name: channel.Name})
}
