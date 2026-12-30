package pages

import (
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

type heading struct{ title, at string }

var headings = map[string]heading{
	"now":         {"Active", ""},
	"view":        {"Actions", atActions},
	"inbox":       {"", atInbox},
	"process":     {"Requests about the process", atProcess},
	"stories":     {"Stories", atStories},
	"epics":       {"Epics", atEpics},
	"performance": {"Performance", atPerformance},
	"workflows":   {"Workflows", atWorkflows},
	"tasks":       {"Tasks", atTasks},
	"machines":    {"Machines", atMachines},
	"agents":      {"Agents", atAgents},
	"status":      {"Status", atStatus},
	"members":     {"Members", atMembers},
	"slack":       {"Slack", atMembers},
	"github":      {"GitHub", atMembers},
	"own":         {"Your requests", ""},
}

type skeleton struct {
	underway
	Page  string
	Title string
	at    string
	known bool
}

func (s skeleton) here() string { return s.at }

func (s skeleton) Own() bool { return strings.HasPrefix(s.Page, "own") }

func (p page) unmade() bool {
	s, unmade := p.Content.(skeleton)
	return unmade && !s.known
}

func (h *Pages) reading(w http.ResponseWriter, r *http.Request, f Factory, factories []Factory, template string, far underway, mark string) ([]byte, string, error) {
	ctx, k := r.Context(), newKept(f.ID, f.Name)
	p := page{Layout: h.layout(r, f.Name), kept: k, Name: f.Name, Base: Address(f.ID), Mark: mark, access: h.source.Access(ctx, f.ID), query: r.URL.Query()}
	h.heads(r, &p.Layout, f, factories)
	p.Layout.Keep, p.Layout.Again, p.Ask, p.Silent = keptAs(w, r, template), again, p.Base+"changes?late=1", !p.Sees() || template == "github"
	l, ready := h.begin(ctx, f), false
	defer l.closes()
	if p.Sees() {
		var err error
		if ready, err = h.lives(ctx, l, false); err != nil {
			return nil, "", err
		}
	}
	if ready {
		k.applied, k.rows = l.applied, l
		p.menu, p.tags = l.bar().of(p.access.Cleared), l.tagged()[""]
		if l.broke != nil {
			return nil, "", l.broke
		}
	} else if p.Sees() {
		applied, found, err := h.source.Settings(ctx, f.ID)
		if err != nil {
			return nil, "", err
		}
		if found {
			if k.applied, err = engine.AppliedAt(applied); err != nil {
				return nil, "", err
			}
		}
		hosts, err := h.source.Hosts(ctx, f.ID)
		if err != nil {
			return nil, "", err
		}
		p.menu = k.outline(hosts)
		p.menu.Lanes = []lane{{Label: headings["view"].title, At: headings["view"].at}}
	}
	s := skeleton{underway: far, Page: template, known: ready}
	if of, known := headings[template]; known {
		s.Title, s.at = of.title, k.to(of.at)
	}
	switch template {
	case "inbox":
		s.Title = k.inbox().Label()
	case "stories":
		l := &list{query: p.query}
		if s.Title = l.Heading(); l.repository() != "" {
			s.at = k.to(inRepository(l.repository()))
		}
	}
	if s.Title != "" {
		p.Layout.Title = s.Title + " · " + f.Name
	}
	p.Content = s
	body, err := render("reading", p)
	return body, untimed(body, p.Mark), err
}
