package pages

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const slows = query.Slows

var (
	levels = []string{query.Harmless: toneOff, query.Slows: toneSome, query.Stops: toneBad}
	mends  = map[string]string{engine.ForPerson: "the operator", engine.ForOrchestrator: "the orchestrator"}
)

type issue struct {
	query.Issue
	record cloud.Issue
}

func (i issue) tone() string { return levels[i.Level] }

func (i issue) warns() bool { return i.Level <= slows }

func (k *kept) found(now time.Time) (found []issue) {
	f := k.finder(now)
	f.Full, f.Stalls, f.Acted = k.status.Next.Full, k.status.Stalls, func(item, queue string) bool {
		if item == "" {
			item = queueKey(queue)
		}
		return slices.ContainsFunc(k.view(engine.InActions).entries, func(e placed) bool { return e.key() == item })
	}
	for _, i := range f.Issues() {
		found = append(found, issue{Issue: i})
	}
	return found
}

func (k *kept) finder(now time.Time) query.Finder {
	return query.Finder{Applied: k.applied, State: k.state, Hosts: k.hosts, At: now}
}

func parted(found []issue, record []cloud.Issue) (seen, hidden []issue) {
	for _, i := range found {
		n := slices.IndexFunc(record, func(o cloud.Issue) bool { return o.Key == i.Key })
		if n < 0 || i.Acted {
			continue
		}
		switch i.record = record[n]; {
		case i.record.Cleared && i.Level <= i.record.Level:
			hidden = append(hidden, i)
		default:
			seen = append(seen, i)
		}
	}
	return seen, hidden
}

type troubles struct {
	table
	Size    int
	Cleared int
	Shown   bool
	Turn    string
}

func (p page) Issues() troubles {
	seen, hidden := parted(p.kept.found(p.now), p.issues)
	t := troubles{table: p.table("issues", ""), Size: len(seen), Cleared: len(hidden), Shown: p.query.Get("cleared") != ""}
	t.lists()
	t.Class += " issues"
	turn := maps.Clone(p.query)
	turn.Del(atItem)
	if turn.Del("cleared"); !t.Shown {
		turn.Set("cleared", "1")
	}
	t.Turn = "?" + turn.Encode()
	if t.Shown {
		seen = append(seen, hidden...)
	}
	for n, i := range seen {
		r, state := p.row(i.Key, viewAt(atIssues, i.record.ID), i.says()), plain(chip{Class: i.tone(), Text: i.Trouble})
		if n >= t.Size {
			r.Quiet, state.Cue = true, "cleared"
		}
		r.Cells = inPlaces(cell{ID: i.record.ID}, state, cell{Names: [][]chip{named(i.mender())}}, r.Cells[0], p.age(i.record.Began))
		t.Rows = append(t.Rows, r)
	}
	return t
}

type trouble struct {
	cloud.Issue
	open          bool
	before, after string
}

type troubled struct {
	Title  string
	Over   time.Time
	Stays  string
	Fields []field
	Leads  point
	Deeds  []deed
}

func (p page) standing(c trouble) *issue {
	seen, hidden := parted(p.kept.found(p.now), p.issues)
	all := append(seen, hidden...)
	if n := slices.IndexFunc(all, func(i issue) bool { return i.record.ID == c.ID }); n >= 0 {
		return &all[n]
	}
	return nil
}

func (p page) troubles(c trouble) *troubled {
	id := field{Label: "ID", Copy: c.ID}
	i := p.standing(c)
	if i == nil {
		return &troubled{Title: c.Place + ": " + c.Words, Over: c.Ended, Fields: append([]field{id}, p.recorded(c.Issue)...)}
	}
	v := &troubled{Title: i.says()}
	cleared := i.record.Cleared && i.Level <= i.record.Level
	fields, leads := p.dressed(*i)
	v.Fields, v.Leads = append(append([]field{id}, i.told(fields)...), p.recorded(i.now())...), leads
	if !cleared && p.query.Has("stays") {
		v.Stays = i.Name + " stays: it got worse after the page was shown."
	}
	if !cleared && i.warns() && i.Level == i.record.Level && p.Account != nil {
		v.Deeds = []deed{{Action: p.issueAt(c.ID) + "/clear", Token: p.Account.Form, Fields: []chip{{Name: "level", Value: fmt.Sprint(i.Level)}},
			Button: "Clear", Label: "Clear " + i.Name + ": " + i.Trouble,
			Follows: "It is then gone for you, on each of your devices, and stays for the other members. It comes back when the trouble begins again or gets worse."}}
	}
	return v
}

func (i issue) says() string { return i.where() + ": " + i.Follows }

func (i issue) told(dressed []field) []field {
	fields := []field{{Label: "Who can mend it", Text: cmp.Or(mends[i.For], i.For)}}
	holds := func(f field) bool {
		return strings.Contains(f.Text, i.Reason) || slices.ContainsFunc(f.List, func(at point) bool { return strings.Contains(at.Text, i.Reason) })
	}
	if !slices.ContainsFunc(dressed, holds) && i.Reason != "" {
		fields = append(fields, field{Label: "Why", Text: i.Reason})
	}
	return filledIn(append(fields, dressed...)...)
}

func (i issue) mender() string {
	if i.For == engine.ForPerson {
		return operator
	}
	return i.For
}

func (i issue) where() string {
	if i.Item != "" || len(i.On) == 0 {
		return cmp.Or(i.Item, i.Name)
	}
	var names []string
	for _, m := range i.On {
		names = append(names, m.Short)
	}
	return strings.Join(names, ", ")
}

func until(at time.Time) string { return "until " + at.UTC().Format("2 Jan 15:04") + " UTC" }

func (p page) dressed(i issue) ([]field, point) {
	why := field{Label: "Why", Text: i.Reason}
	opens := func(id string) point { return point{Href: p.Base + p.kept.viewOf(id), Text: "Open " + id} }
	kind, name, _ := strings.Cut(strings.TrimPrefix(i.Key, "issue-"), "-")
	switch kind {
	case "away", "lacks":
		m := p.machineOf(i.On[0])
		if !m.Gone {
			why = field{Label: "Why", List: m.less()}
		}
		return []field{why, {Label: "Load", Text: m.measured()}, {Label: "Last answered", At: m.Seen, Seen: m.ID}}, point{Href: p.Base + viewAt(atMachines, m.key()), Text: "Open the machine " + m.Called}
	case "limit", "fails":
		var fields []field
		for _, m := range i.On {
			fields = append(fields, p.agent(m.Host, query.StateOf(m.Host, i.Agent.Agent, p.now)))
		}
		return append(fields, field{Label: "Fallback", Text: i.Agent.Fallback}), point{Href: p.Base + viewAt(atAgents, agentKey(i.Name)), Text: "Open the agent " + i.Name}
	case "message":
		return []field{why, {Label: "Since", At: i.Since}}, point{Href: p.Story(i.Item), Text: "Open " + i.Item}
	case "room":
		var fields []field
		if len(i.On) != 0 {
			full := field{Label: "Full"}
			for _, m := range i.On {
				full.List = append(full.List, point{Text: m.Called + " " + m.FullBy()})
			}
			fields = append(fields, full)
		}
		return append(fields,
			field{Label: "What goes on", Text: "Work goes on, and each place that becomes free goes to the next item in line. A machine that takes less for its load takes more again by itself once the load falls. Nothing has to be done."},
			field{Label: "What would help", Text: "Another machine or a remote would let more run at once."}), point{Href: p.Base + atMachines, Text: "Open the machines"}
	case "full":
		return []field{why,
			{Label: "What makes room", Text: "A story at " + i.Name + " starts, ends or is put on hold, or a story finishes. Then the first in line is judged again by itself."},
			p.inLine("First in line", i.Waits)}, point{Href: p.Base + atMachines, Text: "Open the machines"}
	}
	if strings.HasPrefix(i.Key, "issue-step-") {
		return []field{why}, opens(i.Item)
	}
	fields := []field{p.inLine("What waits", i.Waits), {Label: "Listed after", Text: hours(i.After)}}
	if strings.HasPrefix(i.Key, "issue-queue-") {
		return fields, point{Href: p.Base + viewAt(atQueues, name), Text: "Open the queue"}
	}
	return fields, opens(i.Waits[0])
}

func (p page) inLine(label string, ids []string) field {
	f := field{Label: label}
	for _, id := range ids[:min(some, len(ids))] {
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id)})
	}
	if more := len(ids) - len(f.List); more != 0 {
		f.List = append(f.List, point{Text: fmt.Sprintf("and %d more", more)})
	}
	return f
}

func (s status) lates() (all []int64) {
	for _, stall := range s.Stalls {
		all = append(all, query.Late(stall))
	}
	slices.Sort(all)
	return all
}
