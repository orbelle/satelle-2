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

const described = "docs/SUBSTRATE.md"

var noInbox = &engine.Inbox{}

type requests struct {
	Label string
	Count int
	holds []*engine.Item
}

type wishes struct {
	Label  string
	at     string
	None   bool
	Ended  bool
	Hidden int
	Turn   string
	Groups []requests
	part
}

func (w wishes) here() string { return w.at }

func (w wishes) Described() string { return described }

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
	return strings.Join(strings.Fields(origin.Source+" "+origin.Name+" "+origin.Link), " ")
}

func (k *kept) class(it *engine.Item) string {
	in := k.applied.Inbox()
	if in == nil || in.Class == "" {
		return ""
	}
	for _, e := range slices.Backward(k.log[it.ID]) {
		if e.Subject != it.ID || e.Operation != engine.OpFinished || e.Station != in.Class {
			continue
		}
		s := read(e)
		if s.Gate == "" && (s.Verdict == string(engine.Passed) || s.Verdict == string(engine.Failed)) {
			first, _, _ := strings.Cut(strings.TrimSpace(s.Reason), "\n")
			return strings.TrimSpace(first)
		}
	}
	return ""
}

func inbox(k *kept, r *http.Request) (string, any, bool) {
	in := k.applied.Inbox()
	if in == nil {
		w := wishes{Label: noInbox.Label(), at: k.to(atInbox), None: true}
		return w.Label, w, true
	}
	q, at := r.URL.Query(), url.Values{}
	w := wishes{Label: in.Label(), at: k.to(atInbox), Ended: q.Get("ended") != "", Turn: "?ended=1"}
	if w.Ended {
		w.Turn = "?"
		at.Set("ended", "1")
	}
	var groups []requests
	for _, s := range in.Status {
		groups = append(groups, requests{Label: s.Name})
	}
	for _, id := range slices.Backward(k.state.Order) {
		it := k.state.Items[id]
		if !in.Holds(it) {
			continue
		}
		if it.Ended && !w.Ended {
			w.Hidden++
			continue
		}
		name := in.Standing(it).Name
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
	if i := pointed(q, all, func(it *engine.Item) string { return it.ID }); i >= 0 {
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
	return w.Label, w, true
}

func (p page) Requests(g requests) table {
	t := p.table("inbox", "")
	t.Name = g.Label
	t.lists([]string{"ID", "Status", "Who", "Source", "Title", "Stories", "Age"})
	t.Class += " wished"
	for _, it := range g.holds {
		r := p.row(it.ID, "")
		r.Key = "s-" + it.ID
		status := badge("", g.Label)
		status.Class, status.Label = "stage", "status"
		e, listed := p.kept.placed[it.ID]
		if !listed {
			e = placed{it: it}
		}
		done := p.kept.done(it)
		r.Cells = []cell{{Class: "id", ID: it.ID}, status, {Class: "who", Names: p.awaited(e), Label: "who"}, {Class: "source", Text: it.Source(cloud.Means).Source},
			{Class: "says", Turn: cmp.Or(it.Title, it.ID)}, {Class: "category", Text: done}, {Class: "updated", Ago: it.Raised.At}}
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
		{Label: "ID", Class: "narrow", Copy: it.ID},
		{Label: "Source", Class: "narrow", Text: it.Source(cloud.Means).Source},
		{Label: "Progress", Class: "narrow", Text: done},
	}
	if class := p.kept.class(it); class != "" {
		fields = append(fields, field{Label: "Class", Text: class})
	}
	fields = append(fields,
		field{Label: "Request", Class: "text", Text: cmp.Or(it.Text, it.Title)},
		field{Label: "Asked by", Text: it.Raised.By + " " + p.through(it) + ", ", At: it.Raised.At},
		field{Label: "From", Text: from(it)},
	)
	fields = append(fields, p.Alerted(it)...)
	if it.Process {
		fields = append(fields, field{Label: "The process", Text: engine.Became(p.state, it)})
	}
	stories := field{Label: "Stories"}
	for _, l := range p.state.Linked(it.Stories) {
		of := p.state.Items[l.ID]
		labels := []chip{p.stopped(of, p.linked(of, ofStep, l.Step))}
		if of.Repository != "" {
			labels = append(labels, p.linked(of, ofRepository, of.Repository))
		}
		stories.List = append(stories.List, point{Href: p.Story(l.ID), Text: p.Title(l.ID), Chips: labels})
	}
	if len(stories.List) != 0 {
		fields = append(fields, stories)
	}
	return append(fields, p.Handed(it)...)
}
