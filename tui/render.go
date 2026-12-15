// Package tui displays the same read-only frame as satelle status --json.
package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/frame"
)

type View struct {
	Approvals bool
	Selected  int
	Detail    bool
	Scroll    int
}

func active(f frame.Frame) []frame.Story {
	var rows []frame.Story
	for _, s := range f.Stories {
		if s.State != "done" {
			rows = append(rows, s)
		}
	}
	return rows
}

// Render returns plain lines. A zero height means the whole list (--once).
func Render(f frame.Frame, v View, width, height int) []string {
	lines, _ := render(f, v, width, height)
	return lines
}

// The interactive view retains the clamped scroll position across resizes.
func render(f frame.Frame, v View, width, height int) ([]string, int) {
	rows := active(f)
	running, held := 0, 0
	for _, s := range rows {
		switch s.State {
		case "running":
			running++
		case "held":
			held++
		}
	}
	hub := "ok"
	if !f.Hub.OK {
		hub = fmt.Sprintf("stale %dms", f.Hub.AgeMS)
	}
	policy := cmp.Or(f.Policy, "-")
	header := fmt.Sprintf("%s  policy %.6s  %s  hub %s  %s", clip(f.Factory, 30), policy, f.Mode, hub, f.View)
	tabs := "[Stories] Approvals"
	if v.Approvals {
		tabs = "Stories [Approvals]"
	}
	lines := []string{header, fmt.Sprintf("%s  %d running  %d held  %d done  %d approvals",
		tabs, running, held, len(f.Stories)-len(rows), len(f.Approvals))}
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
		} else {
			a := f.Approvals[v.Selected]
			extra := []string{"satelle answer " + a.ID + " ANSWER"}
			if len(a.Options) > 0 {
				extra = append(extra, "Options: "+strings.Join(a.Options, " | "))
			}
			if s := a.Screening; s != nil {
				extra = append(extra, "Screening: "+s.Verdict+" "+s.Screener+" "+s.Family)
			}
			if v.Detail {
				body = wrap(a.Question, width)
				for _, line := range extra {
					body = append(body, wrap(line, width)...)
				}
			} else {
				body = append(window(body, v.Selected, height, len(lines)+1+len(extra)), extra...)
			}
		}
	case v.Detail && v.Selected >= 0 && v.Selected < len(rows):
		body = detail(rows[v.Selected], width)
	default:
		lines = append(lines, "  Story        Progress   i/n Station State r:round !:would-refuse Who/Wait")
		for i, s := range rows {
			body = append(body, cursor(i == v.Selected)+storyLine(s))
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
		body = window(body, v.Selected, height, len(lines)+1)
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

func storyLine(s frame.Story) string {
	info := clip(who(s), 12)
	if s.Who != nil && s.Who.Session != "" {
		info += fmt.Sprintf(" %.4s", s.Who.Session)
	}
	if s.Waiting != nil {
		info += " " + clip(*s.Waiting, 16)
	}
	if s.Obligation != "" {
		info += " " + clip(s.Obligation, 16)
	}
	return fmt.Sprintf("%s %s %s %s r%d !%d %s %s", s.ID, progress(s),
		clip(cmp.Or(s.Station, "unplaced"), 10), s.State, s.Round, s.WouldRefuse, info, s.Title)
}

// candidateLines lists the unfinished release candidates below the
// stories: each with its station, state, stories and revision, and a held
// one's cause and reason, so an unattended train is never invisible.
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
			line += " " + clip(c.Waiting, 24)
		}
		lines = append(lines, line)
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
	lines = append(lines, fmt.Sprintf("%s  %s  round %d  would-refuse %d", s.State, s.Station, s.Round, s.WouldRefuse))
	lines = append(lines, wrap("Route: "+cmp.Or(strings.Join(s.Route, " -> "), "unplaced"), width)...)
	if s.Who != nil {
		lines = append(lines, wrap("Holder: "+who(s)+" "+s.Who.Session, width)...)
	}
	if s.Waiting != nil {
		lines = append(lines, wrap("Waiting: "+*s.Waiting, width)...)
	}
	if s.Obligation != "" {
		lines = append(lines, wrap("Held: "+s.Obligation, width)...)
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

func wrap(s string, width int) []string {
	var lines []string
	for s = clean(s); s != ""; {
		n := fit(s, max(2, width))
		lines = append(lines, s[:n])
		s = s[n:]
	}
	return lines
}
