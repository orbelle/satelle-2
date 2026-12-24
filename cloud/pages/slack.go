package pages

import (
	"net/http"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	DoListen     = "listen"
	DoLeave      = "leave"
	DoDisconnect = "disconnect"

	atSlack = "slack"
)

type slackPage struct {
	cloud.SlackLink
	At      string
	Members string
}

func (c slackPage) here() string { return c.Members }

func (p page) Channels() table {
	c := p.Content.(slackPage)
	t := p.table("channels", "It listens in no channel yet.", "Channel")
	t.Class = "channels"
	for _, on := range c.Channels {
		r := p.row("channel-"+on.ID, "#"+on.Name)
		if r.Open {
			r.Deeds = []deed{{Action: c.At, Token: p.Account.Form, Fields: []chip{{Name: "channel", Value: on.ID}, {Name: "do", Value: DoLeave}}, Button: "Stop listening", Label: "Stop listening in " + on.Name,
				Follows: "What is written there from then on raises no request. Name the channel again to go back to it."}}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func SlackAt(factory string) string { return Address(factory) + atSlack }

func (c people) SlackPage() string {
	if !c.Slack {
		return ""
	}
	return c.At[:len(c.At)-len(atMembers)] + atSlack
}

func (h *Pages) slack(w http.ResponseWriter, r *http.Request) error {
	factory := r.PathValue("factory")
	link, err := h.source.Slack(r.Context(), factory)
	if err != nil {
		return err
	}
	c := slackPage{link, SlackAt(factory), Address(factory) + atMembers}
	h.shows(w, r, "slack", "Slack", c)
	return nil
}

func (h *Pages) changeSlack(w http.ResponseWriter, r *http.Request) error {
	factory := r.PathValue("factory")
	if err := h.source.ChangeSlack(r.Context(), factory, cloud.SlackChange{Do: r.PostFormValue("do"), Channel: r.PostFormValue("channel")}); err != nil {
		return err
	}
	http.Redirect(w, r, SlackAt(factory), http.StatusSeeOther)
	return nil
}

func (h *Pages) shows(w http.ResponseWriter, r *http.Request, template, title string, content any) {
	if h.source.Access(r.Context(), r.PathValue("factory")).May(engine.RightSee) {
		h.page(template, func(*kept, *http.Request) (string, any, bool) { return title, content, true })(w, r)
		return
	}
	h.own(template, engine.RightManage, func(o *owned, r *http.Request, _ *kept, _ string) (string, error) {
		o.Content, o.query, o.now = content, r.URL.Query(), time.Now()
		return title, nil
	})(w, r)
}
