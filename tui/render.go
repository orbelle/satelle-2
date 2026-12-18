// Package tui displays the same read-only frame as satelle status --json.
package tui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

type View struct {
	Approvals bool
	Selected  int
	Detail    bool
	Scroll    int
}

// Preview is how many queued stories the activity view lists; the rest of
// the backlog, parked and done stories are counts, never rows.
const Preview = 5

// Sections of the activity view, in priority order.
const (
	inProgress = "Running"
	attention  = "Held"
	approvals  = "Approvals"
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

// Render returns plain lines. A zero height means the whole list (--once).
func Render(f frame.Frame, v View, width, height int) []string {
	lines, _ := render(f, v, width, height)
	return lines
}

// The interactive view retains the clamped scroll position across resizes.
func render(f frame.Frame, v View, width, height int) ([]string, int) {
	rows, more := activity(f)
	hub := "ok"
	switch {
	case f.Hub.UnreachableSince != "":
		hub = "unreachable"
	case !f.Hub.OK:
		hub = fmt.Sprintf("stale %dms", f.Hub.AgeMS)
	}
	policy := cmp.Or(f.Policy, "-")
	factory := clip(f.Factory, 30)
	if f.Member != "" {
		factory += "  member " + clip(f.Member, 30)
	}
	header := fmt.Sprintf("%s  policy %.6s  %s  hub %s  %s", factory, policy, f.Mode, hub, f.View)
	tabs := "[Activity] Approvals"
	if v.Approvals {
		tabs = "Activity [Approvals]"
	}
	c := frame.Count(f.Stories, len(f.Approvals))
	var lines []string
	if f.Invalid != nil {
		for _, line := range f.Invalid.Lines() {
			lines = append(lines, wrap(line, width)...)
		}
	}
	lines = append(lines, header)
	if f.Hub.UnreachableSince != "" {
		lines = append(lines, wrapList("hub unreachable since "+f.Hub.UnreachableSince+", no claim or gate run starts until it answers", width, "  ")...)
	}
	if f.Primary != nil {
		lines = append(lines, f.Primary.Line())
	}
	if f.Driver != nil {
		lines = append(lines, driverLine(*f.Driver))
		if f.Driver.ReloadHold != "" {
			lines = append(lines, wrap("RELOAD HELD: "+f.Driver.ReloadHold, width)...)
		}
	}
	if len(f.Backups) > 0 {
		lines = append(lines, backupsLine(f.Backups))
	}
	if f.Pending != nil {
		lines = append(lines, f.Pending.Lines(width)...)
	}
	lines = append(lines, agentsLines(f.Agents)...)
	if f.Reload != "" {
		lines = append(lines, "reload: "+f.Reload)
	}
	if f.Flow != nil {
		for _, line := range flowLines(*f.Flow) {
			lines = append(lines, wordWrap(line, width, "      ")...)
		}
	}
	lines = append(lines, tabs, counts(c))
	if in := c.Inbox; in != nil {
		lines = append(lines, inboxCounts(*in))
	}
	var body []string
	footer := "Tab views  arrows select  Enter details  m mine/all  q quit"
	switch {
	case v.Approvals:
		v.Selected = max(0, min(v.Selected, len(f.Approvals)-1))
		for i, a := range f.Approvals {
			body = append(body, cursor(i == v.Selected)+a.ID+" "+a.Kind+" "+a.Item+" "+a.Question)
		}
		if len(body) == 0 {
			body = append(body, "No pending approvals")
		} else if v.Detail {
			body = approvalDetail(f.Approvals[v.Selected], width)
		} else {
			extra := approvalExtra(f.Approvals[v.Selected])
			body = append(window(body, v.Selected, height, len(lines)+1+len(extra)), extra...)
		}
	case v.Detail && v.Selected >= 0 && v.Selected < len(rows):
		if e := rows[v.Selected]; e.story != nil {
			body = detail(*e.story, width)
		} else {
			body = approvalDetail(*e.approval, width)
		}
	default:
		lines = append(lines, "  Story        Progress   i/n Station State r:round/rej !:would-refuse Who/Wait")
		selected, section := 0, ""
		overflow := fmt.Sprintf("  +%d more queued (satelle story list)", more)
		for i, e := range rows {
			if e.section != section {
				if section == next && more > 0 {
					body = append(body, overflow)
				}
				section = e.section
				body = append(body, heading(section, c, more))
			}
			if i == v.Selected {
				selected = len(body)
			}
			if e.approval != nil {
				a := e.approval
				body = append(body, cursor(i == v.Selected)+a.ID+" "+a.Kind+" "+a.Item+" "+a.Question)
				continue
			}
			if e.section == inbox {
				body = append(body, cursor(i == v.Selected)+inboxLine(*e.story))
				if r := raisedBy(*e.story); r != "" {
					body = append(body, wrapList("    "+r+", awaiting confirmation", width, "      ")...)
				}
				body = append(body, findingLines(*e.story, width)...)
				if h := e.story.Hold; h != nil && !h.Parked && h.Recovery != "" {
					body = append(body, wrapList("    recovery: "+h.Recovery, width, "      ")...)
				}
				continue
			}
			body = append(body, cursor(i == v.Selected)+storyLine(*e.story))
			if h := e.story.Hold; h != nil && h.Reason != "" {
				body = append(body, "    why: "+h.Reason)
			}
			if w := e.story.Waiting; w != nil && clip(*w, waitClip) != clean(*w) {
				body = append(body, wrap("    waits: "+*w, width)...)
			}
			if q := e.story.Queue; q != "" {
				body = append(body, wrapList("    queued: "+q, width, "      ")...)
			}
			body = append(body, findingLines(*e.story, width)...)
		}
		if section == next && more > 0 {
			body = append(body, overflow)
		}
		if len(rows) == 0 {
			body = append(body, "No active stories")
		}
		body = append(body, candidateLines(f.Candidates, width)...)
		if f.NoWorkflows {
			body = append(body, "no workflows")
			for _, id := range f.Sessions {
				body = append(body, "  session "+id)
			}
		}
		body = window(body, selected, height, len(lines)+1)
	}
	if v.Detail {
		footer = "arrows scroll  Enter back  Tab views  m mine/all  q quit"
		if height > 0 {
			n := max(1, height-len(lines)-1)
			v.Scroll = min(max(v.Scroll, 0), max(0, len(body)-n))
			body = body[v.Scroll:min(v.Scroll+n, len(body))]
		}
	}
	lines = append(lines, body...)
	if height > 0 {
		lines = append(lines, footer)
		lines = lines[:min(len(lines), height)]
	}
	for i, line := range lines {
		lines[i] = strings.TrimRight(clip(line, width), " ")
	}
	return lines, v.Scroll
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
	line := fmt.Sprintf("driver %s %s (%s)", cmp.Or(d.Version, "?"), commit, running)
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

// backupsLine names the backup agents in use (SPEC 22.3 decision 3): each
// with the item it serves, the agent it stands in for and, when its use is
// paid, that it is.
// flowLines are the open work against the factory's limit and the deferred
// story files still waiting, oldest first.
func flowLines(fl frame.Flow) []string {
	line := fmt.Sprintf("open work: %d (no limit)", fl.Open)
	if fl.Limit > 0 {
		state := "below the limit"
		if fl.Open >= fl.Limit {
			state = "at the limit: story new by an agent is deferred"
		}
		line = fmt.Sprintf("open work: %d of %d ([flow] open_limit), %s", fl.Open, fl.Limit, state)
	}
	out := []string{line}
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

// agentsLines shows each agent's availability on a line of its own, so
// every agent stays visible at any width (SPEC 22.3 decision 5): available
// (recovering once its cooling has passed, until its probe or next launch
// proves it), cooling until T with its cause, or in use as a backup for
// another agent with the items it serves; a paid one says so.
func agentsLines(as []frame.Agent) []string {
	if len(as) == 0 {
		return nil
	}
	out := []string{"agents:"}
	for _, a := range as {
		name := a.Agent
		if a.Spend != "" {
			name += " (" + a.Spend + ")"
		}
		switch a.State {
		case frame.AgentCooling:
			out = append(out, fmt.Sprintf("  %s cooling until %s (%s)", name, a.Until, cmp.Or(a.Cause, "?")))
		case frame.AgentBackup:
			out = append(out, fmt.Sprintf("  %s backup for %s on %s", name, strings.Join(a.InsteadOf, ", "), strings.Join(a.Items, ", ")))
		default:
			if a.Recovering {
				out = append(out, "  "+name+" available (recovering)")
			} else {
				out = append(out, "  "+name+" available")
			}
		}
	}
	return out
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
		return fmt.Sprintf("Approvals waiting (%d)", c.Approvals)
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

func window(lines []string, selected, height, reserved int) []string {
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

// waitClip is the width of a story line's waiting reason; a longer one is
// given whole on a waits line below it.
const waitClip = 16

func storyLine(s frame.Story) string {
	info := clip(who(s), 12)
	if s.Who != nil && s.Who.Session != "" {
		info += fmt.Sprintf(" %.4s", s.Who.Session)
	}
	if s.Waiting != nil {
		info += " " + clip(*s.Waiting, waitClip)
	}
	if s.Obligation != "" {
		info += " " + clip(s.Obligation, 16)
	}
	return fmt.Sprintf("%s %s %s %s r%d/%d !%d %s %s", s.ID, progress(s),
		clip(cmp.Or(s.Station, "unplaced"), 10), s.State, s.Round, s.Rejections, s.WouldRefuse, info, s.Title)
}

// candidateLines lists the unfinished release candidates below the
// stories: each with its station, state, stories and revision, and a held
// one's cause and reason, so an unattended train is never invisible.
const candidateWaitClip = 24

func candidateLines(cs []frame.Candidate, width int) []string {
	if len(cs) == 0 {
		return nil
	}
	lines := []string{"Candidates"}
	for _, c := range cs {
		line := fmt.Sprintf("  %s %s %s %s %d stories", c.ID, clip(c.Workflow, 12),
			clip(cmp.Or(c.Station, "unplaced"), 18), c.State, len(c.Stories))
		if c.Revision != "" {
			line += fmt.Sprintf(" rev %.7s", c.Revision)
		}
		switch {
		case c.Holder != "":
			line += " " + clip(c.Holder, 12)
		case c.Waiting != "":
			line += " " + clip(c.Waiting, candidateWaitClip)
		}
		lines = append(lines, line)
		if c.Holder == "" && c.Waiting != "" && clip(c.Waiting, candidateWaitClip) != clean(c.Waiting) {
			lines = append(lines, wrap("    waits: "+c.Waiting, width)...)
		}
		if len(c.Stories) > 0 {
			lines = append(lines, wrap("    carries "+strings.Join(c.Stories, " "), width)...)
		}
		if c.Obligation != "" {
			lines = append(lines, wrap("    held: "+strings.TrimSuffix(c.Obligation+": "+c.Reason, ": "), width)...)
		}
	}
	return lines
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
	for _, finding := range s.Findings {
		lines = append(lines, wrap("Finding: "+finding, width)...)
	}
	for _, risk := range s.Risk {
		lines = append(lines, wrap("Risk: "+strings.TrimSpace(risk), width)...)
	}
	if s.Candidate != "" {
		lines = append(lines, wrap("Candidate: "+s.Candidate+" (satelle show "+s.Candidate+")", width)...)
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
			lines = append(lines, wrap(line+",", width)...)
			line = indent + p
			continue
		}
		line += ", " + p
	}
	return append(lines, wrap(line, width)...)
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

func inboxLine(s frame.Story) string {
	return fmt.Sprintf("%s %s rev %d %s", s.ID, s.Inbox, s.Revision, s.Title)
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
		lines = append(lines, wrapList("    finding: "+finding, width, "      ")...)
	}
	for _, risk := range s.Risk {
		lines = append(lines, wrapList("    "+strings.TrimSpace(risk), width, "      ")...)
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
