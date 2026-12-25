package pages

import (
	"net/http"
	"slices"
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
		key := kindChannel + "-" + on.ID
		t.Rows = append(t.Rows, p.row(key, viewAt(atSlack, key), "#"+on.Name))
	}
	return t
}

func (p page) showChannel(v *item, t thing) bool {
	c := t.list.(slackPage)
	i := slices.IndexFunc(c.Channels, func(on cloud.SlackChannel) bool { return on.ID == t.name })
	if i < 0 {
		return false
	}
	on := c.Channels[i]
	v.Title = "#" + on.Name
	v.Deeds = []deed{{Action: c.At, Token: p.Account.Form, Fields: []chip{{Name: "channel", Value: on.ID}, {Name: "do", Value: DoLeave}}, Button: "Stop listening", Label: "Stop listening in " + on.Name,
		Follows: "What is written there from then on raises no request. Name the channel again to go back to it."}}
	return true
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
	h.lists(w, r, "slack", "Slack", atSlack, slackPage{link, SlackAt(factory), Address(factory) + atMembers})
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

func (h *Pages) lists(w http.ResponseWriter, r *http.Request, template, title, at string, content any) {
	if key := r.PathValue("key"); key != "" {
		t, found := thingAt(at, key, content)
		if !found {
			h.site.Fault(w, r, ErrNotFound)
			return
		}
		template, title, content = "item", t.title, t
	}
	h.shows(w, r, template, title, content)
}

func (h *Pages) shows(w http.ResponseWriter, r *http.Request, template, title string, content any) {
	if h.source.Access(r.Context(), r.PathValue("factory")).May(engine.RightSee) {
		h.page(template, func(*kept, *http.Request) (string, any, bool) { return title, content, true })(w, r)
		return
	}
	h.own(template, engine.RightManage, func(o *owned, r *http.Request, _ *kept, _ string) (string, error) {
		o.Content, o.now = content, time.Now()
		o.comes(r)
		if t, ok := content.(thing); ok {
			o.Item = o.shown(t)
			title = o.Item.Title
		}
		return title, o.opened()
	})(w, r)
}
