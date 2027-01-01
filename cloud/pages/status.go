package pages

import (
	"cmp"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
)

var levels = []string{query.Harmless: toneOff, query.Slows: toneSome, query.Stops: toneBad}

func until(at time.Time) string { return at.UTC().Format("2 Jan 15:04") + " UTC" }

func (p page) MachineStatus() table {
	all := machines(p.Hosts, p.Status.Runs)
	works, stands, places := query.Able(query.Machines(p.Hosts)), map[int64]chip{}, map[int64]int{}
	for _, m := range all {
		found := query.OfMachine(m.Machine, works)
		switch stands[m.ID] = m.stood(found); {
		case m.Gone:
			places[m.ID] = 0
		case len(found) != 0:
			places[m.ID] = 1
		default:
			places[m.ID] = 2
		}
	}
	slices.SortStableFunc(all, func(a, b machine) int { return cmp.Compare(places[a.ID], places[b.ID]) })
	t := p.plants(all)
	for i, m := range all {
		r, stands := &t.Rows[i], stands[m.ID]
		if r.Title.Tone, r.Title.Text = stands.Class, stands.Text; stands.Class != toneGood {
			r.Stands = []cell{stateTag(stands)}
		}
	}
	return t
}

func (m machine) stood(found []query.Issue) chip {
	switch {
	case len(found) != 0:
		return chip{Class: levels[found[0].Level], Text: found[0].Trouble}
	case m.Stopped():
		return chip{Class: toneOff, Text: "switched off"}
	case m.Gone:
		return chip{Class: toneOff, Text: "no answer"}
	}
	return chip{Class: toneGood, Text: "seen"}
}

func (p page) AgentStatus() table {
	all := query.Agents(p.Hosts, p.now)
	stuck := p.stuck(all)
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
	t := p.crew(first, stuck)
	for i, a := range first {
		r, mark := &t.Rows[i], p.over(a)
		if found, is := stuck[a.Name]; is {
			mark = chip{Class: levels[found.Level], Text: found.Trouble}
		}
		r.Stands, r.Title.Tone, r.Title.Text = []cell{stateTag(mark)}, mark.Class, mark.Text
	}
	return t
}
