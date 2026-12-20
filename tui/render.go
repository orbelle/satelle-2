// Package tui displays the same read-only frame as satelle status --json.
package tui

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"golang.org/x/term"
)

type View struct {
	Full     bool
	Requests bool
	Flow     bool
	Selected int
	Detail   bool
	Scroll   int
	Option   int
	Notice   string
}

// Preview is how many queued stories the activity view lists; the rest of
// the backlog, parked and done stories are counts, never rows.
const Preview = 5

// Sections of the activity view, in priority order.
const (
	inProgress = "Running"
	attention  = "Held"
	approvals  = "Requests"
	next       = "Next"
	inbox      = "Inbox"
)

// entry is one selectable row of the activity view: a story or a waiting
// approval.
type entry struct {
	section  string
	story    *frame.Story
	approval *frame.Approval
}

func (e entry) id() string {
	if e.story != nil {
		return e.story.ID
	}
	return e.approval.ID
}

// activity is the operator's live view in priority order: work in progress
// (running sessions, gates deciding, waits retrying), held items needing
// attention, waiting approvals, then the next few queued stories. In-flight
// queued stories (placed past their first station, or returned after a
// rejection) come before the backlog. more is the queued stories not shown.
func activity(f frame.Frame) (rows []entry, more int) {
	var running, held, queued, later, waiting []entry
	for i := range f.Stories {
		s := &f.Stories[i]
		if s.Inbox != "" {
			waiting = append(waiting, entry{section: inbox, story: s})
			continue
		}
		switch s.State {
		case "running", "gates", "waiting":
			running = append(running, entry{section: inProgress, story: s})
		case "held":
			if s.Hold == nil || !s.Hold.Parked {
				held = append(held, entry{section: attention, story: s})
			}
		case "done", "cancelled", "parked":
		default:
			if s.Progress > 0 || s.Rejections > 0 {
				queued = append(queued, entry{section: next, story: s})
			} else {
				later = append(later, entry{section: next, story: s})
			}
		}
	}
	queued = append(queued, later...)
	if len(queued) > Preview {
		more = len(queued) - Preview
		queued = queued[:Preview]
	}
	rows = append(running, held...)
	for i := range f.Approvals {
		rows = append(rows, entry{section: approvals, approval: &f.Approvals[i]})
	}
	rows = append(rows, queued...)
	return append(rows, waiting...), more
}

func Render(f frame.Frame, v View, width, height int) []string {
	lines, _ := draw(f, v, width, height, false)
	return lines
}

func RenderTo(out *os.File, f frame.Frame, width int) []string {
	lines, _ := draw(f, View{Full: true}, width, 0, colourful(term.IsTerminal(int(out.Fd())), os.Getenv))
	return lines
}

func draw(f frame.Frame, v View, width, height int, colour bool) ([]string, int) {
	rows, scroll := render(f, v, width, height)
	lines := make([]string, len(rows))
	for i, r := range rows {
		lines[i] = strings.TrimRight(clip(r.text, width), " ")
		if colour {
			lines[i] = paint(lines[i], r.spans)
		}
	}
	return lines, scroll
}

func Status(f frame.Frame, width int) []string {
	return Render(f, View{Full: true}, width, 0)
}

func headerLine(f frame.Frame, full bool) row {
	fields := f.Header()
	factory := clip(fields[0].Value, 30)
	if full && f.Member != "" {
		factory += "  member " + clip(f.Member, 30)
	}
	var top row
	top.add("", fmt.Sprintf("%s  %s %s  ", factory, fields[1].Name, fields[1].Value))
	top.add(hubStyle(f.Hub), fields[2].Name+" "+fields[2].Value)
	return top
}

func fieldRows(fields []frame.Field, width int) []row {
	var out []row
	for _, fd := range fields[min(3, len(fields)):] {
		line := fd.Name + ": " + fd.Value
		if fd.Name == frame.FieldHosts {
			out = append(out, plain(wrapList(line, width, "  ")...)...)
			continue
		}
		out = append(out, plain(wordWrap(line, width, "  ")...)...)
	}
	return out
}

func headRows(f frame.Frame, width int, agents []row, full bool) []row {
	var lines []row
	if f.Stopped != nil {
		for _, line := range indentWrap(f.Stopped.Line(), width, "  ") {
			lines = append(lines, styled(alarmStyle, line))
		}
	}
	lines = append(lines, headerLine(f, full))
	if f.Hub.UnreachableSince != "" {
		lines = append(lines, plain(wrapList(outageLine(f.Hub), width, "  ")...)...)
	}
	lines = append(lines, fieldRows(f.Header(), width)...)
	if full && f.Flow != nil {
		for _, line := range flowLines(*f.Flow)[1:] {
			lines = append(lines, plain(wordWrap(line, width, detailIndent)...)...)
		}
	}
	if full && f.Driver != nil {
		lines = append(lines, plain(segments(driverLine(*f.Driver), width, "  ")...)...)
		if f.Driver.ReloadHold != "" {
			lines = append(lines, plain(wrap("RELOAD HELD: "+f.Driver.ReloadHold, width)...)...)
		}
	}
	if full && len(f.Backups) > 0 {
		lines = append(lines, row{text: backupsLine(f.Backups)})
	}
	if f.Pending != nil {
		lines = append(lines, plain(f.Pending.Lines(width)...)...)
	}
	lines = append(lines, agents...)
	if full && f.Reload != "" {
		lines = append(lines, row{text: "reload: " + f.Reload})
	}
	return lines
}

func outageLine(h frame.Hub) string {
	line := "hub unreachable since " + h.UnreachableSince + ", no claim or gate run starts until it answers"
	if len(h.Held) > 0 {
		line += "; held: " + strings.Join(h.Held, ", ")
	}
	return line
}

func hubStyle(h frame.Hub) string {
	switch {
	case h.UnreachableSince != "":
		return red
	case h.SlowMedianMS > 0:
		return amber
	}
	return ""
}

func warningRows(ws []frame.Warning, width int) []row {
	var out []row
	for _, w := range ws {
		style := yellow
		if w.Level == frame.WarningRed {
			style = red
		}
		for _, piece := range wordWrap(w.Line(), width, "  ") {
			out = append(out, styled(style, piece))
		}
	}
	return out
}

func shownAgents(f frame.Frame, full bool) []frame.Agent {
	if full || slices.ContainsFunc(f.Agents, func(a frame.Agent) bool { return a.State != frame.AgentAvailable }) {
		return f.Agents
	}
	return nil
}

func render(f frame.Frame, v View, width, height int) ([]row, int) {
	entries, more := activity(f)
	tabs := "[Activity] Requests Flow"
	switch {
	case v.Requests:
		tabs = "Activity [Requests] Flow"
	case v.Flow:
		tabs = "Activity Requests [Flow]"
	}
	if f.View == "mine" {
		tabs += "  mine"
	}
	c := frame.Count(f.Stories, len(f.Approvals))
	var lines []row
	if f.Invalid != nil {
		for _, line := range f.Invalid.Lines() {
			lines = append(lines, plain(wrap(line, width)...)...)
		}
	}
	shown := shownAgents(f, v.Full)
	if agents := agentRows(shown, width); width >= panelWidth && len(agents) > 0 {
		right := min(widest(agents), (width-gutter)/2)
		left := width - right - gutter
		var head []row
		for _, r := range headRows(f, left, nil, v.Full) {
			head = append(head, wrapRow(r, left, "  ")...)
		}
		lines = append(lines, beside(head, agentRows(shown, right), left)...)
	} else {
		lines = append(lines, headRows(f, width, agents, v.Full)...)
	}
	lines = append(lines, warningRows(f.Warnings, width)...)
	lines = append(lines, row{}, row{text: tabs}, row{text: counts(c)})
	if in := c.Inbox; in != nil {
		lines = append(lines, row{text: inboxCounts(*in)})
	}
	var body []row
	footer := "Tab views  arrows select  Enter details  m mine/all  q quit"
	switch {
	case v.Flow:
		lines = append(lines, row{})
		body = flowViewRows(f, width)
	case v.Requests:
		lines = append(lines, row{})
		footer = "Tab views  arrows select  Enter details  a approve  d deny  o option  m mine/all  q quit"
		reqs := Needs(f)
		v.Selected = max(0, min(v.Selected, len(reqs)-1))
		selected := 0
		if len(reqs) > 0 {
			body = append(body, styled(bold, needsHeading(reqs)))
		}
		cols := needLayout(reqs, f.At)
		for i, a := range reqs {
			if i == v.Selected {
				selected = len(body)
			}
			body = append(body, cols.line(a, f.At, i == v.Selected))
		}
		var notice []row
		if v.Notice != "" {
			notice = plain(wordWrap(v.Notice, width, "  ")...)
		}
		if len(body) == 0 {
			body = append(body, row{text: "No pending requests"})
		} else if v.Detail {
			body = plain(requestDetail(reqs[v.Selected], v.Option, width)...)
		} else {
			var wrapped []string
			for _, line := range requestExtra(reqs[v.Selected], v.Option) {
				wrapped = append(wrapped, wrap(line, width)...)
			}
			extra := plain(wrapped...)
			body = append(window(body, selected, height, len(lines)+1+len(extra)+len(notice)), extra...)
		}
		body = append(body, notice...)
	case v.Detail && v.Selected >= 0 && v.Selected < len(entries):
		lines = append(lines, row{})
		if e := entries[v.Selected]; e.story != nil {
			body = plain(detail(*e.story, width)...)
		} else {
			body = plain(approvalDetail(*e.approval, width)...)
		}
	default:
		lines = append(lines, limitRows(f.FlowLimits, width)...)
		cols := layout(entries, width)
		lines = append(lines, cols.header())
		selected, section := 0, ""
		overflow := row{text: fmt.Sprintf("  +%d more queued (satelle story list)", more)}
		for i, e := range entries {
			if e.section != section {
				if section == next && more > 0 {
					body = append(body, overflow)
				}
				section = e.section
				body = append(body, row{}, styled(bold, heading(section, c, more)))
			}
			if i == v.Selected {
				selected = len(body)
			}
			if e.approval != nil {
				body = append(body, cols.approval(*e.approval, i == v.Selected))
				continue
			}
			if e.section == inbox {
				body = append(body, cols.inbox(*e.story, i == v.Selected))
				if r := raisedBy(*e.story); r != "" {
					body = append(body, plain(wrapList("    "+r+", awaiting confirmation", width, detailIndent)...)...)
				}
				body = append(body, plain(findingLines(*e.story, width)...)...)
				if h := e.story.Hold; h != nil && !h.Parked && h.Recovery != "" {
					body = append(body, plain(wrapList("    recovery: "+h.Recovery, width, detailIndent)...)...)
				}
				continue
			}
			body = append(body, cols.story(*e.story, i == v.Selected))
			if h := e.story.Hold; h != nil && h.Reason != "" {
				body = append(body, plain(indentWrap("    why: "+h.Reason, width, detailIndent)...)...)
			}
			if w := e.story.Waiting; w != nil && !cols.showsWait(*e.story) {
				body = append(body, plain(indentWrap("    waits: "+*w, width, detailIndent)...)...)
			}
			if q := e.story.Queue; q != "" {
				body = append(body, plain(wrapList("    queued: "+q, width, detailIndent)...)...)
			}
			body = append(body, plain(findingLines(*e.story, width)...)...)
		}
		if section == next && more > 0 {
			body = append(body, overflow)
		}
		if len(entries) == 0 {
			body = append(body, row{}, row{text: "No active stories"})
		}
		if cands := candidateRows(f.Candidates, width); len(cands) > 0 {
			body = append(append(body, row{}), cands...)
		}
		if height == 0 && !f.NoWorkflows {
			body = append(append(body, row{}), flowCategoryRows(f)...)
		}
		if f.NoWorkflows {
			body = append(body, row{}, row{text: "no workflows"})
			for _, id := range f.Sessions {
				body = append(body, row{text: "  session " + id})
			}
		}
		if c := f.Constraint; c != nil {
			body = append(body, plain(wrap(c.Line(), width)...)...)
		}
		body = window(body, selected, height, len(lines)+1)
	}
	if v.Flow {
		footer = "arrows scroll  Tab views  m mine/all  q quit"
	}
	if v.Detail || v.Flow {
		if v.Detail {
			footer = "arrows scroll  Enter back  Tab views  m mine/all  q quit"
		}
		if height > 0 {
			lines = tighten(lines, height-1-len(body))
			n := max(1, height-len(lines)-1)
			v.Scroll = min(max(v.Scroll, 0), max(0, len(body)-n))
			body = body[v.Scroll:min(v.Scroll+n, len(body))]
		}
	}
	lines = append(lines, body...)
	if height > 0 {
		lines = append(lines, row{text: footer})
		lines = lines[:min(len(lines), height)]
	}
	return lines, v.Scroll
}

const limitPreview = 5

func limitRows(limits []factory.FlowBreach, width int) []row {
	if len(limits) == 0 {
		return nil
	}
	out := []row{{}, styled(bold, fmt.Sprintf("Over flow limits (%d)", len(limits)))}
	for _, b := range limits[:min(len(limits), limitPreview)] {
		out = append(out, plain(indentWrap("  "+frame.FlowLimitLine(b), width, detailIndent)...)...)
	}
	if more := len(limits) - limitPreview; more > 0 {
		out = append(out, row{text: fmt.Sprintf("  +%d more (satelle status --json, flow_limits)", more)})
	}
	return append(out, row{})
}

func flowCategoryRows(f frame.Frame) []row {
	lines := frame.FlowCategoryLines(frame.FlowByCategory(f))
	return append([]row{styled(bold, lines[0])}, plain(lines[1:]...)...)
}

func flowViewRows(f frame.Frame, width int) []row {
	out := append(flowCategoryRows(f), row{})
	if f.Phases == nil {
		return append(out, row{text: "No flow figures in this frame"})
	}
	for _, line := range frame.PhaseLines(*f.Phases) {
		out = append(out, plain(indentWrap(line, width, detailIndent)...)...)
	}
	return out
}

func tighten(lines []row, limit int) []row {
	out := slices.Clone(lines)
	for i := len(out) - 1; i >= 0 && len(out) > limit; i-- {
		if out[i].text == "" {
			out = slices.Delete(out, i, i+1)
		}
	}
	return out
}

// driverLine is the header line of the build satelle serve runs: its
// version and commit, whether it runs, and whether the compared member's
// main is ahead of it (landed changes it does not run yet).
func driverLine(d frame.Driver) string {
	commit := "no commit"
	if d.Commit != "" {
		commit = fmt.Sprintf("%.7s", d.Commit)
		if d.Modified {
			commit += "+modified"
		}
	}
	running := "running"
	if !d.Running {
		running = "not running"
	}
	if d.PID > 0 {
		running += fmt.Sprintf(" pid %d", d.PID)
	}
	if d.Role != "" {
		running += ", " + d.Role
	}
	line := fmt.Sprintf("driver %s %s %s (%s)  %s", cmp.Or(d.Version, "?"), commit, buildKind(d.Build), running, releaseStanding(d))
	member := cmp.Or(d.Member, "member")
	switch d.State {
	case frame.DriverCurrent:
		line += fmt.Sprintf("  %s main current", member)
	case frame.DriverBehind:
		line += fmt.Sprintf("  %s main %.7s is %d ahead", member, d.Main, d.Ahead)
	default:
		line += "  main ? (" + cmp.Or(d.Why, "unknown") + ")"
	}
	return line
}

func buildKind(kind string) string {
	if kind == "" {
		return "unknown build"
	}
	return kind + " build"
}

func releaseStanding(d frame.Driver) string {
	switch {
	case d.Latest == "":
		return "latest release unknown"
	case d.Releases > 0:
		n := "releases"
		if d.Releases == 1 {
			n = "release"
		}
		return fmt.Sprintf("%d %s behind release %s", d.Releases, n, d.Latest)
	}
	return "latest release " + d.Latest
}

// backupsLine names the backup agents in use (SPEC 22.3 decision 3): each
// with the item it serves, the agent it stands in for and, when its use is
// paid, that it is.
// flowLines are the unstarted work against the factory's limit, the stories
// raised over it that wait for a person, and the deferred story files still
// waiting, oldest first.
func flowLines(fl frame.Flow) []string {
	out := []string{frame.FieldOpenWork + ": " + fl.OpenValue()}
	for _, a := range fl.AwaitingPerson {
		what := a.ID
		if a.Title != "" {
			what += " \"" + a.Title + "\""
		}
		out = append(out, fmt.Sprintf("  waiting for a person %s raised by %s at %s; satelle story confirm %s (a person)", what, a.RaisedBy, a.At, a.ID))
	}
	for _, d := range fl.Deferred {
		what := cmp.Or(d.Source, "-")
		if d.Title != "" {
			what += " \"" + d.Title + "\""
		}
		out = append(out, fmt.Sprintf("  deferred %s by %s since %s (sha256 %.12s)", what, d.Actor, d.At, d.SHA256))
	}
	out = append(out, openWorkLines(fl)...)
	if v := fl.Velocity; v != nil {
		out = append(out, velocityLines(fl.VelocityWindow, *v)...)
	}
	if fl.StaleAge != "" {
		out = append(out, staleLines(fl.StaleAge, fl.Stale)...)
	}
	if fl.StaleAfter != "" {
		out = append(out, unstartedLines(fl.StaleAfter, fl.Unstarted)...)
	}
	if len(fl.Substrate) > 0 {
		out = append(out, substrateLine(fl.Substrate))
	}
	if len(fl.Flakes) > 0 {
		out = append(out, fmt.Sprintf("flaky tests over %s (failed, then passed alone):", fl.Window))
	}
	for _, t := range fl.Flakes {
		out = append(out, fmt.Sprintf("  %d  %s %s (%s)", t.Count, t.Package, t.Test, t.Gate))
	}
	return out
}

func backupsLine(bs []frame.Backup) string {
	var parts []string
	for _, b := range bs {
		agent := b.Agent
		if b.Spend != "" {
			agent += " (" + b.Spend + ")"
		}
		parts = append(parts, fmt.Sprintf("%s for %s on %s at %s", agent, b.InsteadOf, b.Item, cmp.Or(b.Station, "?")))
	}
	return "backups in use: " + strings.Join(parts, ", ")
}

// counts is the summary line: active work first, then the totals that stand
// in for rows (parked, queued, done). Gates and waits show when present.
func counts(c frame.Counts) string {
	parts := []string{fmt.Sprintf("%d running", c.Running)}
	if c.Gates > 0 {
		parts = append(parts, fmt.Sprintf("%d gates", c.Gates))
	}
	if c.Waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", c.Waiting))
	}
	parts = append(parts, fmt.Sprintf("%d held", c.Held), fmt.Sprintf("%d approvals", c.Approvals),
		fmt.Sprintf("%d parked", c.Parked), fmt.Sprintf("%d queued", c.Queued), fmt.Sprintf("%d done", c.Done))
	return strings.Join(parts, "  ")
}

func heading(section string, c frame.Counts, more int) string {
	switch section {
	case inProgress:
		return fmt.Sprintf("In progress (%d)", c.Running+c.Gates+c.Waiting)
	case attention:
		return fmt.Sprintf("Held (%d)", c.Held)
	case approvals:
		return fmt.Sprintf("Requests waiting (%d)", c.Approvals)
	case inbox:
		if c.Inbox == nil {
			return "Inbox (0)"
		}
		return "Inbox: " + inboxCounts(*c.Inbox)
	}
	return fmt.Sprintf("Next (%d of %d queued)", c.Queued-more, c.Queued)
}

func approvalExtra(a frame.Approval) []string {
	extra := []string{"satelle answer " + a.ID + " ANSWER"}
	if len(a.Options) > 0 {
		extra = append(extra, "Options: "+strings.Join(a.Options, " | "))
	}
	if s := a.Screening; s != nil {
		extra = append(extra, "Screening: "+s.Verdict+" "+s.Screener+" "+s.Family)
	}
	return extra
}

func requestExtra(a frame.Approval, option int) []string {
	var extra []string
	if a.Why != "" {
		extra = append(extra, "Why: "+a.Why)
	}
	if len(a.Act) > 0 {
		extra = append(extra, "Act: satelle "+strings.Join(a.Act, " "))
	}
	if choices := Choices(a); a.Kind == "decision" && len(choices) > 0 {
		option = optionIndex(a, option)
		for i, c := range choices {
			line := "  [ ] " + c.ID
			if i == option {
				line = "  [x] " + c.ID
			}
			if c.Label != "" {
				line += " (" + c.Label + ")"
			}
			if len(c.Act) > 0 {
				line += ": satelle " + strings.Join(c.Act, " ")
			}
			extra = append(extra, line)
		}
		extra = append(extra, "Keys: o next option  a choose "+choices[option].ID+"  d deny")
	} else {
		extra = append(extra, "Keys: a approve  d deny")
	}
	if a.Failure != "" {
		extra = append(extra, "Last act failed: "+a.Failure)
	}
	return append(extra, approvalExtra(a)...)
}

func Choices(a frame.Approval) []frame.Choice {
	if len(a.Choices) > 0 {
		return a.Choices
	}
	out := make([]frame.Choice, len(a.Options))
	for i, id := range a.Options {
		out[i] = frame.Choice{ID: id}
	}
	return out
}

func optionIndex(a frame.Approval, option int) int {
	n := len(Choices(a))
	if n == 0 {
		return 0
	}
	return ((option % n) + n) % n
}

func requestDetail(a frame.Approval, option, width int) []string {
	body := wrap(a.ID+"  "+needKind(a)+" ("+a.Kind+")  "+a.Item, width)
	if a.Asker != "" {
		body = append(body, wrap("Asked by "+a.Asker+" at "+cmp.Or(a.Raised, "-"), width)...)
	}
	body = append(body, wrap(a.Question, width)...)
	for _, e := range a.Evidence {
		body = append(body, wrap("  "+e, width)...)
	}
	for _, line := range requestExtra(a, option) {
		body = append(body, wrap(line, width)...)
	}
	return body
}

func approvalDetail(a frame.Approval, width int) []string {
	body := wrap(a.ID+"  "+a.Kind+"  "+a.Item, width)
	body = append(body, wrap(a.Question, width)...)
	for _, line := range approvalExtra(a) {
		body = append(body, wrap(line, width)...)
	}
	return body
}

func cursor(selected bool) string {
	if selected {
		return "> "
	}
	return "  "
}

func window[T any](lines []T, selected, height, reserved int) []T {
	if height <= 0 {
		return lines
	}
	n := max(1, height-reserved)
	start := min(max(0, selected-n/2), max(0, len(lines)-n))
	return lines[start:min(start+n, len(lines))]
}

// The fraction is one-based. '#' marks stations passed, '>' the current
// station. A return moves the marker back; an unplaced item has no marker.
func progress(s frame.Story) string {
	i, n := slices.Index(s.Route, s.Station), len(s.Route)
	if i < 0 || s.Station == "" {
		return "[........] -/-"
	}
	pos := i * 8 / n
	return fmt.Sprintf("[%s>%s] %d/%d", strings.Repeat("#", pos), strings.Repeat(".", 7-pos), i+1, n)
}

func who(s frame.Story) string {
	if s.Who == nil {
		return "-"
	}
	name := s.Who.Agent
	if s.Who.Person != "" {
		name = s.Who.Person
	}
	if s.Who.Host != "" {
		name += "@" + s.Who.Host
	}
	return name
}

func detail(s frame.Story, width int) []string {
	lines := wrap(s.ID+"  "+s.Title, width)
	lines = append(lines, fmt.Sprintf("%s  %s  round %d  rejections %d  would-refuse %d", s.State, s.Station, s.Round, s.Rejections, s.WouldRefuse))
	lines = append(lines, wrap("Route: "+cmp.Or(strings.Join(s.Route, " -> "), "unplaced"), width)...)
	if s.Who != nil {
		holder := "Holder: " + who(s) + " " + s.Who.Session
		if s.Who.InsteadOf != "" {
			holder += " (backup for " + s.Who.InsteadOf
			if s.Who.Spend != "" {
				holder += ", " + s.Who.Spend
			}
			holder += ")"
		}
		lines = append(lines, wrap(holder, width)...)
	}
	if s.Waiting != nil {
		lines = append(lines, wrap("Waiting: "+*s.Waiting, width)...)
	}
	if s.Queue != "" {
		lines = append(lines, wrap("Queued: "+s.Queue, width)...)
	}
	if h := s.Hold; h != nil {
		kind := "needs attention"
		if h.Parked {
			kind = "parked"
		}
		lines = append(lines, wrap("Held ("+kind+") at "+cmp.Or(h.Station, "-")+": "+cmp.Or(s.Obligation, "-"), width)...)
		lines = append(lines, wrap("Reason: "+cmp.Or(h.Reason, "-"), width)...)
		if h.Recovery != "" {
			lines = append(lines, wrap("Recovery: "+h.Recovery, width)...)
		}
	} else if s.Obligation != "" {
		lines = append(lines, wrap("Held: "+s.Obligation, width)...)
	}
	if s.Inbox != "" {
		lines = append(lines, fmt.Sprintf("Inbox: %s, revision %d", s.Inbox, s.Revision))
	}
	if r := raisedBy(s); r != "" {
		lines = append(lines, wrap("Unconfirmed: "+r+"; satelle story confirm "+s.ID+" queues it", width)...)
	}
	if f := s.FollowUpOf; f != nil {
		lines = append(lines, wrap("Follow-up of: "+frame.ParentLine(f), width)...)
	}
	for _, finding := range s.Findings {
		lines = append(lines, wrap("Finding: "+finding, width)...)
	}
	for _, risk := range s.Risk {
		lines = append(lines, wrap("Risk: "+strings.TrimSpace(risk), width)...)
	}
	if s.Candidate != "" {
		lines = append(lines, wrap("Candidate: "+s.Candidate+" (satelle show "+s.Candidate+")", width)...)
	}
	if u := s.Sessions; u != nil {
		t := u.Total
		lines = append(lines, wrap(fmt.Sprintf("Sessions: %d, %s: %s", t.Sessions, time.Duration(t.Seconds)*time.Second, factory.UsageText(t.Usage)), width)...)
		if n := len(u.Sessions); n > 0 {
			r := u.Sessions[n-1]
			lines = append(lines, wrap(fmt.Sprintf("Last session: %s epoch %d %s, %s: %s", r.Station, r.Epoch, cmp.Or(r.Agent, "-"), time.Duration(r.Seconds)*time.Second, factory.UsageText(r.Usage)), width)...)
		}
	}
	lines = append(lines, "Last events (newest first)")
	for _, e := range s.Events {
		lines = append(lines, fmt.Sprintf("#%d %s %s %s %s %s", e.Seq, e.Op, e.Actor, e.Station, e.Gate, e.Result))
		if e.Evidence != "" {
			lines = append(lines, wrap("  "+e.Evidence, width)...)
		}
	}
	return lines
}

// Keep ledger text on one line and out of terminal control sequences.
// Budget two cells for potentially wide non-ASCII characters.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}

func fit(s string, width int) int {
	for i, r := range s {
		width--
		if r >= 0x1100 {
			width--
		}
		if width < 0 {
			return i
		}
	}
	return len(s)
}

func clip(s string, width int) string {
	if width < 1 {
		return ""
	}
	s = clean(s)
	if width == 1 {
		return s[:fit(s, 1)]
	}
	if fit(s, width) < len(s) {
		return s[:fit(s, width-1)] + "~"
	}
	return s
}

func wrapList(s string, width int, indent string) []string {
	parts := strings.Split(clean(s), ", ")
	line := parts[0]
	var lines []string
	for _, p := range parts[1:] {
		if fit(line+", "+p, width) < len(line)+2+len(p) {
			lines = append(lines, indentWrap(line+",", width, indent)...)
			line = indent + p
			continue
		}
		line += ", " + p
	}
	return append(lines, indentWrap(line, width, indent)...)
}

func segments(line string, width int, indent string) []string {
	if width <= 0 || len(line) <= width {
		return []string{line}
	}
	parts := strings.Split(line, "  ")
	var out []string
	current := parts[0]
	for _, p := range parts[1:] {
		if len(current)+2+len(p) > width {
			out = append(out, current)
			current = indent + p
			continue
		}
		current += "  " + p
	}
	return append(out, current)
}

func wrap(s string, width int) []string {
	var lines []string
	for s = clean(s); s != ""; {
		n := fit(s, max(2, width))
		lines = append(lines, s[:n])
		s = s[n:]
	}
	return lines
}

func inboxCounts(in frame.Inbox) string {
	unconfirmed := ""
	if in.Unconfirmed > 0 {
		unconfirmed = fmt.Sprintf(", %d unconfirmed", in.Unconfirmed)
	}
	return fmt.Sprintf("%d inbox (%d returned, %d parked, %d held, %d submitted%s)", in.Total(), in.Returned, in.Parked, in.Held, in.Submitted, unconfirmed)
}

func raisedBy(s frame.Story) string {
	u := s.Unconfirmed
	if u == nil {
		return ""
	}
	at := u.At
	if t, err := time.Parse(time.RFC3339Nano, u.At); err == nil {
		at = t.UTC().Format("2006-01-02 15:04 UTC")
	}
	return "raised by " + u.RaisedBy + " at " + at
}

func findingLines(s frame.Story, width int) []string {
	var lines []string
	for _, finding := range s.Findings {
		lines = append(lines, clip("    finding: "+finding, width))
	}
	for _, risk := range s.Risk {
		lines = append(lines, clip("    "+strings.TrimSpace(risk), width))
	}
	return lines
}

func openWorkLines(fl frame.Flow) []string {
	line := fmt.Sprintf("  %d active, %d in backlog", fl.Active, fl.Backlog)
	if a := fl.OldestActive; a != nil {
		line += fmt.Sprintf("; oldest in progress %s %s (at %s)", a.ID, a.Age, cmp.Or(a.Station, "?"))
	}
	if b := fl.OldestBacklog; b != nil {
		line += fmt.Sprintf("; oldest in backlog %s %s", b.ID, b.Age)
	}
	return []string{line}
}

func velocityLines(window string, p factory.Period) []string {
	median := cmp.Or(p.MedianToDone, "none done")
	out := []string{fmt.Sprintf("velocity over %s: %.2f done/day (%d), %.2f raised/day (%d), median raise to done %s",
		window, p.DonePerDay, p.Done, p.RaisedPerDay, p.Raised, median)}
	if len(p.Complexity) == 0 {
		return out
	}
	out = append(out, fmt.Sprintf("complexity over %s: median %.1f rework rounds, %d of %d done stories revisited a station",
		window, p.MedianReworkRounds, p.StoriesWithRevisits, len(p.Complexity)))
	const shown = 10
	from := max(0, len(p.Complexity)-shown)
	for _, c := range p.Complexity[from:] {
		line := fmt.Sprintf("  %s  %d rework", c.ID, c.ReworkRounds)
		if len(c.Revisited) > 0 {
			line += ", revisited " + strings.Join(c.Revisited, ",")
		}
		if c.Files != nil && c.Lines != nil {
			line += fmt.Sprintf(", %d files, %d lines", *c.Files, *c.Lines)
		}
		out = append(out, line)
	}
	if from > 0 {
		out = append(out, fmt.Sprintf("  and %d earlier (status --json lists every one)", from))
	}
	return out
}

func staleLines(age string, stale []factory.StaleItem) []string {
	if len(stale) == 0 {
		return []string{fmt.Sprintf("stale (older than %s): none", age)}
	}
	out := []string{fmt.Sprintf("stale (older than %s): %d", age, len(stale))}
	for _, x := range stale {
		out = append(out, fmt.Sprintf("  %s %s %s at %s: %s", x.ID, x.Where, x.Age, cmp.Or(x.Station, "inbox"), x.Recovery))
	}
	return out
}

func unstartedLines(after string, stale []factory.StaleItem) []string {
	if len(stale) == 0 {
		return []string{fmt.Sprintf("unstarted past stale_after %s: none", after)}
	}
	out := []string{fmt.Sprintf("unstarted past stale_after %s: %d", after, len(stale))}
	for _, x := range stale {
		out = append(out, fmt.Sprintf("  %s %s %s at %s: %s", x.ID, x.Where, x.Age, x.Station, x.Recovery))
	}
	return out
}

func substrateLine(bytes map[string]int) string {
	var parts []string
	for _, m := range slices.Sorted(maps.Keys(bytes)) {
		parts = append(parts, fmt.Sprintf("%s %d", m, bytes[m]))
	}
	return "substrate every session receives (bytes): " + strings.Join(parts, ", ")
}

func wordWrap(line string, width int, indent string) []string {
	if width <= 0 || len(line) <= width {
		return []string{line}
	}
	lead := line[:len(line)-len(strings.TrimLeft(line, " "))]
	var out []string
	current := lead
	for _, word := range strings.Fields(line) {
		switch {
		case strings.TrimSpace(current) == "":
			current += word
		case len(current)+1+len(word) > width:
			out = append(out, current)
			current = indent + word
		default:
			current += " " + word
		}
	}
	return append(out, current)
}
