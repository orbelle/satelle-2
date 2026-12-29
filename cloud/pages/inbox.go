package pages

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const described = "docs/SUBSTRATE.md"

var noInbox = &engine.Inbox{}

func (k *kept) inbox() *engine.Inbox { return cmp.Or(k.applied.Inbox(), noInbox) }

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
	whole  asksIn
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
		if of := k.small(id); of != nil && of.Ended && (len(ends) == 0 || slices.Contains(ends, of.Step)) {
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
	first, _, _ := strings.Cut(strings.TrimSpace(read(k.event(it.ID, k.side(it.ID).facts.classes[in.Class])).Reason), "\n")
	return strings.TrimSpace(first)
}

type asksIn struct {
	k             *kept
	flow          string
	names         []string
	counts        []int
	steps         []string
	ranks         []int
	ended         bool
	count, hidden int
}

func (k *kept) asksIn(in *engine.Inbox, ended bool) asksIn {
	a := asksIn{k: k, flow: in.Workflow, ended: ended}
	for _, s := range in.Status {
		a.names = append(a.names, s.Name)
	}
	known := len(a.names)
	a.counts = make([]int, known)
	all, err := k.stock.Standing(in.Workflow)
	k.fails(err)
	slices.SortFunc(all, func(a, b store.StateStep) int { return cmp.Compare(b.Last, a.Last) })
	for _, s := range all {
		if s.Ended && !ended {
			a.hidden += s.Count
			continue
		}
		name := in.Standing(&engine.Item{Step: s.Stands}).Name
		i := slices.Index(a.names, name)
		if i < 0 {
			i = len(a.names)
			a.names, a.counts = append(a.names, name), append(a.counts, 0)
		}
		a.counts[i] += s.Count
		a.count += s.Count
		if !slices.Contains(a.steps, s.Stands) {
			a.steps, a.ranks = append(a.steps, s.Stands), append(a.ranks, i)
		}
	}
	return a
}

func (a asksIn) ids(from, most int) []string {
	ids, err := a.k.stock.Requests(a.flow, a.steps, a.ranks, a.ended, from, most)
	a.k.fails(err)
	return ids
}

func (a asksIn) at(id string) int {
	i, err := a.k.stock.RequestAt(a.flow, a.steps, a.ranks, a.ended, id)
	a.k.fails(err)
	return i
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
	all := k.asksIn(in, w.Ended)
	w.Hidden = all.hidden
	for i, name := range all.names {
		if i >= len(groups) {
			groups = append(groups, requests{Label: name})
		}
		groups[i].Count = all.counts[i]
	}
	at.Set("page", q.Get("page"))
	if q.Has(atItem) {
		if i := all.at(q.Get(atItem)); i >= 0 {
			at.Set("page", fmt.Sprint(i/rows+1))
		}
	}
	from, to, part := cutAt(all.count, rows, at, "page")
	w.whole, w.part = all, part
	for _, it := range k.items(all.ids(from, to-from)...) {
		i := slices.Index(all.names, in.Standing(it).Name)
		groups[i].holds = append(groups[i].holds, it)
	}
	for _, g := range groups {
		if len(g.holds) != 0 {
			w.Groups = append(w.Groups, g)
		}
	}
	return w.Label, w, true
}

func (p page) Requests(g requests) table {
	t := p.table("inbox", "")
	t.Name = g.Label
	t.lists()
	for _, it := range g.holds {
		r := p.row(it.ID, cloud.StoryAt(it.ID), cmp.Or(it.Title, it.ID))
		r.Key = "s-" + it.ID
		e, listed := p.kept.placed[it.ID]
		if !listed {
			e = placed{it: it}
		}
		r.Cells = inPlaces(cell{ID: it.ID}, plain(chip{Text: g.Label}), cell{Names: p.awaited(e)}, r.Cells[0], p.age(it.Raised.At))
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) Wished(it *engine.Item) (fields []field) {
	if it.Process {
		fields = p.aboutProcess(it)
	} else if !p.applied.Inbox().Holds(it) {
		return nil
	}
	fields = append(fields, field{Label: "Source", Text: it.Source(cloud.Means).Source})
	if len(it.Stories) != 0 {
		fields = append(fields, field{Label: "Progress", Text: p.kept.done(it)})
	}
	if class := p.kept.class(it); class != "" {
		fields = append(fields, field{Label: "Class", Text: class})
	}
	fields = append(fields, field{Label: "Asked by", Text: it.Raised.By + " " + p.through(it) + ", ", At: it.Raised.At}, field{Label: "From", Text: from(it)})
	stories := field{Label: "Stories"}
	for _, l := range p.state.Linked(it.Stories) {
		of := p.kept.small(l.ID)
		labels := []chip{p.stopped(of, p.linked(of, ofStep, l.Step))}
		if of.Repository != "" {
			labels = append(labels, p.linked(of, ofRepository, of.Repository))
		}
		stories.List = append(stories.List, point{Href: p.Story(l.ID), Text: p.Title(l.ID), Chips: labels})
	}
	return filledIn(append(fields, stories)...)
}
