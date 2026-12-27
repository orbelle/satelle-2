package pages

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	lights  = 15
	light   = "\u2588"
	free    = "\u2591"
	none    = "—"
	glimpse = 120

	unchecked = "unchecked"

	noMachine = "No machine has been seen yet."

	toneGood = "tone-running"
	toneSome = "tone-waiting"
	toneBad  = "tone-held"
	toneOff  = "tone-parked"
)

type table struct {
	Name   string
	Class  string
	Heads  []string
	Listed bool
	Over   []over
	Tells  []column
	Rows   []row
	Empty  string
	query  url.Values
	part
}

type row struct {
	Key   string
	Value string
	Cells []cell
	Quiet bool
	path  string
}

type cell struct {
	Class  string
	ID     string
	Href   string
	Text   string
	Alert  string
	Tone   string
	Title  string
	Cue    string
	Found  string
	Badge  *chip
	Chips  []chip
	Names  [][]chip
	Lights []lit
	Bar    []stretch
	Ago    time.Time
	Age    string
	Seen   int64
	Label  string
	Was    *before
}

type deed struct {
	Action  string
	Token   string
	Fields  []chip
	Button  string
	Label   string
	Follows string
}

type field struct {
	Label string
	Class string
	Text  string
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

func (p page) table(name, empty string, heads ...string) table {
	t := table{Name: name, Heads: heads, Empty: empty, query: url.Values{}}
	for _, name := range []string{"actions", "running", "coming", "page", "ended", "days", "cleared"} {
		if value := p.query.Get(name); value != "" {
			t.query.Set(name, value)
		}
	}
	return t
}

func (p page) row(key, path, name string) row {
	return row{Key: key, Value: key, path: path, Cells: []cell{{Class: "says", Title: name, Href: p.link(path)}}}
}

func badge(tone, text string) cell { return cell{Badge: &chip{Class: tone, Text: text}} }

func (p page) Held(lines []line) table {
	var all []placed
	for _, l := range lines {
		e, _ := p.entry(queueKey(l.Queue))
		all = append(all, e)
	}
	return p.entries(table{Name: "queues", query: p.Content.(*list).query}, all)
}

type machine struct {
	query.Machine
	Program cloud.Compared
	Runs    []line
}

func machines(hosts []cloud.Host, runs []line, state engine.State) (all []machine) {
	for _, of := range query.Machines(hosts, state) {
		m := machine{Machine: of, Program: of.Compared(hosts)}
		if of.ID == 0 {
			m.Program = cloud.Compared{}
		}
		for _, run := range runs {
			if of.ID == 0 || m.Gone || run.Worker != m.Worker() {
				continue
			}
			if i := slices.IndexFunc(m.Runs, func(l line) bool { return l.Item == run.Item }); i < 0 {
				m.Runs = append(m.Runs, run)
			} else if m.Runs[i].NoPlace {
				m.Runs[i] = run
			}
		}
		all = append(all, m)
	}
	return all
}

func (p page) machineOf(m query.Machine) machine {
	return machine{Machine: m, Program: m.Compared(p.Hosts)}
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
	places, taken := m.Places(), 0
	for _, run := range m.Runs {
		if !run.NoPlace {
			taken++
		}
	}
	c.Text = fmt.Sprintf("%d / %d", taken, places)
	on := scaled(min(taken, places), places)
	if on != 0 {
		c.Lights = append(c.Lights, lit{"normal", strings.Repeat(light, on)})
	}
	if off := min(places, lights) - on; off != 0 {
		c.Lights = append(c.Lights, lit{"free", strings.Repeat(free, off)})
	}
	return c
}

func (m machine) takes() string {
	number, most, _, ok := m.Takes()
	if !ok {
		return ""
	}
	return fmt.Sprintf("takes %d of %d", number, most)
}

func (m machine) alias() string {
	if m.Short == m.Called && m.Given() != m.Short {
		return none
	}
	return m.Short
}

func checked(h cloud.Host) (word string, c *cloud.Check) {
	c = h.Check()
	switch {
	case h.Gone:
		return "gone", nil
	case c == nil:
		return unchecked, nil
	case c.State == cloud.CheckPassed || c.State == cloud.CheckAgain:
		return cloud.CheckPassed, c
	case c.State == cloud.CheckFailed:
		return cloud.CheckFailed, c
	}
	return unchecked, nil
}

func (m machine) check() field {
	word, c := checked(m.Host)
	f := field{Label: "Check", Text: word}
	if c == nil {
		return f
	}
	if f.At = c.At; !c.At.IsZero() {
		f.Text += " at "
	}
	for _, part := range c.Parts {
		result := cloud.CheckFailed
		switch {
		case part.Passed:
			result = cloud.CheckPassed
		case part.Due && part.Why == "":
			result = unchecked
		}
		f.List = append(f.List, point{Text: part.Name + ": " + result, Note: part.Why})
	}
	return f
}

func (p page) Machines() table {
	t := p.table("machines", noMachine, "Machine", "Alias", "Max stories", "Version", "Role", "Status", "Places", "Last seen")
	t.Class = "seen"
	for _, m := range machines(p.Hosts, p.Status.Runs, p.state) {
		r := p.row(m.key(), viewAt(atMachines, m.key()), m.Called)
		check, _ := checked(m.Host)
		tags := []chip{{Key: "check", Text: check}}
		if kind := p.machineType(m); kind != none {
			tags = append(tags, chip{Key: "type", Text: kind})
		}
		r.Cells = append(r.Cells, cell{Class: "alias", Text: m.alias()}, cell{Class: "most", Label: "max stories", Text: p.stories(m)})
		r.Cells = append(r.Cells, p.facts(m, tags...)...)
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
		key := kindRemote + "-" + s.Name
		r := p.row(key, viewAt(atMachines, key), s.Name)
		r.Cells = append(r.Cells, cell{Class: "state", Label: "state", Text: state}, cell{Class: "there", Label: "machines", Text: fmt.Sprint(s.Open)}, cell{Class: "limit", Label: "limit", Text: limit})
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) plants(all []machine) table {
	t := p.table("machines", noMachine, "Machine", "Version", "Role", "Status", "Places", "Last seen")
	t.Class = "seen standing"
	for _, h := range all {
		r := p.row(h.key(), viewAt(atMachines, h.key()), h.Short)
		r.Cells = append(r.Cells, p.facts(h)...)
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) showMachine(v *item, m machine) {
	v.Title, v.Fields, v.Settings = m.Called, p.machine(m), p.settingsOf(m)
	if m.ID != 0 {
		v.Leads = point{Href: p.search(ofMachine, m.Called), Text: "Its stories"}
		v.Remove = p.removal(m)
	}
}

func (p page) facts(m machine, more ...chip) []cell {
	version, roles := none, "everything"
	if runs := m.Host.Runs(); runs != nil {
		version = strings.TrimPrefix(runs.Version, "v")
	}
	if named, _, _ := p.canRun(m); len(named) != 0 {
		roles = strings.Join(named, ", ")
	}
	status := cell{Class: "status", Label: "status", Chips: more}
	if m.Prime {
		status.Chips = append([]chip{{Key: "status", Text: "active"}}, more...)
	} else if !m.TakesAny() {
		status.Chips = append(status.Chips, chip{Key: "does", Text: m.Duty()})
	}
	last := p.age(m.Seen)
	last.Seen = m.ID
	return []cell{{Class: "version", Text: version}, {Class: "role", Label: "role", Text: roles}, status, m.places(), last}
}

func (p page) canRun(m machine) (roles, unknown []string, from string) {
	if roles, unknown = p.applied.CanRun(m.Host.Machine, nil); len(roles) != 0 {
		return roles, unknown, engine.MachinesFile
	}
	if roles, unknown = p.applied.CanRun(m.Host.Machine, m.Host.CanRun()); len(roles) != 0 {
		return roles, unknown, "its start"
	}
	return nil, nil, ""
}

func (p page) runs(m machine) string {
	roles, unknown, from := p.canRun(m)
	if len(roles) == 0 {
		return "everything: neither " + engine.MachinesFile + " nor its start names a role"
	}
	text := strings.Join(roles, ", ") + ", from " + from
	if len(unknown) != 0 {
		text += ". It gets no work: the workflows do not list " + strings.Join(unknown, ", ")
	}
	return text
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
		return append(append(fields, p.remote(h.Remote)...), h.check())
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
		version = append(version, point{Text: "differs from the orchestrator"})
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
	if fields = append(append(fields, p.remote(h.Remote)...), h.check()); signed != "" {
		fields = append(fields, field{Label: "Signed in by", Text: signed})
	}
	primacy := h.primacy()
	if h.HandedBack {
		primacy += "; it handed the role back"
	}
	fields = append(fields, []field{{Label: "Does", Text: h.DoesNow()}, {Label: "Orchestrator", Text: primacy}, {Label: "Role", Text: p.runs(h)}, {Label: "Version", List: version}}...)
	if takes := h.takes(); takes != "" {
		fields = append(fields, field{Label: "Places", Text: takes})
	}
	fields = append(fields, field{Label: "Load", Text: h.measured()}, field{Label: "Works on", List: works})
	if less := h.less(); len(less) != 0 {
		fields = append(fields, field{Label: "Takes less", List: less})
	}
	return append(fields, field{Label: "Last seen", At: h.Seen, Seen: h.ID})
}

func (m machine) primacy() string {
	const only = ": only a machine that does lead can"
	switch {
	case m.Prime && m.Leads():
		return "it is the orchestrator now"
	case m.Prime:
		return "it is the orchestrator now, and cannot become it again" + only
	case m.Leads():
		return "it can become the orchestrator"
	}
	return "it cannot become the orchestrator" + only
}

func (m machine) measured() string {
	if l := m.Load(); l != nil {
		return l.Measured() + "; " + m.HeldBack()
	}
	return "not reported"
}

func (m machine) less() (all []point) {
	for _, why := range append([]string{m.Program.Unread}, m.TakesLess()...) {
		if why != "" {
			all = append(all, point{Text: why})
		}
	}
	_, c := checked(m.Host)
	for _, lack := range cloud.WithoutParts(m.Lacks(), c) {
		all = append(all, point{Text: fmt.Sprintf("it has not got %s: %s", lack.What, lack.Why)})
	}
	return all
}

func (p page) Agents() table { return p.crew(query.Agents(p.Hosts, p.now)) }

func (p page) crew(all []query.Agent) table {
	t := p.table("agents", "No agent is known yet.", "Agent", "State", "Machines", "Program", "Model")
	t.Class = "crew"
	for _, a := range all {
		r, on := p.row(agentKey(a.Name), viewAt(atAgents, agentKey(a.Name)), a.Name), cell{Class: "on"}
		for _, h := range p.Hosts {
			if !h.Gone && slices.ContainsFunc(h.Agents, func(n cloud.Agent) bool { return n.Name == a.Name }) {
				on.Names = append(on.Names, []chip{p.called(ofMachine, cloud.NameOf(p.Hosts, h.ID), cloud.Shorts(p.Hosts)[h.ID])})
			}
		}
		all := p.over(a)
		all.Class, all.Label = "state", "state"
		if on.Label = ofMachine.name(); len(on.Names) == 0 {
			on.Text, on.Label = none, ""
		}
		r.Cells = append(r.Cells, all, on, cell{Text: a.Program}, cell{Text: a.Model})
		t.Rows = append(t.Rows, r)
	}
	return t
}

func agentKey(name string) string { return kindAgent + "-" + name }

func (p page) over(a query.Agent) cell {
	found, serving, stood := map[string]int{}, 0, 0
	for i, h := range p.Hosts {
		if h.Serves && !h.Gone && h.Cannot() == "" {
			serving++
			found[a.On[i].State]++
			if a.StandIns[i] != "" {
				stood++
			}
		}
	}
	switch works := found[cloud.Working]; {
	case works != 0 && works == serving:
		return badge(toneGood, "works")
	case works != 0:
		return badge(toneSome, "works on some")
	case stood != 0 && stood == found[cloud.Failing]:
		return badge(toneSome, "fallback does its work")
	case found[cloud.AtLimit] != 0:
		return badge(toneSome, "at its limit")
	case found[cloud.Failing] != 0:
		return badge(toneBad, "fails")
	}
	return badge(toneOff, "not checked yet")
}

func (p page) showAgent(v *item, a query.Agent) {
	v.Title, v.Leads = a.Name, point{Href: p.search(ofAssignee, a.Name), Text: "Its stories"}
	v.Fields = filledIn(field{Label: "State", Text: p.over(a).Badge.Text}, field{Label: "Program", Text: a.Program}, field{Label: "Model", Text: a.Model},
		field{Label: "Effort", Text: a.Effort}, field{Label: "Fallback", Text: a.Fallback})
	for i, h := range p.Hosts {
		v.Fields = append(v.Fields, p.agent(h, a.On[i], a.StandIns[i]))
	}
}

func filledIn(fields ...field) []field {
	return slices.DeleteFunc(fields, func(f field) bool {
		return f.Text+f.Copy == "" && f.At.IsZero() && len(f.Names)+len(f.Chips)+len(f.List) == 0
	})
}

func (p page) agent(h cloud.Host, on cloud.Agent, standIn string) field {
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
		if standIn != "" {
			f.Text = "its fallback " + standIn + " does its work here"
		}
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

func scaled(n, top int) int {
	if n == 0 || top <= lights {
		return n
	}
	return max(n*lights/top, 1)
}
