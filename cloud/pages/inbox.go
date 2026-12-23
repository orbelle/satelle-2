package pages

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type requests struct {
	Label string
	Count int
	holds []*engine.Item
}

type wishes struct {
	at     string
	Ended  bool
	Hidden int
	Turn   string
	Groups []requests
	part
}

func (w wishes) here() string { return w.at }

func (k *kept) inbox() *engine.Inbox {
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		return set.Inbox
	}
	return nil
}

func (k *kept) request(it *engine.Item) bool {
	in := k.inbox()
	return in != nil && it.Workflow == in.Workflow && !it.IsTask()
}

func (k *kept) nowAt() string {
	if k.inbox() == nil {
		return ""
	}
	return atNow
}

func (k *kept) standing(it *engine.Item) engine.InboxStatus {
	for _, s := range k.inbox().Status {
		if slices.Contains(s.Steps, it.Step) {
			return s
		}
	}
	return engine.InboxStatus{Name: it.Step}
}

func (k *kept) unread() (n int) {
	for _, it := range k.state.Items {
		if k.request(it) && !it.Ended && k.standing(it).New {
			n++
		}
	}
	return n
}

func (k *kept) done(it *engine.Item) string {
	if len(it.Stories) == 0 {
		return none
	}
	var ends []string
	for _, s := range k.workflow(it).Steps {
		if s.Stories != nil {
			ends = append(ends, s.Stories.Done...)
		}
	}
	n := 0
	for _, id := range it.Stories {
		if of := k.state.Items[id]; of != nil && of.Ended && (len(ends) == 0 || slices.Contains(ends, of.Step)) {
			n++
		}
	}
	return fmt.Sprintf("%d of %d done", n, len(it.Stories))
}

func from(it *engine.Item) string {
	origin := it.Source(cloud.Means)
	return strings.TrimSpace(origin.Source + " " + origin.Name)
}

func inbox(k *kept, r *http.Request) (string, any, bool) {
	q, at := r.URL.Query(), url.Values{}
	w := wishes{at: k.to(""), Ended: q.Get("ended") != "", Turn: "?ended=1"}
	if w.Ended {
		w.Turn = "?"
		at.Set("ended", "1")
	}
	var groups []requests
	for _, s := range k.inbox().Status {
		groups = append(groups, requests{Label: s.Name})
	}
	for _, id := range slices.Backward(k.state.Order) {
		it := k.state.Items[id]
		if !k.request(it) {
			continue
		}
		if it.Ended && !w.Ended {
			w.Hidden++
			continue
		}
		name := k.standing(it).Name
		i := slices.IndexFunc(groups, func(g requests) bool { return g.Label == name })
		if i < 0 {
			i = len(groups)
			groups = append(groups, requests{Label: name})
		}
		groups[i].holds = append(groups[i].holds, it)
	}
	var all []*engine.Item
	for _, g := range groups {
		all = append(all, g.holds...)
	}
	at.Set("page", q.Get("page"))
	key := cmp.Or(q.Get("open"), q.Get("shut"))
	if i := slices.IndexFunc(all, func(it *engine.Item) bool { return it.ID == key }); i >= 0 {
		at.Set("page", fmt.Sprint(i/rows+1))
	}
	shown, part := cut(all, rows, at, "page")
	w.part = part
	for _, g := range groups {
		g.Count = len(g.holds)
		g.holds = slices.DeleteFunc(g.holds, func(it *engine.Item) bool { return !slices.Contains(shown, it) })
		if len(g.holds) != 0 {
			w.Groups = append(w.Groups, g)
		}
	}
	return "Inbox", w, true
}

func (p page) Requests(g requests) table {
	t := p.table("inbox", "")
	t.Name = g.Label
	t.lists([]string{"", "ID", "Status", "Source", "Title", "Stories", "Age"})
	for _, it := range g.holds {
		r := p.row(it.ID, "")
		r.Key = "s-" + it.ID
		title, _ := shorten(cmp.Or(it.Title, it.ID), longest)
		status := badge(p.stands(it), g.Label)
		status.Class = "stage"
		e, listed := p.kept.placed[it.ID]
		if !listed {
			e = placed{it: it, view: "Ended"}
		}
		done := p.kept.done(it)
		r.Cells = []cell{e.dot(), {Class: "id", Href: p.Story(it.ID), Text: it.ID}, status, {Class: "who", Text: it.Source(cloud.Means).Source},
			{Class: "says", Turn: title}, {Class: "category", Text: done}, {Class: "updated", Ago: it.Raised.At}}
		if r.Open {
			r.Fields = p.wished(it, done)
			r.Leads = point{Href: p.Story(it.ID), Text: "Open the request"}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) wished(it *engine.Item, done string) []field {
	fields := []field{
		{Label: "ID", Class: "narrow", Text: it.ID},
		{Label: "Source", Class: "narrow", Text: it.Source(cloud.Means).Source},
		{Label: "Progress", Class: "narrow", Text: done},
		{Label: "Request", Class: "text", Text: cmp.Or(it.Text, it.Title)},
		{Label: "Asked by", Text: it.Raised.By + " through " + p.Means(it.Raised) + ", ", At: it.Raised.At},
		{Label: "From", Text: from(it)},
	}
	stories := field{Label: "Stories"}
	for _, l := range p.state.Linked(it.Stories) {
		note := l.Step
		if at := p.state.Items[l.ID].Repository; at != "" {
			note += ", " + at
		}
		stories.List = append(stories.List, point{Href: p.Story(l.ID), Text: p.Title(l.ID), Note: note})
	}
	if len(stories.List) != 0 {
		fields = append(fields, stories)
	}
	return fields
}
