package pages

import (
	"cmp"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
)

func (p page) MachineStatus() table {
	all := machines(p.Hosts, p.Status.Runs, p.state)
	works := able(all)
	place := func(m machine) int {
		switch {
		case m.Gone:
			return 0
		case len(p.ofMachine(m, works)) != 0:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(all, func(a, b machine) int { return cmp.Compare(place(a), place(b)) })
	t := p.plants(all, func(m machine) string { return m.Short })
	t.Class += " standing"
	for i, m := range all {
		name, stands := &t.Rows[i].Cells[0], p.stood(m, works)
		if name.Tone, name.Text = stands.Class, stands.Text; name.Tone != toneGood {
			name.Badge, name.Label = &stands, "state"
		}
	}
	return t
}

func (p page) stood(m machine, works []machine) chip {
	found := p.ofMachine(m, works)
	switch {
	case len(found) != 0:
		return chip{Class: found[0].tone, Text: found[0].badge}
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
	all, works := agents(p.Hosts, p.now), able(machines(p.Hosts, nil, p.state))
	stuck := map[string]issue{}
	for _, a := range all {
		found := p.ofAgent(a, all, works)
		if len(found) != 0 && !slices.ContainsFunc(works, func(m machine) bool { return state(m.Host, a.Agent, p.now).State == cloud.Working }) {
			stuck[a.Name] = found[max(0, slices.IndexFunc(found, func(i issue) bool { return !i.notice }))]
		}
	}
	first := slices.Clone(all)
	slices.SortStableFunc(first, func(a, b agent) int {
		place := func(a agent) int {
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
		r, until := &t.Rows[i], cell{Class: "until"}
		if found, is := stuck[a.Name]; is {
			r.Cells[1].Badge = &chip{Class: found.tone, Text: found.badge}
			if found.when.Text != none {
				until.Text = found.when.Text
			}
		}
		r.Cells[0].Tone, r.Cells[0].Text = r.Cells[1].Badge.Class, r.Cells[1].Badge.Text
		r.Cells = slices.Insert(r.Cells, 2, until)
	}
	return t
}
