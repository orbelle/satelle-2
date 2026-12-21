package web

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	ToneRunning = "running"
	ToneWaiting = "waiting"
	ToneHeld    = "held"
	ToneParked  = "parked"
	ToneDone    = "done"
	ToneNeutral = "neutral"
)

const NoReportAfter = 5 * time.Minute

const (
	MeterCap  = 15
	MeterBusy = 5
	MeterOver = 10
)

const (
	LevelNormal = "normal"
	LevelBusy   = "busy"
	LevelOver   = "over"
)

func LevelOf(n int) string {
	switch {
	case n > MeterOver:
		return LevelOver
	case n > MeterBusy:
		return LevelBusy
	}
	return LevelNormal
}

func Meter(n int) []string {
	segs := make([]string, min(max(n, 0), MeterCap))
	for i := range segs {
		segs[i] = LevelOf(i + 1)
	}
	return segs
}

type Badge struct {
	Label string
	Count int
	Tone  string
}

func Badges(c frame.Counts) []Badge {
	out := []Badge{{"running", c.Running, ToneRunning}}
	if c.Gates > 0 {
		out = append(out, Badge{"gates", c.Gates, ToneRunning})
	}
	if c.Waiting > 0 {
		out = append(out, Badge{"waiting", c.Waiting, ToneWaiting})
	}
	out = append(out, Badge{"held", c.Held, ToneHeld}, Badge{"approvals", c.Approvals, ToneWaiting},
		Badge{"parked", c.Parked, ToneParked}, Badge{"queued", c.Queued, ToneWaiting})
	if c.Unplaced > 0 {
		out = append(out, Badge{"unplaced", c.Unplaced, ToneNeutral})
	}
	return append(out, Badge{"done", c.Done, ToneDone})
}

func StateTone(state string) string {
	switch state {
	case "running", "gates", frame.AgentAvailable:
		return ToneRunning
	case "waiting", "queued", "starved", frame.AgentBackup:
		return ToneWaiting
	case "held", frame.AgentCooling, frame.AgentMissing:
		return ToneHeld
	case "parked", "cancelled":
		return ToneParked
	case "done":
		return ToneDone
	}
	return ToneNeutral
}

func ModeLabel(mode string) string {
	switch mode {
	case "observe":
		return "policy mode: observe (hooks record, refuse nothing)"
	case "":
		return "policy mode: -"
	}
	return "policy mode: " + mode
}

func Ago(d time.Duration) string {
	switch d = max(d, 0); {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

type Field struct {
	Label, Value, Tone string
}

type DriverPanel struct {
	Reporting bool
	Warning   string
	Fields    []Field
}

func DriverOf(p *frame.Primary, now time.Time) DriverPanel {
	if p == nil {
		return DriverPanel{Warning: "No driver is reporting: no satelle serve has joined this hub and held the driver lease."}
	}
	running := Field{"running", fmt.Sprintf("yes, primary on %s at epoch %d until %s", p.Host, p.Epoch, p.Until), ToneRunning}
	if !p.Live {
		running = Field{"running", fmt.Sprintf("no: the lease of epoch %d on %s is released or lapsed", p.Epoch, p.Host), ToneHeld}
	}
	commit := "-"
	if p.Commit != "" {
		commit = fmt.Sprintf("%.12s", p.Commit)
	}
	last := Field{"last report", "never", ToneHeld}
	at, err := time.Parse(time.RFC3339, p.Reported)
	reporting := err == nil && now.Sub(at) < NoReportAfter
	if err == nil {
		last = Field{"last report", p.Reported + " (" + Ago(now.Sub(at)) + ")", ToneRunning}
		if !reporting {
			last.Tone = ToneWaiting
		}
	}
	d := DriverPanel{Reporting: reporting, Fields: []Field{{"version", cmp.Or(p.Version, "-"), ""}, {"commit", commit, ""},
		{"build", cmp.Or(p.Build, "-"), ""}, running, last}}
	if !reporting {
		d.Warning = "No driver is reporting: no report in the last five minutes."
	}
	return d
}

type AgentRow struct {
	Agent, Name, State, Detail, Tone string
	Workers                          []WorkerAvailability
	Rollup                           Rollup
}

type WorkerAvailability struct {
	Host, State, Detail, Tone string
	Available                 bool
}

type Rollup struct {
	Colour, Tone, Words string
}

const (
	RollupGreen  = "green"
	RollupYellow = "yellow"
	RollupRed    = "red"
)

func AgentsOf(f frame.Frame, now time.Time) ([]AgentRow, string) {
	agents, source := f.Agents, "as this hub's ledger records them"
	if p := f.Primary; p != nil && p.Reported != "" {
		agents, source = p.Agents, "as the driver reported them"
		if at, err := time.Parse(time.RFC3339, p.Reported); err == nil {
			source += " " + Ago(now.Sub(at))
		}
	}
	var rows []AgentRow
	for _, a := range agents {
		name := a.Agent
		if a.Spend != "" {
			name += " (" + a.Spend + ")"
		}
		r := AgentRow{Agent: a.Agent, Name: name, State: a.State, Tone: StateTone(a.State), Detail: agentDetail(a)}
		if a.Recovering && a.State != frame.AgentCooling && a.State != frame.AgentBackup {
			r.State, r.Tone = "recovering", ToneWaiting
		}
		rows = append(rows, r)
	}
	if len(f.Workers) == 0 {
		return rows, source
	}
	for _, w := range f.Workers {
		for _, a := range w.Agents {
			if !slices.ContainsFunc(rows, func(r AgentRow) bool { return r.Agent == a.Agent }) {
				rows = append(rows, AgentRow{Agent: a.Agent, Name: a.Agent, Tone: ToneNeutral})
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b AgentRow) int { return cmp.Compare(a.Agent, b.Agent) })
	for i := range rows {
		rows[i].Workers, rows[i].Rollup = workersOf(rows[i].Agent, f.Workers)
	}
	hosts := make([]string, 0, len(f.Workers))
	for _, w := range f.Workers {
		hosts = append(hosts, w.Host)
	}
	return rows, source + "; on each worker as it reported them (" + strings.Join(hosts, ", ") + ")"
}

func agentDetail(a frame.Agent) string {
	switch a.State {
	case frame.AgentCooling:
		return fmt.Sprintf("until %s (%s)", a.Until, cmp.Or(a.Cause, "?"))
	case frame.AgentBackup:
		return fmt.Sprintf("for %s on %s", strings.Join(a.InsteadOf, ", "), strings.Join(a.Items, ", "))
	case frame.AgentMissing:
		return cmp.Or(a.Cause, "not installed")
	}
	if a.Recovering {
		return cmp.Or(a.Cause, "its cooling has passed")
	}
	return ""
}

func workersOf(agent string, workers []factory.HostAgents) ([]WorkerAvailability, Rollup) {
	var out []WorkerAvailability
	var down []string
	for _, w := range workers {
		i := slices.IndexFunc(w.Agents, func(r factory.ReportedAgent) bool { return r.Agent == agent })
		if i < 0 {
			out = append(out, WorkerAvailability{Host: w.Host, State: frame.AgentMissing, Tone: ToneHeld, Detail: "not in this worker's report"})
			down = append(down, w.Host+" missing (not in this worker's report)")
			continue
		}
		a := frame.AgentsReported(w.Agents[i : i+1])[0]
		wa := WorkerAvailability{Host: w.Host, State: a.State, Tone: StateTone(a.State), Detail: agentDetail(a),
			Available: a.State == frame.AgentAvailable || a.State == frame.AgentBackup}
		if wa.Available && a.Recovering {
			wa.State, wa.Tone = "recovering", ToneWaiting
		}
		if !wa.Available {
			down = append(down, fmt.Sprintf("%s %s (%s)", w.Host, a.State, cmp.Or(wa.Detail, "no reason given")))
		}
		out = append(out, wa)
	}
	up := len(out) - len(down)
	switch {
	case len(down) == 0:
		return out, Rollup{RollupGreen, ToneRunning, fmt.Sprintf("green: available on every reporting worker (%d of %d)", up, len(out))}
	case up == 0:
		return out, Rollup{RollupRed, ToneHeld, fmt.Sprintf("red: available on no reporting worker (0 of %d): %s", len(out), strings.Join(down, "; "))}
	}
	return out, Rollup{RollupYellow, ToneWaiting, fmt.Sprintf("yellow: available on %d of %d reporting workers; unavailable on %s", up, len(out), strings.Join(down, "; "))}
}

type WorkerRow struct {
	Host, Version, Reported, Age, Sessions, Lease, Status, Why, Tone string
}

func WorkerTone(colour string) string {
	switch colour {
	case frame.WorkerGreen:
		return ToneRunning
	case frame.WorkerYellow:
		return ToneWaiting
	case frame.WorkerRed:
		return ToneHeld
	}
	return ToneNeutral
}

func WorkersOf(ws []frame.Worker) []WorkerRow {
	var rows []WorkerRow
	for _, w := range ws {
		lease := "no"
		if w.Lease {
			lease = "yes, primary"
		}
		rows = append(rows, WorkerRow{Host: w.Host, Version: cmp.Or(w.Version, "-"), Reported: w.Reported, Age: w.Age + " ago",
			Sessions: fmt.Sprintf("%d of %d", w.Running, w.MaxParallel), Lease: lease, Status: w.Words(), Why: w.Why, Tone: WorkerTone(w.Colour)})
	}
	return rows
}

type StationRow struct {
	Station, Detail, Tone string
	Count                 int
}

type CategoryRow struct {
	Category, Level, Detail string
	Segments                []string
	Count                   int
	Stations                []StationRow
}

func (r CategoryRow) Load() string {
	noun := "items"
	if r.Count == 1 {
		noun = "item"
	}
	return fmt.Sprintf("%d %s, %s", r.Count, noun, r.Level)
}

func FlowOf(f frame.Frame) []CategoryRow {
	categories := frame.FlowByCategory(f)
	rows := make([]CategoryRow, 0, len(categories))
	for _, c := range categories {
		r := CategoryRow{Category: c.Category, Count: c.Total, Level: LevelOf(c.Total), Segments: Meter(c.Total), Detail: c.States()}
		for _, st := range c.Stations {
			r.Stations = append(r.Stations, StationRow{Station: st.Station, Count: st.Total, Tone: flowTone(st.FlowTally), Detail: st.States()})
		}
		rows = append(rows, r)
	}
	return rows
}

func flowTone(t frame.FlowTally) string {
	switch {
	case t.Total == 0:
		return ToneNeutral
	case t.Held > 0:
		return ToneHeld
	case t.Running > 0:
		return ToneRunning
	case t.Parked == t.Total:
		return ToneParked
	}
	return ToneWaiting
}

type StoryRow struct {
	ID, Href, Title, Member, Station, State, Tone, Progress, Who, Reason, Since, SinceAge string
	Step, Steps, Round, Rejections, WouldRefuse                                           int
}

type ApprovalRow struct {
	ID, Kind, Item, Question string
}

type CandidateRow struct {
	ID, Workflow, Station, State, Tone, Revision, Who, Held string
	Stories                                                 []string
}

type Activity struct {
	InProgress []StoryRow
	Held       []StoryRow
	Parked     int
	Approvals  []ApprovalRow
	Next       []StoryRow
	More       int
	Queued     int
}

func ActivityOf(f frame.Frame, slug string, now time.Time) Activity {
	var a Activity
	var inFlight, backlog []StoryRow
	for _, s := range f.Stories {
		if s.Inbox != "" {
			continue
		}
		switch s.State {
		case "running", "gates", "waiting":
			a.InProgress = append(a.InProgress, row(s, slug, now))
		case "held", "parked":
			a.Held = append(a.Held, row(s, slug, now))
			if s.State == "parked" || s.Hold != nil && s.Hold.Parked {
				a.Parked++
			}
		case "done", "cancelled":
		default:
			if s.Progress > 0 || s.Rejections > 0 {
				inFlight = append(inFlight, row(s, slug, now))
			} else {
				backlog = append(backlog, row(s, slug, now))
			}
		}
	}
	queued := append(inFlight, backlog...)
	if len(queued) > Preview {
		a.More = len(queued) - Preview
		queued = queued[:Preview]
	}
	a.Next, a.Queued = queued, f.Counts.Queued
	for _, ap := range f.Approvals {
		a.Approvals = append(a.Approvals, ApprovalRow{ID: ap.ID, Kind: ap.Kind, Item: ap.Item, Question: ap.Question})
	}
	return a
}

func row(s frame.Story, slug string, now time.Time) StoryRow {
	r := StoryRow{ID: s.ID, Href: StoriesPath(slug) + "/" + url.PathEscape(s.ID), Title: s.Title, Member: s.Member,
		Station: cmp.Or(s.Station, "unplaced"), State: s.State, Tone: StateTone(s.State), Progress: progress(s), Who: who(s),
		Round: s.Round, Rejections: s.Rejections, WouldRefuse: s.WouldRefuse, Since: s.Since, Steps: len(s.Route)}
	if s.Hold != nil && s.Hold.Parked {
		r.State, r.Tone = "parked", ToneParked
	}
	if i := slices.Index(s.Route, s.Station); i >= 0 && s.Station != "" {
		r.Step = i + 1
	}
	if at, err := time.Parse(time.RFC3339, s.Since); err == nil {
		r.SinceAge = Ago(now.Sub(at))
	}
	var wait []string
	if s.Waiting != nil {
		wait = append(wait, *s.Waiting)
	}
	if s.Queue != "" {
		wait = append(wait, "queued: "+s.Queue)
	}
	if s.Who == nil && s.Obligation != "" && s.Hold == nil {
		wait = append(wait, s.Obligation)
	}
	if r.Who != "" {
		wait = append([]string{r.Who}, wait...)
	}
	r.Who = strings.Join(wait, "; ")
	if s.Hold != nil {
		r.Reason = cmp.Or(s.Hold.Reason, s.Obligation)
	}
	return r
}

func CandidatesOf(cs []frame.Candidate) []CandidateRow {
	var out []CandidateRow
	for _, c := range cs {
		r := CandidateRow{ID: c.ID, Workflow: c.Workflow, Station: cmp.Or(c.Station, "unplaced"), State: c.State, Tone: StateTone(c.State),
			Stories: c.Stories, Who: cmp.Or(c.Holder, c.Waiting)}
		if c.Revision != "" {
			r.Revision = fmt.Sprintf("%.7s", c.Revision)
		}
		if c.Obligation != "" {
			r.Held = strings.TrimSuffix(c.Obligation+": "+c.Reason, ": ")
		}
		out = append(out, r)
	}
	return out
}

type FactoryView struct {
	Slug, Mode            string
	Seq                   uint64
	Head                  string
	Header                []frame.Field
	Counts                []Badge
	Driver                DriverPanel
	Agents                []AgentRow
	AgentWorkers          bool
	AgentSource           string
	Workers               []WorkerRow
	Flow                  []CategoryRow
	Activity              Activity
	Candidates            []CandidateRow
	Members, Reload, Poll string
	Stories               string
	Stopped               *StoppedNotice
}

type StoppedNotice struct {
	Line, Since string
	Detail      []Field
}

var stoppedCauses = map[string]string{
	factory.StoppedHubSilent:     "hub not answering",
	factory.StoppedLeaseChurn:    "driver lease churning",
	factory.StoppedSessionExpiry: "sessions stopped at lease expiry",
}

func ShortTime(stamp string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	at, now = at.UTC(), now.UTC()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return at.Format("15:04Z")
	}
	return at.Format("2006-01-02 15:04Z")
}

func StoppedNoticeOf(sp *factory.StoppedSpell, now time.Time) *StoppedNotice {
	if sp == nil {
		return nil
	}
	var why []string
	for _, c := range sp.Causes {
		why = append(why, cmp.Or(stoppedCauses[c], c))
	}
	if len(why) == 0 && sp.Reason != "" {
		why = append(why, sp.Reason)
	}
	line := "Stopped since " + ShortTime(sp.Since, now)
	if len(why) > 0 {
		line += ", " + strings.Join(why, ", ")
	}
	n := &StoppedNotice{Line: line, Since: sp.Since, Detail: []Field{
		{Label: "stopped since", Value: sp.Since},
		{Label: "failing since", Value: sp.FailingSince()},
		{Label: "reason", Value: cmp.Or(sp.Reason, "-")},
	}}
	if sp.Evidence.LastHubOK != "" {
		n.Detail = append(n.Detail, Field{Label: "last hub success", Value: sp.Evidence.LastHubOK})
	}
	n.Detail = append(n.Detail,
		Field{Label: "stopped at lease expiry", Value: cmp.Or(strings.Join(sp.Evidence.StoppedSessions, ", "), "none")},
		Field{Label: "sessions stopped", Value: strconv.Itoa(sp.Stopped.Sessions)},
		Field{Label: "reviews stopped", Value: strconv.Itoa(sp.Stopped.Reviews)},
		Field{Label: "trains stopped", Value: strconv.Itoa(sp.Stopped.Trains)},
		Field{Label: "evidence", Value: sp.Evidence.String()})
	if sp.Request != "" {
		n.Detail = append(n.Detail, Field{Label: "request", Value: sp.Request})
	}
	return n
}

func FactoryOf(slug string, f frame.Frame, now time.Time) FactoryView {
	home := FactoryPath(slug)
	v := FactoryView{Slug: slug, Mode: ModeLabel(f.Mode), Header: f.Header(),
		Seq: f.Ledger.Seq, Head: f.Ledger.Head, Counts: Badges(f.Counts), Driver: DriverOf(f.Primary, now),
		Workers: WorkersOf(f.Connections), Flow: FlowOf(f), Activity: ActivityOf(f, slug, now), Candidates: CandidatesOf(f.Candidates),
		Members: home + "/members", Reload: home, Poll: home + "/head", Stories: StoriesPath(slug)}
	v.Agents, v.AgentSource = AgentsOf(f, now)
	v.AgentWorkers = len(f.Workers) > 0
	v.Stopped = StoppedNoticeOf(f.Stopped, now)
	return v
}

var factoryHome = page("factory", `{{define "main-data"}} data-live="{{.Poll}}" data-seq="{{.Seq}}"{{end}}<div class="dash">
<div class="dash-head">
{{with .Stopped}}<details class="factory-stopped" role="status"><summary><span class="status-dot" aria-hidden="true"></span><time datetime="{{.Since}}" title="{{.Since}}">{{.Line}}</time></summary>
<dl class="fields">
{{range .Detail}}<dt>{{.Label}}</dt><dd>{{.Value}}</dd>
{{end}}</dl>
</details>
{{end}}<h1>{{.Slug}}</h1>
<dl class="fields" id="header">
{{range .Header}}<dt>{{.Name}}</dt><dd>{{.Value}}</dd>
{{end}}</dl>
<p class="meta"><span class="mode">{{.Mode}}</span> · <a href="{{.Stories}}">Stories</a> · <a href="{{.Members}}">Members</a></p>
<p class="counts">{{template "badges" .Counts}}</p>
</div>
<div class="panels">
<section class="panel" id="driver"><h2>Driver</h2>
{{with .Driver}}{{if .Warning}}<p class="warning" role="status">{{.Warning}}</p>
{{end}}{{if .Fields}}<dl class="fields">
{{range .Fields}}<dt>{{.Label}}</dt><dd{{if .Tone}} class="tone-{{.Tone}}"{{end}}>{{.Value}}</dd>
{{end}}</dl>
{{end}}{{end}}</section>
<section class="panel span-all" id="workers"><h2>Workers <span class="count">{{len .Workers}}</span></h2>
{{if .Workers}}<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Host</th><th>Connection</th><th class="num">Last report</th><th>Version</th><th class="num">Sessions</th><th>Driver lease</th><th class="wrap">Why</th></tr></thead>
<tbody>
{{range .Workers}}<tr><td class="name">{{.Host}}</td><td class="name tone-{{.Tone}}">{{.Status}}</td><td class="name num"><time datetime="{{.Reported}}" title="{{.Reported}}">{{.Age}}</time></td><td class="name">{{.Version}}</td><td class="num">{{.Sessions}}</td><td class="name">{{.Lease}}</td><td class="wrap">{{template "value" .Why}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p class="empty">No host has joined this hub and reported.</p>
{{end}}</section>
<section class="panel" id="agents"><h2>Agents <span class="count">{{len .Agents}}</span></h2>
{{if .Agents}}<p class="meta">{{.AgentSource}}</p>
<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Agent</th><th>Availability</th><th class="wrap">Detail</th>{{if .AgentWorkers}}<th class="wrap">Workers</th>{{end}}</tr></thead>
<tbody>
{{range .Agents}}<tr{{with .Rollup.Colour}} class="rollup rollup-{{.}}"{{end}}><td class="name">{{.Name}}</td><td class="name tone-{{.Tone}}">{{template "value" .State}}</td><td class="wrap">{{template "value" .Detail}}</td>{{if $.AgentWorkers}}<td class="wrap workers"><span class="rollup-words tone-{{.Rollup.Tone}}">{{.Rollup.Words}}</span>
<ul class="worker-list">{{range .Workers}}<li><span class="host">{{.Host}}</span>: <span class="tone-{{.Tone}}">{{.State}}</span>{{with .Detail}} ({{.}}){{end}}</li>{{end}}</ul></td>{{end}}</tr>
{{end}}</tbody>
</table></div>
{{else}}<p class="empty">No agents reported.</p>
{{end}}</section>
<section class="panel" id="flow"><h2>Flow by category</h2>
<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Category</th><th class="num">Items</th><th>Load</th><th>States</th></tr></thead>
<tbody>
{{range .Flow}}<tr class="flow-category"><td class="name">{{if .Stations}}<details><summary>{{.Category}}</summary><ul class="flow-stations">{{range .Stations}}<li class="tone-{{.Tone}}"><span class="name">{{.Station}}</span> <span class="num">{{.Count}}</span>{{if .Detail}} <small>{{.Detail}}</small>{{end}}</li>{{end}}</ul></details>{{else}}{{.Category}}{{end}}</td><td class="num">{{.Count}}</td><td class="load"><span class="meter" aria-hidden="true">{{range .Segments}}<span class="seg seg-{{.}}">█</span>{{end}}</span> <span class="level level-{{.Level}}">{{.Load}}</span></td><td>{{template "value" .Detail}}</td></tr>
{{end}}</tbody>
</table></div>
</section>
{{with .Activity}}<section class="panel span-all" id="in-progress"><h2>In progress ({{len .InProgress}})</h2>
{{if .InProgress}}{{template "stories" .InProgress}}{{else}}<p class="empty">Nothing in progress.</p>
{{end}}</section>
<section class="panel" id="held"><h2>Held and parked ({{len .Held}})</h2>
{{if .Held}}<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Story</th><th>Station</th><th>State</th><th class="num">Round/rej</th><th class="num">Since</th><th class="wrap">Reason</th></tr></thead>
<tbody>
{{range .Held}}<tr><td class="id"><a href="{{.Href}}">{{.ID}}</a></td><td class="name">{{template "value" .Station}}</td><td class="name tone-{{.Tone}}">{{template "value" .State}}</td><td class="num">r{{.Round}}/{{.Rejections}}</td><td class="name num">{{template "since" .}}</td><td class="wrap">{{.Title}}<br><small>why: {{.Reason}}</small></td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p class="empty">Nothing held or parked.</p>
{{end}}</section>
{{end}}<section class="panel" id="candidates"><h2>Candidates ({{len .Candidates}})</h2>
{{if .Candidates}}<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Candidate</th><th>Station</th><th>State</th><th>Carries</th><th>Who or wait</th></tr></thead>
<tbody>
{{range .Candidates}}<tr><td class="id">{{.ID}}<br><small>{{.Workflow}}{{if .Revision}} rev {{.Revision}}{{end}}</small></td><td class="name">{{template "value" .Station}}</td><td class="name tone-{{.Tone}}">{{template "value" .State}}</td><td>{{len .Stories}} stories{{range .Stories}} <code>{{.}}</code>{{end}}</td><td>{{template "value" .Who}}{{if .Held}}<br><small>held: {{.Held}}</small>{{end}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p class="empty">No release candidates open.</p>
{{end}}</section>
{{with .Activity}}<section class="panel" id="approvals"><h2>Approvals waiting ({{len .Approvals}})</h2>
{{if .Approvals}}<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Request</th><th>Kind</th><th>Item</th><th class="wrap">Question</th></tr></thead>
<tbody>
{{range .Approvals}}<tr><td class="id">{{.ID}}</td><td class="name">{{template "value" .Kind}}</td><td class="id">{{template "value" .Item}}</td><td class="wrap">{{template "value" .Question}}</td></tr>
{{end}}</tbody>
</table></div>
{{else}}<p class="empty">No approvals waiting.</p>
{{end}}</section>
<section class="panel span-all" id="next"><h2>Next ({{len .Next}} of {{.Queued}} queued)</h2>
{{if .Next}}{{template "stories" .Next}}{{else}}<p class="empty">Nothing queued.</p>
{{end}}{{if .More}}<p class="meta">+{{.More}} more queued</p>
{{end}}</section>
{{end}}</div>
<p class="live-foot">Built at ledger sequence {{.Seq}}, head <code>{{.Head}}</code>. <a href="{{.Reload}}">Reload</a></p>
</div>
{{define "badges"}}<span class="badges">{{range .}}<span class="badge tone-{{.Tone}}{{if not .Count}} zero{{end}}">{{.Count}} {{.Label}}</span>{{end}}</span>{{end}}
{{define "since"}}{{if .Since}}<time datetime="{{.Since}}" title="{{.Since}}">{{.SinceAge}}</time>{{else}}{{template "value" ""}}{{end}}{{end}}
{{define "stories"}}<div class="table-scroll"><table class="grid-table">
<thead><tr><th>Story</th><th class="wrap">Title</th><th>Station</th><th>State</th><th class="num">Progress</th><th class="num">Round/rej</th><th class="num">Would refuse</th><th>Who or wait</th><th class="num">Since</th></tr></thead>
<tbody>
{{range .}}<tr><td class="id"><a href="{{.Href}}">{{.ID}}</a></td><td class="title wrap">{{.Title}}{{if .Member}} <small>{{.Member}}</small>{{end}}{{if .Reason}}<br><small>why: {{.Reason}}</small>{{end}}</td><td class="name">{{template "value" .Station}}</td><td class="name tone-{{.Tone}}">{{template "value" .State}}</td><td class="name num">{{if .Steps}}<progress max="{{.Steps}}" value="{{.Step}}" class="tone-{{.Tone}}">{{.Progress}}</progress> {{end}}{{.Progress}}</td><td class="num">r{{.Round}}/{{.Rejections}}</td><td class="num">!{{.WouldRefuse}}</td><td>{{template "value" .Who}}</td><td class="name num">{{template "since" .}}</td></tr>
{{end}}</tbody>
</table></div>
{{end}}`)

func Factory(w http.ResponseWriter, status int, v FactoryView) {
	headers(w, assets.CSP+"; connect-src 'self'")
	w.WriteHeader(status)
	_ = factoryHome.Execute(w, struct {
		Layout assets.Layout
		FactoryView
	}{live(layout(w, "Satelle: "+v.Slug, true, "")), v})
}
