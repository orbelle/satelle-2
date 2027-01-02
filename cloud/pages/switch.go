package pages

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/web/assets"
)

const atMail = "mail"

var (
	places  = []string{atActions, atInbox, atProcess, atStories, atEpics, atPerformance, atWorkflows, atTasks, atMachines, atAgents, atSessions, atStatus, atMembers, atSlack, atGitHub, atMail}
	perhaps = map[string]build{atInbox: inbox, atProcess: process, atEpics: aims}
)

func placeOf(r *http.Request) string {
	_, at, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, Root), "/")
	if !slices.Contains(places, at) || at == atStories && filters(r.URL.Query()) {
		return ""
	}
	return at
}

func filters(q url.Values) bool {
	for name, values := range q {
		if !slices.Contains([]string{atItem, "page"}, name) && strings.Join(values, "") != "" {
			return true
		}
	}
	return false
}

func (h *Pages) heads(r *http.Request, l *assets.Layout, f Factory, list []Factory) {
	l.Factory = assets.Link{Href: Address(f.ID), Label: f.Name}
	if len(list) > 1 {
		l.Switch = h.choices(r.Context(), f.ID, placeOf(r), list)
	}
}

func (h *Pages) Name(r *http.Request, l *assets.Layout) error {
	f, list, err := h.locate(r.Context(), r.PathValue("factory"), anyRight)
	if err == nil {
		h.heads(r, l, f, list)
	}
	return err
}

func (h *Pages) choices(ctx context.Context, of, at string, list []Factory) *assets.Switch {
	s := &assets.Switch{Ask: Root + "switch?" + url.Values{"of": {of}, "at": {at}}.Encode(), All: Root}
	for _, f := range list {
		c := assets.Choice{Name: f.Name, Href: h.source.Access(ctx, f.ID).opens(f), Here: f.ID == of}
		if c.Href != "" && !c.Here && at != "" {
			c.Href = Address(f.ID) + "to/" + at
		}
		s.Choices = append(s.Choices, c)
	}
	return s
}

func (h *Pages) switching(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	list, err := h.source.Factories(r.Context())
	if err != nil {
		h.site.Fault(w, r, errUnlisted)
		return
	}
	numbers, err := h.numbers(r.Context())
	if err != nil {
		h.site.Fault(w, r, errUnlisted)
		return
	}
	of, at := r.URL.Query().Get("of"), r.URL.Query().Get("at")
	if !slices.Contains(places, at) {
		at = ""
	}
	s, now := h.choices(r.Context(), of, at, list), time.Now()
	for i, f := range list {
		if t := h.tile(r.Context(), f, numbers, now); !t.Bare {
			s.Choices[i].Stand = &assets.Stand{Fault: t.Fault, Reading: t.Reading, Active: t.Serving != 0, Waits: t.Waits}
		}
	}
	body, err := render("switch", s)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(body)
}

func (h *Pages) toPage(w http.ResponseWriter, r *http.Request) {
	f, err := h.find(r.Context(), r.PathValue("factory"), anyRight)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	to := h.source.Access(r.Context(), f.ID).opens(f)
	if to == "" {
		h.site.Fault(w, r, ErrNotFound)
		return
	}
	if at := r.PathValue("page"); h.has(r, f, at) {
		to = Address(f.ID) + at
	}
	http.Redirect(w, r, to, http.StatusFound)
}

func (h *Pages) has(r *http.Request, f Factory, at string) bool {
	access := h.source.Access(r.Context(), f.ID)
	switch at {
	case atMembers, atMail:
		return access.May(engine.RightManage)
	case atSlack:
		if !access.May(engine.RightManage) {
			return false
		}
		_, err := h.source.Slack(r.Context(), f.ID)
		return err == nil
	case atGitHub:
		if !access.May(engine.RightManage) {
			return false
		}
		c, err := h.source.Crew(r.Context(), f.ID)
		return err == nil && c.GitHub
	}
	if !access.May(engine.RightSee) || !slices.Contains(places, at) {
		return false
	}
	build, found := perhaps[at], true
	if build == nil {
		return true
	}
	_, err := h.of(r.Context(), f, true, func(_ Factory, k *kept) (Answer, error) {
		_, _, found = build(k, r)
		return Answer{}, nil
	})
	return err == nil && found
}
