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
)

const (
	lights  = 15
	light   = "\u2588"
	none    = "—"
	glimpse = 120

	toneGood = "tone-running"
	toneSome = "tone-waiting"
	toneBad  = "tone-held"
	toneOff  = "tone-parked"
)

type table struct {
	Name  string
	Class string
	Heads []string
	Rows  []row
	Empty string
	query url.Values
	part
}

type row struct {
	Key    string
	Value  string
	Cells  []cell
	Open   bool
	Story  *detail
	Fields []field
	short  []cell
}

type cell struct {
	Class string
	Copy  string
	Turn  string
	Href  string
	Text  string
	Note  string
	Badge *chip
	Chips []chip
	More  int
	Boxes []reached
	Now   []line
	Ago   time.Time
	Age   string
	Seen  int64
}

type field struct {
	Label string
	Text  string
	At    time.Time
	Age   string
	Seen  int64
	List  []point
	part
}

type point struct {
	Href string
	Text string
	Note string
}

type drawn struct {
	Page page
	table
}

type boxed struct {
	Page page
	Cell cell
}

type unfolded struct {
	Page  page
	Story *detail
}

func (p page) Draw(t table) drawn { return drawn{p, t} }

func (p page) Boxed(c cell) boxed { return boxed{p, c} }

func (p page) Told(d *detail) unfolded { return unfolded{p, d} }

func (t table) Keeps() (kept []chip) {
	for _, name := range slices.Sorted(maps.Keys(t.query)) {
		kept = append(kept, chip{Name: name, Value: t.query.Get(name)})
	}
	return kept
}

func (p page) table(name, empty string, heads ...string) table {
	t := table{Name: name, Class: "short", Heads: heads, Empty: empty, query: url.Values{}}
	for _, name := range []string{"show", "person", "orchestrator", "hold", "runs", "waits", "next", "above"} {
		if value := p.query.Get(name); value != "" {
			t.query.Set(name, value)
		}
	}
	return t
}

func (p page) row(key, name string) row {
	return row{Key: key, Value: key, Open: p.query.Get("open") == key, Cells: []cell{{Turn: name}}}
}

func badge(tone, text string) cell { return cell{Badge: &chip{Class: tone, Text: text}} }

func (p page) Person() table {
	return p.asks("person", "No story or queue needs a person.", p.Status.needs())
}

func (p page) Orchestrator() table {
	return p.asks("orchestrator", "Nothing waits for the orchestrator.", p.Status.Orchestrator)
}

func (p page) OnHold() table { return p.asks("hold", "Nothing is on hold.", p.Status.OnHold) }

func (p page) asks(name, empty string, lines []line) table {
	return p.work(p.table(name, empty, "Story or queue", "ID", "Step", "What", "Since"), name, lines)
}

func (p page) Runs() table {
	t := p.table("runs", "Nothing runs.", "Story", "ID", "Step", "What", "Machine", "Since")
	return p.work(t, "run", p.Status.Runs)
}

func (p page) Waits() table {
	t := p.table("waits", "Nothing waits.", "Story", "ID", "Step", "What", "Since")
	return p.work(t, "wait", p.Status.Waits)
}

func (p page) work(t table, kind string, lines []line) table {
	lines, t.part = cut(lines, some, p.query, t.Name)
	t.part.query = t.query
	for _, l := range lines {
		key := kind + "-" + cmp.Or(l.Item, "queue-"+l.Queue)
		if l.Gate != "" {
			key += fmt.Sprintf("-%s-%d", l.Gate, l.Part)
		}
		r := p.row(key, cmp.Or(l.Title, l.Item, l.Queue))
		what, _ := shorten(l.What, glimpse)
		id, step := cell{Class: "id"}, cell{}
		if l.Item != "" {
			id.Href, id.Text, step = p.Story(l.Item), l.Item, badge("", l.Step)
		}
		r.Cells = append(r.Cells, id, step, cell{Text: what})
		if kind == "run" {
			r.Cells = append(r.Cells, cell{Text: p.On(l.Worker)})
		}
		r.Cells = append(r.Cells, p.age(l.Since))
		if r.Open {
			r.Fields = []field{{Label: "What", Text: l.What}}
			if l.Item != "" {
				r.Fields = append(r.Fields, field{Label: "Workflow", Text: p.state.Items[l.Item].Workflow})
			}
			if !l.Since.IsZero() {
				since := "Since"
				if kind == "run" {
					since = "Started"
				}
				r.Fields = append(r.Fields, field{Label: since, At: l.Since})
			}
			if l.Worker != "" {
				r.Fields = append(r.Fields, field{Label: "Machine", Text: p.On(l.Worker)})
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) FinishNext() table {
	t := p.table("next", "No story holds another one back.", "Story", "ID", "Step", "Holds back", "Since")
	var shown []engine.Blocker
	shown, t.part = cut(p.Status.Next.Stories, some, p.query, t.Name)
	t.part.query = t.query
	for _, b := range shown {
		holds := cell{Text: fmt.Sprint(b.Holds)}
		if b.Stopped {
			holds.Badge = &chip{Class: toneBad, Text: "is stopped or needs a person"}
		}
		t.Rows = append(t.Rows, p.about(t.Name, b.ID, b.Title, b.Step, b.Since, holds, field{Label: "Holds back", Text: holds.Text}))
	}
	return t
}

func (p page) LetIn() table {
	t := p.table("above", "No story was let in above the limit.", "Story", "ID", "Step", "Why", "Since")
	var shown []engine.Above
	shown, t.part = cut(p.Status.Next.Above, some, p.query, t.Name)
	t.part.query = t.query
	for _, a := range shown {
		why, _ := shorten(a.Reason, glimpse)
		t.Rows = append(t.Rows, p.about(t.Name, a.ID, a.Title, a.Step, a.At, cell{Text: why}, field{Label: "Why", Text: a.Reason}))
	}
	return t
}

func (p page) about(list, id, title, step string, since time.Time, says cell, whole field) row {
	r := p.row(list+"-"+id, cmp.Or(title, id))
	r.Cells = append(r.Cells, cell{Class: "id", Href: p.Story(id), Text: id}, badge("", step), says, p.age(since))
	if r.Open {
		r.Fields = []field{whole, {Label: "Workflow", Text: p.state.Items[id].Workflow}, {Label: "Since", At: since}}
	}
	return r
}

func (p page) Queues() table { return p.Held(p.Status.Queues) }

func (p page) Held(lines []line) table {
	t := p.table("queues", "No queue holds anything.", "Queue", "What", "Carries")
	for _, l := range lines {
		r := p.row("queue-"+l.Queue, l.Queue)
		what, _ := shorten(l.What, glimpse)
		r.Cells = append(r.Cells, cell{Text: what}, cell{Text: fmt.Sprint(len(l.Carries))})
		if r.Open {
			held := field{Label: "Carries"}
			var shown []engine.Carried
			shown, held.part = cut(l.Carries, some, p.query, "carried")
			held.part.query = maps.Clone(t.query)
			held.part.query.Set("open", r.Key)
			held.at = "#" + url.PathEscape(r.Key)
			for _, c := range shown {
				held.List = append(held.List, point{Href: p.Story(c.Item), Text: p.Title(c.Item)})
			}
			r.Fields = []field{{Label: "What", Text: l.What}, held}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

type machine struct {
	cloud.Host
	Called  string
	Short   string
	Program cloud.Compared
	Runs    []line
	Remote  *engine.RemoteRun
}

type agent struct {
	cloud.Agent
	On []cloud.Agent
}

func machines(hosts []cloud.Host, runs []line, state engine.State) (all []machine) {
	shown, shorts := map[string]bool{}, cloud.Shorts(hosts)
	for _, h := range hosts {
		r := state.Remotes[h.Remote()]
		if r != nil && !r.Ended.IsZero() {
			continue
		}
		if r != nil {
			shown[r.ID] = true
		}
		m := machine{Host: h, Called: cloud.NameOf(hosts, h.ID), Short: shorts[h.ID], Program: h.Compared(hosts), Remote: r}
		for _, run := range runs {
			if !h.Gone && run.Worker == h.Worker() && !slices.ContainsFunc(m.Runs, func(l line) bool { return l.Item == run.Item }) {
				m.Runs = append(m.Runs, run)
			}
		}
		all = append(all, m)
	}
	for _, r := range state.OpenRemotes() {
		if !shown[r.ID] {
			all = append(all, machine{Called: r.ID, Short: r.ID, Remote: r})
		}
	}
	return all
}

func agents(hosts []cloud.Host, now time.Time) (all []agent) {
	var from cloud.Host
	for _, h := range hosts {
		if h.Agents != nil && (from.Agents == nil || h.Prime || !from.Prime && h.Seen.After(from.Seen)) {
			from = h
		}
	}
	for _, a := range from.Agents {
		shown := agent{Agent: a}
		for _, h := range hosts {
			shown.On = append(shown.On, state(h, a, now))
		}
		all = append(all, shown)
	}
	return all
}

func (p page) Machines() table {
	t := p.table("machines", "No machine has been seen yet.", "Machine", "Role", "Now", "Places", "Last seen")
	prime, _ := cloud.PrimeOf(p.Hosts)
	for _, h := range machines(p.Hosts, p.Status.Runs, p.state) {
		r := p.row(h.key(), h.Called)
		var notes []string
		if h.Short != h.Called {
			notes = append(notes, h.Short)
		}
		if runs, of := h.Host.Runs(), prime.Runs(); runs != nil && of != nil && runs.Version != of.Version {
			notes = append(notes, strings.TrimPrefix(runs.Version, "v"))
		}
		if on := h.Remote; on != nil {
			about := fmt.Sprintf("remote %s %s, runs for %s", on.Name, on.ID, on.Ran(p.now))
			if h.ID == 0 {
				about = fmt.Sprintf("remote %s, runs for %s", on.Name, on.Ran(p.now))
			}
			notes = append(notes, about)
		}
		r.Cells[0].Note = strings.Join(notes, ", ")
		role, now, places := badge("", "worker"), badge(toneOff, "idle"), none
		if h.Prime {
			role = badge(toneGood, "prime")
		}
		switch {
		case h.Gone:
			now = badge(toneBad, "gone")
		case len(h.Runs) != 0:
			now = badge(toneGood, "works")
		case h.Remote != nil && !h.Remote.Ending.IsZero():
			now = badge(toneSome, "being stopped")
		case h.ID == 0:
			now = badge(toneSome, "coming")
		case h.Cannot() != "":
			now = badge(toneBad, "cannot work")
		}
		if n := h.Places(); n != 0 {
			places = fmt.Sprint(n)
		}
		last := p.age(h.Seen)
		last.Seen = h.ID
		r.Cells = append(r.Cells, role, now, cell{Text: fmt.Sprintf("%d / %s", len(h.Runs), places)}, last)
		if r.Open {
			r.Fields = p.machine(h)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) remote(r *engine.RemoteRun) []field {
	if r == nil {
		return nil
	}
	return []field{{Label: "Remote", Text: r.Name + " " + r.ID + " " + r.Says()}, {Label: "Started by", Text: r.By}, {Label: "Started", At: r.Started},
		{Label: "Runs for", Text: r.Ran(p.now)}, {Label: "Why", Text: r.Reason}}
}

func (p page) machine(h machine) []field {
	if h.ID == 0 {
		return p.remote(h.Remote)
	}
	runs := h.Program
	var works []point
	for _, l := range h.Runs {
		works = append(works, point{p.Story(l.Item), cmp.Or(l.Title, l.Item), l.Step})
	}
	version, load := []point{{Text: runs.Program}}, "not reported"
	if runs.Differs {
		version = append(version, point{Text: "differs from the prime"})
	}
	if runs.Stays != "" {
		version = append(version, point{Text: runs.Stays})
	}
	if l := h.Load(); l != nil {
		load = l.Measured()
	}
	if len(works) == 0 {
		works = []point{{Text: "nothing"}}
	}
	signed := h.Signed
	if h.Principal != "" {
		signed = h.Principal + " (" + signed + ")"
	}
	fields := append(p.remote(h.Remote), []field{{Label: "Signed in by", Text: signed}, {Label: "Version", List: version}, {Label: "Load", Text: load}, {Label: "Works on", List: works}}...)
	var less []point
	for _, why := range append([]string{runs.Unread}, h.TakesLess()...) {
		if why != "" {
			less = append(less, point{Text: why})
		}
	}
	if len(less) != 0 {
		fields = append(fields, field{Label: "Takes less", List: less})
	}
	if h.HandedBack {
		fields = append(fields, field{Label: "Role", Text: "handed the role back"})
	}
	return append(fields, field{Label: "Last seen", At: h.Seen, Seen: h.ID})
}

func (p page) Agents() table {
	t := p.table("agents", "No agent is known yet.", "Agent", "Program", "Model", "Fallback", "State")
	for _, a := range agents(p.Hosts, p.now) {
		r := p.row("agent-"+a.Name, a.Name)
		found, serving := map[string]int{}, 0
		for i, h := range p.Hosts {
			on := a.On[i]
			if h.Serves && !h.Gone && h.Cannot() == "" {
				serving++
				found[on.State]++
			}
			if r.Open {
				r.Fields = append(r.Fields, p.agent(h, on))
			}
		}
		all := badge(toneOff, "not checked yet")
		switch works := found[cloud.Working]; {
		case works != 0 && works == serving:
			all = badge(toneGood, "works")
		case works != 0:
			all = badge(toneSome, "works on some")
		case found[cloud.AtLimit] != 0:
			all = badge(toneSome, "at its limit")
		case found[cloud.Failing] != 0:
			all = badge(toneBad, "fails")
		}
		model := cell{Text: a.Model}
		if a.Effort != "" {
			model.Note = "effort " + a.Effort
		}
		r.Cells = append(r.Cells, cell{Text: a.Program}, model, cell{Text: cmp.Or(a.Fallback, none)}, all)
		t.Rows = append(t.Rows, r)
	}
	return t
}

func state(h cloud.Host, a cloud.Agent, now time.Time) cloud.Agent {
	i := slices.IndexFunc(h.Agents, func(n cloud.Agent) bool { return n.Name == a.Name })
	if i < 0 {
		return cloud.Agent{State: cloud.Unchecked}
	}
	n := h.Agents[i]
	if h.Gone || n.Program != a.Program || n.Model != a.Model || n.State == cloud.AtLimit && !n.Until.After(now) ||
		n.State != cloud.AtLimit && n.Effort != "" && a.Effort != "" && n.Effort != a.Effort {
		return cloud.Agent{State: cloud.Unchecked, Checked: n.Checked}
	}
	return n
}

func (p page) agent(h cloud.Host, on cloud.Agent) field {
	f := field{Label: cloud.NameOf(p.Hosts, h.ID)}
	switch {
	case h.Gone:
		f.Text = "the machine is gone"
	case h.Cannot() != "":
		f.Text = "the machine cannot work"
	case !h.Serves:
		f.Text = "its serve does not run"
	case on.State == cloud.Unchecked && on.Checked.IsZero():
		f.Text = "not checked yet"
	default:
		f.Text = cmp.Or(map[string]string{cloud.Working: "works", cloud.Failing: "fails"}[on.State], on.State)
		if !on.Until.IsZero() {
			f.Text += " until " + on.Until.UTC().Format("2006-01-02 15:04") + " UTC"
		}
		if on.Reason != "" {
			f.Text += ": " + on.Reason
		}
	}
	if !on.Checked.IsZero() {
		f.Text += ", checked"
		f.At, f.Age = on.Checked, age(p.now.Sub(on.Checked))
	}
	return f
}

func (p page) age(at time.Time) cell {
	c := cell{Class: "updated", Text: none}
	if !at.IsZero() {
		c.Text, c.Ago, c.Age = "", at, age(p.now.Sub(at))
	}
	return c
}

func age(d time.Duration) string {
	s := max(0, int(d.Seconds()))
	switch m, h := s/60, s/3600; {
	case h >= 24:
		return fmt.Sprintf("%dd %dh", h/24, h%24)
	case h != 0:
		return fmt.Sprintf("%dh %dm", h, m%60)
	case m != 0:
		return fmt.Sprintf("%dm %ds", m, s%60)
	}
	return fmt.Sprintf("%ds", s)
}

func hours(d engine.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func sentence(i engine.Intake) string {
	stories, wait := "stories", "wait"
	if i.Waiting == 1 {
		stories, wait = "story", "waits"
	}
	text := fmt.Sprintf("%d %s %s to start, and at most %d may. %d finished in the last %s.", i.Waiting, stories, wait, i.Limit, i.Finished, hours(i.Window))
	if i.OnHold != 0 {
		text += fmt.Sprintf(" On hold: %d.", i.OnHold)
	}
	return text
}

type lit struct {
	Level  string
	Blocks string
}

func (l load) level(items int) string {
	switch {
	case l.Over != 0 && items >= l.Over:
		return "over"
	case l.Busy != 0 && items >= l.Busy:
		return "busy"
	}
	return "normal"
}

func (l load) Meter() (all []lit) {
	places := max(l.Full, l.Items)
	blocks, on := min(places, lights), l.Items
	if places > lights {
		on = l.Items * lights / places
		if l.Items != 0 {
			on = max(on, 1)
		}
	}
	for n := range blocks {
		level := "dim"
		switch {
		case n+1 == on:
			level = l.State
		case n < on:
			level = l.level((n + 1) * places / blocks)
		}
		if last := len(all) - 1; last >= 0 && all[last].Level == level {
			all[last].Blocks += light
		} else {
			all = append(all, lit{level, light})
		}
	}
	return all
}
