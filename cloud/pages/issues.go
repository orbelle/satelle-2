package pages

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const silent = "the machine or its serve is off, or it does not reach the server"

const (
	theOperator     = "the operator"
	theOrchestrator = "the orchestrator"
	nobody          = "nobody"
)

const slows = 1

var levels = []string{toneOff, toneSome, toneBad}

type issue struct {
	kind    string
	key     string
	name    string
	who     string
	acted   bool
	badge   string
	tone    string
	on      []int64
	follows string
	reason  string
	when    cell
	fields  []field
	leads   point
	record  cloud.Issue
}

func (i issue) level() int { return slices.Index(levels, i.tone) }

func (i issue) warns() bool { return i.level() <= slows }

func (k *kept) found(now time.Time) []issue {
	p := k.sheet()
	p.now = now
	return p.found()
}

func (k *kept) acted(key string) bool {
	return slices.ContainsFunc(k.view(engine.InActions).entries, func(e placed) bool { return e.key() == key })
}

func parted(found []issue, record []cloud.Issue) (seen, hidden []issue) {
	for _, i := range found {
		n := slices.IndexFunc(record, func(o cloud.Issue) bool { return o.Key == i.key })
		if n < 0 || i.acted {
			continue
		}
		switch i.record = record[n]; {
		case i.record.Cleared && i.level() <= i.record.Level:
			hidden = append(hidden, i)
		default:
			seen = append(seen, i)
		}
	}
	return seen, hidden
}

func (p page) found() (found []issue) {
	all := machines(p.Hosts, nil, p.state)
	works := able(all)
	for _, m := range all {
		found = append(found, p.ofMachine(m, works)...)
	}
	crew := agents(p.Hosts, p.now)
	for _, a := range crew {
		found = append(found, p.ofAgent(a, crew, works)...)
	}
	found = append(found, p.shortOfRoom(all)...)
	if prime, led := cloud.PrimeOf(p.Hosts); led {
		for _, id := range prime.Nowhere() {
			if it := p.state.Items[id]; it != nil && !it.Ended {
				found = append(found, p.ofStep(*it, prime.Waits()[id]))
			}
		}
	}
	found = append(append(found, p.fullBacklog()...), p.stalls()...)
	for _, id := range p.state.Order {
		found = append(found, p.ofMessages(p.state.Items[id])...)
	}
	slices.SortStableFunc(found, func(a, b issue) int { return cmp.Or(b.level()-a.level(), strings.Compare(a.name, b.name)) })
	return found
}

type troubles struct {
	table
	Size    int
	Cleared int
	Shown   bool
	Turn    string
}

func (p page) Issues() troubles {
	seen, hidden := parted(p.found(), p.issues)
	t := troubles{table: p.table("issues", ""), Size: len(seen), Cleared: len(hidden), Shown: p.query.Get("cleared") != ""}
	t.Class, t.Heads = "issues", []string{"ID", "Issue", "Where", "What follows", "When", ""}
	turn := maps.Clone(p.query)
	if turn.Del("cleared"); !t.Shown {
		turn.Set("cleared", "1")
	}
	t.Turn = "?" + turn.Encode()
	if t.Shown {
		seen = append(seen, hidden...)
	}
	shorts := cloud.Shorts(p.Hosts)
	for n, i := range seen {
		r := p.row(i.key, i.follows)
		stage, who := badge(i.tone, i.badge), cell{Class: "who"}
		stage.Class, stage.Label = "stage", "issue"
		for _, id := range i.on {
			who.Names = append(who.Names, []chip{p.called(ofMachine, cloud.NameOf(p.Hosts, id), shorts[id])})
		}
		if who.Label = ofMachine.name(); len(i.on) == 0 {
			who.Text, who.Label = none, ""
		}
		i.when.Class = "updated"
		clears := cell{Class: "clears"}
		switch {
		case n >= t.Size:
			r.Quiet, clears.Badge = true, &chip{Class: toneOff, Text: "cleared"}
		case i.warns() && i.level() == i.record.Level && p.Account != nil:
			clears.Clear = &clearing{Action: p.issueAt(i.record.ID) + "/clear", Token: p.Account.Form, Level: i.level(), Name: i.name + ": " + i.badge}
		}
		r.Cells = []cell{{Class: "id", ID: i.record.ID}, stage, who, r.Cells[0], i.when, clears}
		if r.Open {
			r.Fields, r.Leads = append(i.told(), p.recorded(i.now())...), i.leads
			r.Fields = append(r.Fields, field{Label: "Address", List: []point{{Href: p.issueAt(i.record.ID), Text: i.record.ID}}})
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (i issue) told() []field {
	fields := []field{{Label: "Who can mend it", Text: i.who}}
	holds := func(f field) bool {
		return strings.Contains(f.Text, i.reason) || slices.ContainsFunc(f.List, func(at point) bool { return strings.Contains(at.Text, i.reason) })
	}
	if !slices.ContainsFunc(i.fields, holds) && i.reason != "" {
		fields = append(fields, field{Label: "Why", Text: i.reason})
	}
	return append(fields, i.fields...)
}

func able(all []machine) []machine {
	return slices.DeleteFunc(slices.Clone(all), func(m machine) bool { return !m.Serves || m.Gone || m.TakesNone() || m.Cannot() != "" })
}

func (p page) ofStep(it engine.Item, why string) issue {
	return issue{kind: "nowhere", key: "issue-step-" + it.ID, name: p.Title(it.ID), who: theOrchestrator, acted: p.kept.acted(it.ID), badge: "cannot be done", tone: toneBad,
		follows: p.Title(it.ID) + " waits at " + it.Step, reason: why, when: cell{Text: none},
		fields: []field{{Label: "Why", Text: why}}, leads: point{Href: p.Base + atStories + "?" + url.Values{"open": {it.ID}}.Encode(), Text: "Open " + it.ID}}
}

func (p page) ofMessages(it *engine.Item) (found []issue) {
	for _, m := range it.Messages {
		if m.State == engine.MessageWaits && m.Reason != "" {
			who := nobody
			if staff.NeedsPerson(m.Reason) {
				who = theOperator
			}
			found = append(found, issue{kind: "message", key: fmt.Sprintf("issue-message-%d", m.ID), name: p.Title(it.ID), who: who, acted: p.kept.acted(it.ID), badge: "not sent", tone: toneSome,
				follows: "A message to whoever asked for " + p.Title(it.ID) + " waits", reason: m.Reason, when: p.age(m.Stood),
				fields: []field{{Label: "Why", Text: m.Reason}, {Label: "Since", At: m.Stood}}, leads: point{Href: p.Story(it.ID), Text: "Open " + it.ID}})
		}
	}
	return found
}

func (p page) ofMachine(m machine, works []machine) (found []issue) {
	if m.ID == 0 || m.Stopped() || m.Remote != nil && !m.Remote.Ending.IsZero() && !m.Remote.Failed {
		return nil
	}
	reasons, load := field{Label: "Why", List: m.less()}, field{Label: "Load", Text: m.measured()}
	seen := field{Label: "Last answered", At: m.Seen, Seen: m.ID}
	add := func(kind, who, badge, tone, follows, reason string) {
		found = append(found, issue{kind: kind, key: fmt.Sprintf("issue-%s-%d", kind, m.ID), name: m.Short, who: who, badge: badge, tone: tone, on: []int64{m.ID}, follows: follows, reason: reason,
			when: cell{Text: none}, fields: []field{reasons, load, seen}, leads: point{Href: p.Base + atStatus + "?" + url.Values{"open": {m.key()}}.Encode(), Text: "Open the machine " + m.Called}})
	}
	tone, follows := toneBad, "No machine takes work"
	if len(works) != 0 {
		tone, follows = toneSome, "Takes no work, it goes on at "+shortsOf(works)
	}
	switch {
	case m.TakesNone():
		return nil
	case m.Gone:
		reasons = field{Label: "Why", Text: silent}
		add("away", theOperator, "no answer", tone, follows, silent)
		if found[0].when = p.age(m.Seen); !m.Seen.IsZero() {
			found[0].when.Text = "for "
		}
		return found
	case m.Cannot() != "":
		add("away", theOrchestrator, "cannot work", tone, follows, m.Cannot())
		return found
	case !m.Serves:
		add("away", theOrchestrator, "not serving", tone, follows, "its serve does not run")
		return found
	}
	if lacks := m.Lacks(); len(lacks) != 0 {
		var names, nowhere []string
		for _, l := range lacks {
			names = append(names, l.What)
			if !slices.ContainsFunc(works, func(o machine) bool {
				return !slices.ContainsFunc(o.Lacks(), func(other cloud.Lack) bool { return other.What == l.What })
			}) {
				nowhere = append(nowhere, l.What)
			}
		}
		them := "it"
		if len(lacks) > 1 {
			them = "them"
		}
		tone, follows := toneSome, "other machines have "+them
		if len(nowhere) != 0 {
			if len(nowhere) != len(names) {
				them = strings.Join(nowhere, ", ")
			}
			tone, follows = toneBad, "no other machine has "+them
		}
		who := theOrchestrator
		if slices.ContainsFunc(lacks, cloud.Lack.SignIn) {
			who = theOperator
		}
		add("lacks", who, "lacks something", tone, "Has not got "+strings.Join(names, ", ")+", "+follows, lacks[0].Why)
	}
	return found
}

func (p page) shortOfRoom(all []machine) (found []issue) {
	prime, ok := cloud.PrimeOf(p.Hosts)
	room := prime.Room()
	if !ok || room == nil {
		return nil
	}
	i := issue{kind: "room", key: "issue-room", name: "room", who: nobody, badge: "short of room", tone: toneSome, when: p.age(room.Since),
		leads: point{Href: p.Base + atMachines, Text: "Open the machines"}}
	wait := "1 item waits for a place, since "
	if room.Items != 1 {
		wait = fmt.Sprintf("%d items wait for a place, the first since ", room.Items)
	}
	i.follows = wait + room.Since.UTC().Format("2 Jan 15:04") + " UTC"
	var by []string
	full := field{Label: "Full"}
	for _, m := range all {
		if m.ID == 0 || !slices.Contains(room.Full, m.ID) {
			continue
		}
		i.on = append(i.on, m.ID)
		by = append(by, m.Short+" "+m.fullBy())
		full.List = append(full.List, point{Text: m.Called + " " + m.fullBy()})
	}
	if len(by) != 0 {
		i.reason = "Full: " + strings.Join(by, ", ")
		i.fields = append(i.fields, full)
	}
	i.fields = append(i.fields,
		field{Label: "What goes on", Text: "Work goes on, and each place that becomes free goes to the next item in line. A machine that takes less for its load takes more again by itself once the load falls. Nothing has to be done."},
		field{Label: "What would help", Text: "Another machine or a remote would let more run at once."})
	return []issue{i}
}

func (p page) fullBacklog() []issue {
	full := p.Status.Next.Full
	if full == nil || len(full.Waits) == 0 {
		return nil
	}
	wait := "1 story waits"
	if n := len(full.Waits); n != 1 {
		wait = fmt.Sprintf("%d stories wait", n)
	}
	return []issue{{kind: "full", key: "issue-full", name: full.Step, who: theOrchestrator, badge: "full", tone: toneSome, reason: full.Reason, when: cell{Text: none},
		follows: wait + " to get in at " + full.Step + ", and room comes when one there starts or ends",
		fields: []field{{Label: "Why", Text: cmp.Or(full.Reason, none)},
			{Label: "What makes room", Text: "A story at " + full.Step + " starts, ends or is put on hold, or a story finishes. Then the first in line is judged again by itself."},
			p.inLine("First in line", full.Waits)},
		leads: point{Href: p.Base + atMachines, Text: "Open the machines"}}}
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

func (p page) stalls() (found []issue) {
	for _, s := range p.Status.Stalls {
		if late(s) > p.now.Unix() {
			continue
		}
		waits := slices.DeleteFunc(slices.Clone(s.Waits), p.kept.acted)
		acted := len(waits) == 0 || s.Queue != "" && p.kept.acted(queueKey(s.Queue))
		if len(waits) == 0 {
			waits = s.Waits
		}
		at, i := "in queue "+s.Queue, issue{kind: "still", key: "issue-queue-" + s.Queue, name: s.Queue, leads: point{Href: p.Base + queueAt(s.Queue), Text: "Open the queue"}}
		if s.Queue == "" {
			at = "at " + s.Step + " of " + s.Workflow
			i = issue{kind: "parked", key: "issue-parked-" + s.Workflow + "-" + s.Step, name: s.Step, leads: point{Href: p.Base + atStories + "?" + url.Values{"open": {waits[0]}}.Encode(), Text: "Open " + waits[0]}}
		}
		i.acted, i.badge, i.tone, i.when = acted, "nothing moves", toneSome, p.age(s.Since)
		i.who = map[string]string{engine.ForPerson: theOperator, engine.ForOrchestrator: theOrchestrator, engine.ForHold: nobody}[s.For]
		wait, hold := "1 waits ", "it holds "
		if n := len(waits); n != 1 {
			wait, hold = fmt.Sprintf("%d wait ", n), "they hold "
		}
		others := "no others back"
		switch {
		case s.Holds == 1:
			others = "1 other back"
		case s.Holds > 1:
			others = fmt.Sprintf("%d others back", s.Holds)
		}
		i.follows = wait + at + ", none has moved on since " + s.Since.UTC().Format("2 Jan 15:04") + " UTC, and " + hold + others
		i.fields = []field{p.inLine("What waits", waits), {Label: "Listed after", Text: hours(s.After)}}
		found = append(found, i)
	}
	return found
}

func late(s engine.Stall) int64 { return s.Late().Add(time.Second - 1).Unix() }

func (s status) lates() (all []int64) {
	for _, stall := range s.Stalls {
		all = append(all, late(stall))
	}
	slices.Sort(all)
	return all
}

func (m machine) fullBy() string {
	_, most, limit, ok := m.Takes()
	switch {
	case !ok:
		return "with all its places"
	case limit != "":
		return "by its " + limit
	case most == 1:
		return "with its one place"
	}
	return fmt.Sprintf("with all its %d places", most)
}

func (p page) ofAgent(a agent, crew []agent, works []machine) (found []issue) {
	in := func(name, is string) (on []machine) {
		i := slices.IndexFunc(crew, func(a agent) bool { return a.Name == name })
		for _, m := range works {
			if i >= 0 && state(m.Host, crew[i].Agent, p.now).State == is {
				on = append(on, m)
			}
		}
		return on
	}
	limited := in(a.Name, cloud.AtLimit)
	replaced := len(limited) != 0 && a.Fallback != "" && len(in(a.Fallback, cloud.Working)) != 0
	takesAny := func(m machine) bool { return m.TakesAny() }
	free := replaced && (!slices.ContainsFunc(limited, takesAny) || slices.ContainsFunc(in(a.Fallback, cloud.Working), takesAny))
	idle := !p.gives(a.Name)
	tone, follows := toneSome, ""
	switch at := in(a.Name, cloud.Working); {
	case len(at) != 0:
		follows = a.Name + " still works at " + shortsOf(at)
	case replaced:
		follows = a.Name + ": the fallback " + a.Fallback + " takes over"
	case idle:
		follows = a.Name + ": no work waits for it"
	default:
		tone, follows = toneBad, a.Name+": no other agent can do its work now"
	}
	add := func(kind, who, badge string, on []machine, harmless bool) {
		if len(on) == 0 {
			return
		}
		tone := tone
		if harmless {
			tone = toneOff
		}
		i := issue{kind: kind, key: "issue-" + kind + "-" + a.Name, name: a.Name, who: who, badge: badge, tone: tone, follows: follows, when: cell{Text: none},
			leads: point{Href: p.Base + atAgents + "?" + url.Values{"open": {"agent-" + a.Name}}.Encode(), Text: "Open the agent " + a.Name}}
		var until time.Time
		for _, m := range on {
			at := state(m.Host, a.Agent, p.now)
			i.on, i.fields, i.reason = append(i.on, m.ID), append(i.fields, p.agent(m.Host, at)), cmp.Or(i.reason, at.Reason)
			if at.Until.After(until) {
				until = at.Until
			}
		}
		if kind == "limit" && !until.IsZero() {
			i.when.Text = "until " + until.UTC().Format("2 Jan 15:04") + " UTC"
		}
		i.fields = append(i.fields, field{Label: "Fallback", Text: cmp.Or(a.Fallback, none)})
		found = append(found, i)
	}
	add("limit", nobody, "at its limit", limited, free || idle)
	add("fails", theOperator, "unreachable", in(a.Name, cloud.Failing), idle)
	return found
}

func (p page) gives(name string) bool {
	set := p.applied.Sets[p.applied.Current]
	if set == nil {
		return false
	}
	for _, w := range set.Workflows {
		for _, s := range w.Steps {
			if s.Agent == name {
				return true
			}
		}
	}
	for _, g := range set.Gates {
		if slices.Contains(g.Agents, name) {
			return true
		}
	}
	return slices.ContainsFunc(engine.CallKinds, func(kind string) bool { r := set.Actions.Of(kind); return r != nil && r.Agent == name })
}

func shortsOf(all []machine) string {
	var names []string
	for _, m := range all {
		names = append(names, m.Short)
	}
	return strings.Join(names, ", ")
}
