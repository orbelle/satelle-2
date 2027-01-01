package pages

import (
	"cmp"
	"net/http"
	"net/url"
	"strings"

	"github.com/orbelle/satelle/v2/cloud/store"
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
	Named bool
	Whole string
	at    string
}

func (s skeleton) here() string { return s.at }

func (s skeleton) Own() bool { return strings.HasPrefix(s.Page, "own") }

func (p page) unmade() bool {
	_, unmade := p.Content.(skeleton)
	return unmade
}

func (k *kept) entitled(template string, query url.Values) (title, at string) {
	of, known := headings[template]
	if !known {
		return "", ""
	}
	title, at = of.title, k.to(of.at)
	switch template {
	case "inbox":
		title = k.inbox().Label()
	case "stories":
		l := &list{query: query}
		if title = l.Heading(); l.repository() != "" {
			at = k.to(inRepository(l.repository()))
		}
	}
	return title, at
}

func (h *Pages) reading(w http.ResponseWriter, r *http.Request, f Factory, factories []Factory, template string, far underway, mark string, shell *store.Shell) ([]byte, string, error) {
	ctx, k := r.Context(), newKept(f.ID, f.Name)
	p := page{Layout: h.layout(r, f.Name), kept: k, Name: f.Name, Base: Address(f.ID), Mark: mark, access: h.source.Access(ctx, f.ID), query: r.URL.Query()}
	h.heads(r, &p.Layout, f, factories)
	p.Layout.Keep, p.Layout.Again, p.Ask, p.Silent = keptAs(w, r, template), again, p.Base+"changes?late=1", !p.Sees() || template == "github"
	if shell != nil {
		p.Ask, p.Layout.Again = p.Base+"changes", "0; url="+wholeOf(r)
		k.applied = engine.Applied{Current: shell.Version, Sets: map[string]*engine.Set{shell.Version: shell.Set}}
		p.menu = k.outline(nil)
		for count, is := range map[*int]bool{&p.menu.Machines: shell.Machines, &p.menu.Agents: shell.Agents, &p.menu.Process: shell.Process} {
			if is {
				*count = 1
			}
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
	}
	p.menu.Lanes = []lane{{Label: headings["view"].title, At: headings["view"].at}}
	s := skeleton{underway: far, Page: template}
	s.Title, s.at = k.entitled(template, p.query)
	if shell != nil {
		if s.Whole = wholeOf(r); template == "story" {
			s.Title, s.Named = cmp.Or(*shell.Item, r.PathValue("item")), true
		}
	}
	if s.Title != "" {
		p.Layout.Title = s.Title + " · " + f.Name
	}
	p.Content = s
	body, err := render("reading", p)
	return body, untimed(body, p.Mark), err
}
