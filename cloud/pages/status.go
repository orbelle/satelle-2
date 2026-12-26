package pages

import (
	"cmp"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
)

var levels = []string{query.Harmless: toneOff, query.Slows: toneSome, query.Stops: toneBad}

func until(at time.Time) string { return "until " + at.UTC().Format("2 Jan 15:04") + " UTC" }

func (p page) MachineStatus() table {
	all := machines(p.Hosts, p.Status.Runs, p.state)
	works := query.Able(query.Machines(p.Hosts, p.state))
	place := func(m machine) int {
		switch {
		case m.Gone:
			return 0
		case len(query.OfMachine(m.Machine, works)) != 0:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(all, func(a, b machine) int { return cmp.Compare(place(a), place(b)) })
	t := p.plants(all)
	for i, m := range all {
		name, stands := &t.Rows[i].Cells[0], p.stood(m, works)
		if name.Tone, name.Text = stands.Class, stands.Text; name.Tone != toneGood {
			name.Badge, name.Label = &stands, "state"
		}
	}
	return t
}

func (p page) stood(m machine, works []query.Machine) chip {
	found := query.OfMachine(m.Machine, works)
	switch {
	case len(found) != 0:
		return chip{Class: levels[found[0].Level], Text: found[0].Trouble}
	case m.Remote != nil && !m.Remote.Ending.IsZero():
		return chip{Class: toneSome, Text: "being stopped"}
	case m.ID == 0:
		return chip{Class: toneSome, Text: "coming"}
	case m.Stopped():
		return chip{Class: toneOff, Text: "switched off"}
	case m.Gone:
		return chip{Class: toneOff, Text: "no answer"}
	}
	return chip{Class: toneGood, Text: "seen"}
}

func (p page) AgentStatus() table {
	all, works := query.Agents(p.Hosts, p.now), query.Able(query.Machines(p.Hosts, p.state))
	stuck := map[string]query.Issue{}
	for _, a := range all {
		found := query.Finder{Applied: p.applied, State: p.state, Hosts: p.Hosts, At: p.now}.OfAgent(a, all, works)
		if len(found) != 0 && !slices.ContainsFunc(works, func(m query.Machine) bool { return query.StateOf(m.Host, a.Agent, p.now).State == cloud.Working }) {
			stuck[a.Name] = found[max(0, slices.IndexFunc(found, func(i query.Issue) bool { return i.Level != query.Harmless }))]
		}
	}
	first := slices.Clone(all)
	slices.SortStableFunc(first, func(a, b query.Agent) int {
		place := func(a query.Agent) int {
			if _, is := stuck[a.Name]; is {
				return 0
			}
			return 1
		}
		return place(a) - place(b)
	})
	t := p.crew(first)
	t.Class += " standing"
	t.Heads = slices.Insert(t.Heads, 2, "Until")
	for i, a := range first {
		r, ends := &t.Rows[i], cell{Class: "until"}
		if found, is := stuck[a.Name]; is {
			r.Cells[1].Badge = &chip{Class: levels[found.Level], Text: found.Trouble}
			if !found.Until.IsZero() {
				ends.Text = until(found.Until)
			}
		}
		r.Cells[0].Tone, r.Cells[0].Text = r.Cells[1].Badge.Class, r.Cells[1].Badge.Text
		r.Cells = slices.Insert(r.Cells, 2, ends)
	}
	return t
}
