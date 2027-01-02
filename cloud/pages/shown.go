package pages

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	cleared = "cleared"
)

var lanes = []string{"actions", "running", "coming"}

type menu struct {
	Persons      int
	Lanes        []lane
	Limits       []limited
	Inbox        string
	New          int
	Process      int
	Takes        bool
	Open         int
	Aims         int
	Aimed        bool
	Repositories []label
	Workflows    int
	Tasks        int
	Machines     int
	Agents       int

	away []int
}

type lane struct {
	Label, Empty, At string
	Size             int
}

type limited struct {
	Since  uint64
	At     int
	Person bool
}

type shownRow struct {
	Row  row
	Acts []actOn
}

type actOn struct {
	ID, By      string
	Back, Asked bool
}

type shownLine struct {
	Sent  sent
	Title string
}

func (k *kept) turns(ends []time.Time, now time.Time) time.Time {
	turn := sooner(engine.NextTurn(k.applied, k.state, now), rested(k.hosts, now), now)
	for _, at := range ends {
		turn = sooner(turn, at.Add(day), now)
	}
	return turn
}

func sooner(turn, at, now time.Time) time.Time {
	if at.After(now) && (turn.IsZero() || at.Before(turn)) {
		return at
	}
	return turn
}

func rested(hosts []cloud.Host, now time.Time) (turn time.Time) {
	for _, h := range hosts {
		for _, a := range h.Agents {
			turn = sooner(turn, a.Until, now)
		}
	}
	return turn
}

func (k *kept) outline(hosts []cloud.Host) menu {
	m := menu{Aimed: k.aim() != nil, Inbox: k.inbox().Label(), Takes: k.applied.TakesProcess(),
		Workflows: len(k.flows(false)), Tasks: len(k.flows(true)), Machines: len(hosts), Agents: len(query.Agents(hosts, time.Now()))}
	for _, name := range k.homes() {
		m.Repositories = append(m.Repositories, label{Name: name, Count: k.opened[name]})
	}
	return m
}

func (k *kept) uncleared() func() {
	cleared := k.cleared
	k.cleared = nil
	return func() { k.cleared = cleared }
}

func (k *kept) bar() menu {
	defer k.uncleared()()
	needs := k.demands()
	m := k.outline(k.hosts)
	m.Persons, m.Open, m.Aims = k.persons(needs.entries), k.open, k.aims()
	for _, f := range []folder{needs, *k.view(engine.InRunning), k.next} {
		m.Lanes = append(m.Lanes, lane{f.Label, f.Empty, f.at, f.number()})
	}
	for _, t := range k.stops {
		at := slices.IndexFunc(needs.entries, func(e placed) bool { return e.trouble != nil && e.trouble.ID == t.ID })
		if at >= 0 && t.Kind == engine.KindLimit && !t.Passed() {
			e := needs.entries[at]
			m.Limits = append(m.Limits, limited{e.trouble.since, at, k.turn(e) == engine.Operator})
		}
	}
	if asked := engine.NewRequests(k.applied, k.state); asked != nil {
		m.New = len(asked.Entries)
	}
	m.Process = len(engine.AboutProcess(k.state))
	return m
}

func (k *kept) lanes(acts []cloud.Act) map[string][]shownRow {
	waits := map[string][]actOn{}
	k.knows(acts)
	for _, a := range acts {
		if _, settled := k.acts[a.ID]; !settled && homeward(a.What) && !replies(a) && !a.Waiting() && (a.Handed || !a.Back) {
			waits[a.About] = append(waits[a.About], actOn{a.ID, a.By, a.Back, slices.Contains(k.asks, a.About)})
		}
	}
	defer k.uncleared()()
	p, all := k.sheet(), map[string][]shownRow{}
	for i, f := range []folder{k.demands(), *k.view(engine.InRunning), k.next} {
		for j, r := range p.entries(table{}, f.entries).Rows {
			if i == 0 {
				r.calms()
			}
			r.ages(func(time.Time) string { return "" })
			of := shownRow{Row: r}
			if e := f.entries[j]; e.trouble == nil && e.silent == nil {
				if _, answered := p.replying(e); !answered {
					of.Acts = waits[e.about()]
				}
			}
			all[lanes[i]] = append(all[lanes[i]], of)
		}
	}
	return all
}

func (r row) calms() {
	for i, c := range r.Stands[0].Chips {
		r.Stands[0].Chips[i].Class = strings.TrimSuffix(c.Class, " "+toneBad)
	}
}

func (r *row) ages(of func(at time.Time) string) {
	if !r.Updated.Ago.IsZero() {
		r.Updated.Age = of(r.Updated.Ago)
	}
	for i, c := range r.Under {
		if !c.Ago.IsZero() {
			r.Under[i].Age = of(c.Ago)
		}
	}
}

func (m menu) of(cleared []uint64) menu {
	m.Lanes = slices.Clone(m.Lanes)
	for _, l := range m.Limits {
		if slices.Contains(cleared, l.Since) {
			m.away = append(m.away, l.At)
			m.Lanes[0].Size--
			if l.Person {
				m.Persons--
			}
		}
	}
	return m
}

func (m menu) active() []count {
	needs := count{Label: "for the operator", Size: m.Persons}
	if needs.Size != 0 {
		needs.Tone = toneSome
	}
	return []count{needs, {Label: "running", Size: m.Lanes[1].Size}, {Label: "next", Size: m.Lanes[2].Size}}
}

type group struct {
	Label, Href, Turn string
	Size, Cleared     int
	Shown             bool
	List              table
}

type current struct{ Groups []group }

func active(*kept, *http.Request) (string, any, bool) { return "Active", current{}, true }

func (p page) groups(rows map[string][]shownRow, q url.Values) (all []group) {
	for i, l := range p.menu.Lanes {
		g, turn := group{Label: l.Label, Size: l.Size, Shown: q.Get("cleared") != ""}, url.Values(maps.Clone(q))
		if l.At != "" {
			g.Href = p.Base + l.At
		}
		turn.Del(atItem)
		if turn.Del("cleared"); !g.Shown {
			turn.Set("cleared", "1")
		}
		g.Turn = "?" + turn.Encode()
		var away []int
		if i == 0 {
			away, g.Cleared = p.menu.away, len(p.menu.away)
		}
		at := make([]int, 0, l.Size)
		for n := range l.Size + len(away) {
			if !slices.Contains(away, n) {
				at = append(at, n)
			}
		}
		if g.Shown {
			at = append(at, away...)
		}
		paged := url.Values(maps.Clone(q))
		if to := slices.IndexFunc(rows[lanes[i]], func(r shownRow) bool { return q.Has(atItem) && r.Row.Value == q.Get(atItem) }); to >= 0 {
			if n := slices.Index(at, to); n >= 0 {
				paged.Set(lanes[i], fmt.Sprint(n/some+1))
			}
		}
		g.List = p.table(lanes[i], l.Empty)
		at, g.List.part = cut(at, some, paged, lanes[i])
		g.List.Name, g.List.part.query = l.Label, g.List.query
		for _, n := range at {
			g.List.Rows = append(g.List.Rows, p.shows(rows[lanes[i]][n], slices.Contains(away, n)))
		}
		all = append(all, g)
	}
	return all
}

func (p page) shows(s shownRow, away bool) row {
	r := s.Row
	if r.Title.Href = p.link(r.path); r.ID.Href != "" {
		r.ID.Href = r.Title.Href
	}
	r.Under = slices.Clone(r.Under)
	r.ages(ageAt)
	if away {
		r.Quiet = true
		r.cues(cleared)
	}
	i := slices.IndexFunc(s.Acts, func(a actOn) bool { return a.Asked || slices.Contains(p.sending, a.ID) })
	if i >= 0 && p.Account != nil && s.Acts[i].By == p.Account.Name {
		cue := "sent"
		if s.Acts[i].Back {
			cue = "taking back"
		}
		r.cues(cue)
	}
	return r
}

func actsOf(ids []string) (named []string) {
	for _, id := range ids {
		named = append(named, strings.TrimPrefix(id, unseen))
	}
	return named
}

func (p *page) active(one *piece, ids []string, refresh bool) (left []string, err error) {
	here := addressed("", p.query)
	p.from, p.sending = &here, actsOf(ids)
	p.Content = current{Groups: p.groups(one.rows, p.query)}
	if p.Lines, left = p.lines(ids, one.lines, refresh); refresh {
		left = ids
	}
	body, err := draw("now", *p)
	p.Section = htmlOf(body)
	return left, err
}

func (p page) labelled() labels {
	home := ""
	var repository url.Values
	if l, ok := p.Content.(*list); ok && l.repository() != "" {
		home, repository = p.kept.home(l.repository()), url.Values{ofRepository.name(): {l.repository()}}
	}
	tags := p.kept.tagged()[home]
	if repository != nil {
		tags.all = slices.Clone(tags.all)
		for i := range tags.all {
			tags.all[i].Href += "&" + repository.Encode()
		}
	}
	return tags
}
