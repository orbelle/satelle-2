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
	free    = "\u2591"
	none    = "—"
	glimpse = 120

	noMachine = "No machine has been seen yet."

	toneGood = "tone-running"
	toneSome = "tone-waiting"
	toneBad  = "tone-held"
	toneOff  = "tone-parked"
)

type table struct {
	Name  string
	Form  string
	Class string
	Heads []string
	Over  []over
	Tells []column
	Rows  []row
	Empty string
	query url.Values
	part
}

type row struct {
	Key      string
	Value    string
	Cells    []cell
	Open     bool
	Quiet    bool
	Stand    *stand
	Slots    []slot
	Fields   []field
	Within   *table
	Leads    point
	Actions  []*action
	Sent     []sent
	Do       []form
	Member   *member
	Messages *messages
	Settings []settings
}

type cell struct {
	Class   string
	ID      string
	Turn    string
	Href    string
	Text    string
	Alert   string
	Tone    string
	Carries int
	Waits   string
	Says    string
	Badge   *chip
	Chips   []chip
	Names   [][]chip
	Lights  []lit
	Bar     []stretch
	Ago     time.Time
	Age     string
	Seen    int64
	Label   string
	Was     *before
	Clear   *clearing
}

type field struct {
	Label string
	Class string
	Text  string
	More  string
	Copy  string
	Names [][]chip
	Chips []chip
	At    time.Time
	Age   string
	Seen  int64
	List  []point
	part
}

type point struct {
	Href  string
	Text  string
	Note  string
	Chips []chip
}

func (t table) Keeps() (kept []chip) {
	for _, name := range slices.Sorted(maps.Keys(t.query)) {
		kept = append(kept, chip{Name: name, Value: t.query.Get(name)})
	}
	return kept
}

func (p page) table(name, empty string, heads ...string) table {
	t := table{Name: name, Form: "list-" + name, Heads: heads, Empty: empty, query: url.Values{}}
	for _, name := range []string{"actions", "running", "coming", "page", "ended", "days", "cleared"} {
		if value := p.query.Get(name); value != "" {
			t.query.Set(name, value)
		}
	}
	return t
}

func (p page) row(key, name string) row {
	return row{Key: key, Value: key, Open: slices.Contains(p.query["open"], key), Cells: []cell{{Class: "says", Turn: name}}}
}

func badge(tone, text string) cell { return cell{Badge: &chip{Class: tone, Text: text}} }

func (t *table) lists(heads []string) { t.Class, t.Heads = "placed", heads }

func (p page) Held(lines []line) table {
	var all []placed
	for _, l := range lines {
		e, _ := p.entry(queueKey(l.Queue))
		all = append(all, e)
	}
	return p.entries(table{Name: "queues", Form: finds, query: p.Content.(*list).query}, "", all)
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

func (m machine) state() cell {
	switch {
	case m.Gone:
		return badge(toneBad, "gone")
	case len(m.Runs) != 0:
		return badge(toneGood, "works")
	case m.Remote != nil && !m.Remote.Ending.IsZero():
		return badge(toneSome, "being stopped")
	case m.ID == 0:
		return badge(toneSome, "coming")
	case m.Cannot() != "":
		return badge(toneBad, "cannot work")
	}
	return badge(toneOff, "idle")
}

func (m machine) places() cell {
	c := cell{Class: "places", Text: none}
	if m.Load() == nil {
		return c
	}
	places := m.Places()
	c.Text = fmt.Sprintf("%d / %d", len(m.Runs), places)
	c.Lights = load{Items: min(len(m.Runs), places), Full: places, State: "normal"}.Meter()
	for i, l := range c.Lights {
		if l.Level == "dim" {
			c.Lights[i] = lit{"free", strings.ReplaceAll(l.Blocks, light, free)}
		}
	}
	return c
}

func (m machine) whose() string {
	if m.Principal == "" {
		return ""
	}
	return "of " + m.Principal
}

func (m machine) takes() string {
	number, most, limit, ok := m.Takes()
	if !ok {
		return ""
	}
	says := fmt.Sprintf("takes %d of %d", number, most)
	if limit != "" {
		says += ", limited by " + limit
	}
	return says
}

func (m machine) alias() string {
	if m.Short == m.Called && m.Given() != m.Short {
		return none
	}
	return m.Short
}

func (p page) Machines() table {
	t := p.table("machines", noMachine, "Machine", "Alias", "Dynamic", "Most stories", "Whose", "Version", "Role", "Places", "Last seen")
	t.Class = "seen"
	for _, m := range machines(p.Hosts, p.Status.Runs, p.state) {
		r := p.row(m.key(), m.Called)
		dynamic, most := p.running(m)
		r.Cells = append(r.Cells, cell{Class: "alias", Text: m.alias()}, cell{Class: "dynamic", Label: "dynamic", Text: dynamic}, cell{Class: "most", Label: "most stories", Text: most}, cell{Class: "whose", Text: cmp.Or(m.whose(), none)})
		r.Cells = append(r.Cells, p.facts(m)...)
		if r.Open {
			r.Settings = p.settingsOf(m)
			r.Leads = point{Href: p.Base + atStatus + "?" + url.Values{"open": {r.Key}}.Encode() + "#" + url.PathEscape(r.Key), Text: "Its status"}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) Remotes() table {
	t := p.table("remotes", "No remote is applied.", "Remote", "State", "Machines", "Limit")
	t.Class = "remotes"
	for _, s := range p.Content.(plant).Remotes {
		state, limit := "off", "not set"
		if s.On {
			state = "on"
		}
		if s.Most != 0 {
			limit = fmt.Sprint(s.Most)
		}
		r := p.row("remote-"+s.Name, s.Name)
		r.Cells = append(r.Cells, cell{Class: "state", Label: "state", Text: state}, cell{Class: "there", Label: "machines", Text: fmt.Sprint(s.Open)}, cell{Class: "limit", Label: "limit", Text: limit})
		if r.Open {
			r.Settings = p.settingsOfRemote(r.Key, s)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) plants(all []machine) table {
	t := p.table("machines", noMachine, "Machine", "Version", "Role", "Places", "Last seen")
	t.Class = "seen standing"
	for _, h := range all {
		r := p.row(h.key(), h.Short)
		r.Cells[0].Says = strings.Join(slices.DeleteFunc([]string{h.whose(), h.takes()}, func(s string) bool { return s == "" }), ", ")
		r.Cells = append(r.Cells, p.facts(h)...)
		if r.Open {
			r.Fields = p.machine(h)
			if h.ID != 0 {
				r.Leads = point{Href: p.search(ofMachine, h.Called), Text: "Its stories"}
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) facts(m machine) []cell {
	version, role := none, badge("", m.Duty())
	if runs := m.Host.Runs(); runs != nil {
		version = strings.TrimPrefix(runs.Version, "v")
	}
	if m.Prime {
		role = badge(toneGood, "prime")
	}
	role.Class, role.Label = "role", "role"
	last := p.age(m.Seen)
	last.Seen = m.ID
	return []cell{{Class: "version", Text: version}, role, m.places(), last}
}

func (p page) remote(r *engine.RemoteRun) []field {
	if r == nil {
		return nil
	}
	return []field{{Label: "Remote", Text: r.Name + " " + r.ID + " " + r.Says()}, {Label: "Started by", Text: r.By}, {Label: "Started", At: r.Started},
		{Label: "Runs for", Text: r.Ran(p.now)}, {Label: "Why", Text: r.Reason}}
}

func (p page) machine(h machine) []field {
	fields := []field{{Label: "State", Text: h.state().Badge.Text}}
	if h.ID == 0 {
		return append(fields, p.remote(h.Remote)...)
	}
	if h.Short != h.Called {
		fields = append(fields, field{Label: "Name", Text: h.Called})
	}
	runs := h.Program
	var works []point
	for _, l := range h.Runs {
		works = append(works, point{Href: p.Story(l.Item), Text: cmp.Or(l.Title, l.Item), Chips: []chip{p.stopped(p.state.Items[l.Item], p.linked(p.state.Items[l.Item], ofStep, l.Step))}})
	}
	version := []point{{Text: runs.Program}}
	if runs.Differs {
		version = append(version, point{Text: "differs from the prime"})
	}
	if runs.Stays != "" {
		version = append(version, point{Text: runs.Stays})
	}
	if len(works) == 0 {
		works = []point{{Text: "nothing"}}
	}
	signed := h.Signed
	if h.Principal != "" {
		signed = h.Principal + " (" + signed + ")"
	}
	fields = append(append(fields, p.remote(h.Remote)...), []field{{Label: "Signed in by", Text: signed}, {Label: "Does", Text: h.DoesNow()}, {Label: "Version", List: version}}...)
	if takes := h.takes(); takes != "" {
		fields = append(fields, field{Label: "Places", Text: takes})
	}
	fields = append(fields, field{Label: "Load", Text: h.measured()}, field{Label: "Works on", List: works})
	if less := h.less(); len(less) != 0 {
		fields = append(fields, field{Label: "Takes less", List: less})
	}
	if h.HandedBack {
		fields = append(fields, field{Label: "Role", Text: "handed the role back"})
	}
	return append(fields, field{Label: "Last seen", At: h.Seen, Seen: h.ID})
}

func (m machine) measured() string {
	if l := m.Load(); l != nil {
		return l.Measured()
	}
	return "not reported"
}

func (m machine) less() (all []point) {
	for _, why := range append([]string{m.Program.Unread}, m.TakesLess()...) {
		if why != "" {
			all = append(all, point{Text: why})
		}
	}
	return all
}

func (p page) Agents() table { return p.crew(agents(p.Hosts, p.now)) }

func (p page) crew(all []agent) table {
	t := p.table("agents", "No agent is known yet.", "Agent", "State", "Machines", "Program", "Model")
	t.Class = "crew"
	for _, a := range all {
		r := p.row("agent-"+a.Name, a.Name)
		if r.Open {
			r.Fields = []field{{Label: "Effort", Text: cmp.Or(a.Effort, none)}, {Label: "Fallback", Text: cmp.Or(a.Fallback, none)}}
			r.Leads = point{Href: p.search(ofAssignee, a.Name), Text: "Its stories"}
		}
		found, serving, on := map[string]int{}, 0, cell{Class: "on"}
		for i, h := range p.Hosts {
			if h.Serves && !h.Gone && h.Cannot() == "" {
				serving++
				found[a.On[i].State]++
			}
			if !h.Gone && slices.ContainsFunc(h.Agents, func(n cloud.Agent) bool { return n.Name == a.Name }) {
				on.Names = append(on.Names, []chip{p.called(ofMachine, cloud.NameOf(p.Hosts, h.ID), cloud.Shorts(p.Hosts)[h.ID])})
			}
			if r.Open {
				r.Fields = append(r.Fields, p.agent(h, a.On[i]))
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
		all.Class, all.Label = "state", "state"
		if on.Label = ofMachine.name(); len(on.Names) == 0 {
			on.Text, on.Label = none, ""
		}
		r.Cells = append(r.Cells, all, on, cell{Text: a.Program}, cell{Text: a.Model})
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
