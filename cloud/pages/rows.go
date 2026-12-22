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
	lights = 15
	light  = "\u2588"
	none   = "—"
	untold = "not told"
)

type table struct {
	First string
	Empty string
	Rows  []row
	part
}

type row struct {
	Key    string
	To     string
	Open   bool
	Kind   string
	Name   string
	Note   string
	Link   string
	Cells  []cell
	Detail []cell
}

type cell struct {
	Label string
	Text  string
	Badge string
	Tone  string
	Chips []string
	Age   string
	At    time.Time
	List  []point
	part
}

type point struct {
	Href string
	Text string
	Note string
}

func (v *view) row(kind, key, name string) row {
	kind = strings.ToLower(kind)
	r := row{Key: kind + "-" + key, Kind: kind, Name: name}
	q := maps.Clone(v.query)
	r.Open = q.Get("open") == r.Key
	q.Del("open")
	q.Del("carried")
	if !r.Open {
		q.Set("open", r.Key)
	}
	r.To = (&url.URL{ForceQuery: true, RawQuery: q.Encode(), Fragment: r.Key}).String()
	return r
}

func (v *view) stories(items []*engine.Item) table {
	t := table{First: "Story", Empty: "No story fits."}
	for _, it := range items {
		r := v.row(t.First, it.ID, cmp.Or(it.Title, it.ID))
		r.Link = v.story(it.ID)
		if it.Title != "" {
			r.Note = it.ID
		}
		r.Cells = []cell{{Label: "Step", Badge: it.Step}, {Label: "Category", Text: it.Category}, {Label: "Tags", Chips: it.Tags},
			{Label: "Repository", Text: it.Repository}, {Label: "Workflow", Text: it.Workflow}}
		if r.Open {
			for _, l := range slices.Concat(v.status.Runs, v.status.Waits, v.status.Person) {
				if l.Item != it.ID {
					continue
				}
				now := cell{Label: "Now", Text: l.What, At: l.Since}
				if l.Worker != "" {
					now.Text += " on " + v.on(l.Worker)
				}
				if !l.Since.IsZero() {
					now.Text += ", since"
				}
				r.Detail = append(r.Detail, now)
			}
			if len(it.Carries) != 0 {
				r.Detail = append(r.Detail, v.carries("Carries", r.Key, it.Carries))
			}
			r.Detail = append(r.Detail, cell{Label: "Last move", Text: cmp.Or(it.Last.Reason, none)}, cell{Label: "Revision", Text: cmp.Or(it.Revision.ID, none)})
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (v *view) carries(label, key string, all []engine.Carried) cell {
	c := cell{Label: label}
	var shown []engine.Carried
	shown, c.part = cut(all, some, v.query, "carried")
	c.at = "#" + key
	for _, held := range shown {
		c.List = append(c.List, point{Href: v.story(held.Item), Text: v.title(held.Item)})
	}
	return c
}

func (v *view) work(kind, empty string, lines []line) table {
	t := table{First: "Story", Empty: empty}
	shown, p := cut(lines, some, v.query, kind+"s")
	t.part = p
	for _, l := range shown {
		key := l.Item
		if l.Gate != "" {
			key = fmt.Sprintf("%s-%s-%d", l.Item, l.Gate, l.Part)
		}
		r := v.row(kind, key, cmp.Or(l.Title, l.Item))
		r.Link = v.story(l.Item)
		if l.Title != "" {
			r.Note = l.Item
		}
		r.Cells = []cell{{Label: "Step", Badge: l.Step}, {Label: "What", Text: clip(l.What, glimpse)}, v.age("Since", l.Since)}
		if kind == "run" {
			r.Cells = slices.Insert(r.Cells, 2, cell{Label: "Machine", Text: v.on(l.Worker)})
		}
		if r.Open {
			it := v.state.Items[l.Item]
			r.Detail = []cell{{Label: "What", Text: l.What}, {Label: "Workflow", Text: it.Workflow}}
			if !l.Since.IsZero() {
				r.Detail = append(r.Detail, cell{Label: "Started", At: l.Since})
			}
			if l.Worker != "" {
				r.Detail = append(r.Detail, cell{Label: "Machine", Text: v.on(l.Worker)})
			}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (v *view) queues() table {
	t := table{First: "Queue", Empty: "No queue holds anything."}
	for _, l := range v.status.Queues {
		r := v.row(t.First, l.Queue, l.Queue)
		r.Cells = []cell{{Label: "What", Text: clip(l.What, glimpse)}, {Label: "Carries", Text: fmt.Sprint(len(l.Carries))}}
		if r.Open {
			r.Detail = []cell{{Label: "What", Text: l.What}, v.carries("Carries", r.Key, l.Carries)}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (v *view) machines() table {
	t := table{First: "Machine", Empty: "No machine has been seen yet."}
	hosts := v.hosts()
	var prime cloud.Offer
	for _, h := range hosts {
		if h.Prime {
			prime, _ = h.Offered()
		}
	}
	for _, h := range hosts {
		o, told := h.Offered()
		var works []point
		items := map[string]bool{}
		for _, l := range v.status.Runs {
			if l.Worker == h.Worker() {
				works = append(works, point{Href: v.story(l.Item), Text: v.title(l.Item), Note: l.Step})
				items[l.Item] = true
			}
		}
		r := v.row(t.First, fmt.Sprint(h.ID), cloud.NameOf(hosts, h.ID))
		if o.Version != "" && prime.Version != "" && o.Version != prime.Version {
			r.Note = o.Version
		}
		role, now, places := cell{Label: "Role", Badge: "worker", Tone: "neutral"}, cell{Label: "Now", Text: "idle"}, none
		if h.Prime {
			role.Badge, role.Tone = "prime", "running"
		}
		if len(items) != 0 {
			now.Text, now.Tone = "works", "running"
		}
		if told {
			places = fmt.Sprint(o.Items)
		}
		r.Cells = []cell{role, now, {Label: "Places", Text: fmt.Sprintf("%d / %s", len(items), places)}, v.age("Last seen", h.Seen)}
		if r.Open {
			r.Detail = v.machine(h, o, told, works)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (v *view) machine(h cloud.Host, o cloud.Offer, told bool, works []point) []cell {
	version, load, less := cmp.Or(o.Version, untold), []point{}, []point{}
	if o.Commit != "" {
		version += " commit " + o.Commit
	}
	for _, m := range o.Measured {
		text := fmt.Sprintf("%s %.0f", m.Name, m.Now)
		if m.Limit != 0 {
			text += fmt.Sprintf(" of %.0f", m.Limit)
		}
		load = append(load, point{Text: text})
	}
	if len(load) == 0 {
		load = []point{{Text: untold}}
	}
	if len(works) == 0 {
		works = []point{{Text: "nothing"}}
	}
	if !h.Serves {
		less = append(less, point{Text: "its serve does not run"})
	}
	if o.Full != "" {
		less = append(less, point{Text: o.Full})
	}
	for _, need := range slices.Sorted(maps.Keys(o.Lacks)) {
		less = append(less, point{Text: fmt.Sprintf("it has not got %s: %s", need, o.Lacks[need])})
	}
	if !told {
		less = append(less, point{Text: "it does not say what it can do"})
	}
	detail := []cell{{Label: "Signed in by", Text: cmp.Or(v.principal, untold)}, {Label: "Signed in as", Text: cmp.Or(h.Signed, untold)},
		{Label: "Version", Text: version}, {Label: "Load", List: load}, {Label: "Works on", List: works}}
	if len(less) != 0 {
		detail = append(detail, cell{Label: "Takes less", List: less})
	}
	if h.HandedBack {
		detail = append(detail, cell{Label: "Role", Text: "handed the role back"})
	}
	return append(detail, cell{Label: "Last seen", At: h.Seen})
}

func (v *view) agents() table {
	t := table{First: "Agent", Empty: "No machine has told of its agents yet."}
	hosts := v.hosts()
	var defined map[string]cloud.Agent
	for _, h := range hosts {
		if o, _ := h.Offered(); len(o.Agents) != 0 && (h.Prime || defined == nil) {
			defined = o.Agents
		}
	}
	for _, name := range slices.Sorted(maps.Keys(defined)) {
		a := defined[name]
		r := v.row(t.First, name, name)
		limit := v.state.Limits[engine.Account{Agent: name, Program: a.Program, Model: a.Model}]
		found := map[string]int{}
		serving := 0
		for _, h := range hosts {
			o, _ := h.Offered()
			on := o.Agents[name]
			if h.Serves {
				serving++
				if v.now.Before(on.Until) {
					found[on.State]++
				}
			}
			if r.Open {
				r.Detail = append(r.Detail, v.agent(cloud.NameOf(hosts, h.ID), h, on))
			}
		}
		state := cell{Label: "State", Badge: "not checked yet", Tone: "parked"}
		switch works := found[cloud.Works]; {
		case v.now.Before(limit.Until), works == 0 && found[cloud.Limited] != 0:
			state.Badge, state.Tone = "at its limit", "waiting"
		case works != 0 && works == serving:
			state.Badge, state.Tone = "works", "running"
		case works != 0:
			state.Badge, state.Tone = "works on some", "waiting"
		case found[cloud.Fails] != 0:
			state.Badge, state.Tone = "fails", "held"
		}
		if r.Open && v.now.Before(limit.Until) {
			r.Detail = append(r.Detail, cell{Label: "At its limit", Text: limit.Reason + ", until", At: limit.Until})
		}
		r.Cells = []cell{{Label: "Program", Text: a.Program}, {Label: "Model", Text: a.Model}, {Label: "Fallback", Text: cmp.Or(a.Fallback, none)}, state}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (v *view) agent(machine string, h cloud.Host, on cloud.Agent) cell {
	c := cell{Label: machine}
	switch {
	case !h.Serves:
		c.Text = "its serve does not run"
	case on.Program == "":
		c.Text = untold
	case on.State == "":
		c.Text = "not checked yet"
	case !v.now.Before(on.Until):
		c.Text = "not checked again yet"
	default:
		c.Text = map[string]string{cloud.Works: "works", cloud.Fails: "fails", cloud.Limited: "at its limit"}[on.State]
		if on.Reason != "" {
			c.Text += ": " + on.Reason
		}
	}
	if !on.Checked.IsZero() {
		c.Text += ", checked"
		c.At, c.Age = on.Checked, age(v.now, on.Checked)
	}
	return c
}

func (v *view) age(label string, at time.Time) cell {
	if at.IsZero() {
		return cell{Label: label, Text: none}
	}
	return cell{Label: label, At: at, Age: age(v.now, at)}
}

func age(now, at time.Time) string {
	switch d := now.Sub(at); {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func short(d engine.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func clip(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

func sentence(i engine.Intake) string {
	stories, wait := "stories", "wait"
	if i.Waiting == 1 {
		stories, wait = "story", "waits"
	}
	return fmt.Sprintf("%d %s %s at the first step, and at most %d may. %d finished in the last %s.", i.Waiting, stories, wait, i.Limit, i.Finished, short(i.Window))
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
