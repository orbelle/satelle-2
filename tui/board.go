package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/frame"
)

const (
	bold       = "1"
	dim        = "2"
	red        = "31"
	green      = "32"
	yellow     = "33"
	dimGreen   = "2;32"
	amber      = "38;5;214"
	alarmStyle = "5;1;97;41"
)

const (
	panelWidth   = 100
	gutter       = 2
	detailIndent = "      "
)

type span struct {
	from, to int
	style    string
}

type row struct {
	text  string
	spans []span
}

func (r *row) add(style, text string) {
	text = clean(text)
	if style != "" && text != "" {
		r.spans = append(r.spans, span{len(r.text), len(r.text) + len(text), style})
	}
	r.text += text
}

func (r *row) cell(style, text string, width int) {
	text = clip(text, width)
	r.add(style, text)
	r.text += strings.Repeat(" ", width-cells(text)+1)
}

func plain(lines ...string) []row {
	out := make([]row, len(lines))
	for i, line := range lines {
		out[i] = row{text: line}
	}
	return out
}

func styled(style, text string) row {
	var r row
	r.add(style, text)
	return r
}

func paint(text string, spans []span) string {
	var b strings.Builder
	at := 0
	for _, s := range spans {
		from, to := min(s.from, len(text)), min(s.to, len(text))
		if from < at || from >= to {
			continue
		}
		b.WriteString(text[at:from])
		b.WriteString("\x1b[" + s.style + "m")
		b.WriteString(text[from:to])
		b.WriteString("\x1b[0m")
		at = to
	}
	b.WriteString(text[at:])
	return b.String()
}

func stateStyle(state string) string {
	switch state {
	case "running", "gates":
		return green
	case "waiting", "queued":
		return yellow
	case "held":
		return red
	case "parked", "cancelled":
		return dim
	case "done":
		return dimGreen
	}
	return ""
}

func cells(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x1100 {
			n++
		}
	}
	return n
}

func indentWrap(s string, width int, indent string) []string {
	s = clean(s)
	var lines []string
	lead := ""
	for s != "" {
		n := fit(s, max(1, width-cells(lead)))
		if n == 0 {
			_, n = utf8.DecodeRuneInString(s)
		}
		if n == len(s) {
			return append(lines, lead+s)
		}
		cut := n
		if s[n] != ' ' {
			if j := strings.LastIndexByte(s[:n], ' '); j > len(s)-len(strings.TrimLeft(s, " ")) {
				cut = j
			}
		}
		lines = append(lines, lead+strings.TrimRight(s[:cut], " "))
		s, lead = strings.TrimLeft(s[cut:], " "), indent
	}
	return lines
}

func wrapRow(r row, width int, indent string) []row {
	if len(r.spans) == 0 {
		return plain(indentWrap(r.text, width, indent)...)
	}
	if cells(r.text) <= width {
		return []row{r}
	}
	type word struct {
		text, style string
	}
	var words []word
	for at := 0; at < len(r.text); {
		if r.text[at] == ' ' {
			at++
			continue
		}
		end := at + strings.IndexByte(r.text[at:]+" ", ' ')
		words = append(words, word{r.text[at:end], styleAt(r.spans, at)})
		at = end
	}
	var out []row
	var line row
	last := ""
	for _, w := range words {
		if line.text != "" && cells(line.text)+1+cells(w.text) > width {
			out = append(out, line)
			line, last = row{text: indent}, ""
		}
		if line.text != "" && line.text != indent {
			gap := ""
			if last == w.style {
				gap = w.style
			}
			line.add(gap, " ")
		}
		line.add(w.style, w.text)
		last = w.style
	}
	return append(out, line)
}

func styleAt(spans []span, at int) string {
	for _, s := range spans {
		if at >= s.from && at < s.to {
			return s.style
		}
	}
	return ""
}

func beside(left, right []row, leftWidth int) []row {
	out := make([]row, max(len(left), len(right)))
	for i := range out {
		var r row
		if i < len(left) {
			r = row{text: clip(left[i].text, leftWidth), spans: slices.Clone(left[i].spans)}
		}
		r.text += strings.Repeat(" ", leftWidth-cells(r.text)+gutter)
		if i < len(right) {
			for _, s := range right[i].spans {
				r.spans = append(r.spans, span{s.from + len(r.text), s.to + len(r.text), s.style})
			}
			r.text += right[i].text
		}
		out[i] = r
	}
	return out
}

func widest(rows []row) int {
	n := 0
	for _, r := range rows {
		n = max(n, cells(r.text))
	}
	return n
}

func agentLine(a frame.Agent) (string, string) {
	name := a.Agent
	if a.Spend != "" {
		name += " (" + a.Spend + ")"
	}
	switch a.State {
	case frame.AgentCooling:
		return fmt.Sprintf("%s cooling until %s (%s)", name, a.Until, cmp.Or(a.Cause, "?")), red
	case frame.AgentBackup:
		return fmt.Sprintf("%s backup for %s on %s", name, strings.Join(a.InsteadOf, ", "), strings.Join(a.Items, ", ")), ""
	}
	if a.Recovering {
		return name + " available (recovering)", ""
	}
	return name + " available", ""
}

func agentRows(as []frame.Agent, width int) []row {
	if len(as) == 0 {
		return nil
	}
	out := []row{styled(bold, "agents:")}
	for _, a := range as {
		text, style := agentLine(a)
		for _, piece := range indentWrap("  "+text, width, "    ") {
			body := strings.TrimLeft(piece, " ")
			r := row{text: piece[:len(piece)-len(body)]}
			r.add(style, body)
			out = append(out, r)
		}
	}
	return out
}

type columns struct {
	id, progress, station, state, rounds, refuse, info int
}

func info(s frame.Story) string {
	var parts []string
	if s.Who != nil {
		holder := who(s)
		if s.Who.Session != "" {
			holder += fmt.Sprintf(" %.4s", s.Who.Session)
		}
		parts = append(parts, holder)
	}
	if s.Waiting != nil {
		parts = append(parts, *s.Waiting)
	}
	if s.Obligation != "" {
		parts = append(parts, s.Obligation)
	}
	return cmp.Or(strings.Join(parts, " "), "-")
}

func rounds(s frame.Story) string {
	return fmt.Sprintf("r%d/%d", s.Round, s.Rejections)
}

func refusals(s frame.Story) string {
	return fmt.Sprintf("!%d", s.WouldRefuse)
}

func layout(entries []entry, width int) columns {
	c := columns{id: len("Story"), progress: len("Progress"), station: len("Station"), state: len("State"), rounds: len("r/rej"), refuse: len("!")}
	content := len("Who/Wait")
	for _, e := range entries {
		c.id = max(c.id, cells(e.id()))
		if e.story == nil || e.section == inbox {
			continue
		}
		s := *e.story
		c.progress = max(c.progress, cells(progress(s)))
		c.station = max(c.station, cells(cmp.Or(s.Station, "unplaced")))
		c.state = max(c.state, cells(s.State))
		c.rounds = max(c.rounds, cells(rounds(s)))
		c.refuse = max(c.refuse, cells(refusals(s)))
		content = max(content, cells(clean(info(s))))
	}
	c.id, c.progress, c.station = min(c.id, 12), min(c.progress, 16), min(c.station, 12)
	c.state, c.rounds, c.refuse = min(c.state, 9), min(c.rounds, 7), min(c.refuse, 4)
	rest := width - len(cursor(false)) - (c.id + c.progress + c.station + c.state + c.rounds + c.refuse + 7)
	c.info = min(content, max(10, min(32, rest/2)))
	return c
}

func (c columns) header() row {
	var r row
	r.add("", cursor(false))
	r.cell("", "Story", c.id)
	r.cell("", "Progress", c.progress)
	r.cell("", "Station", c.station)
	r.cell("", "State", c.state)
	r.cell("", "r/rej", c.rounds)
	r.cell("", "!", c.refuse)
	r.cell("", "Who/Wait", c.info)
	r.add("", "Title")
	return r
}

func (c columns) story(s frame.Story, selected bool) row {
	var r row
	r.add("", cursor(selected))
	r.cell("", s.ID, c.id)
	r.cell("", progress(s), c.progress)
	r.cell("", cmp.Or(s.Station, "unplaced"), c.station)
	r.cell(stateStyle(s.State), s.State, c.state)
	r.cell("", rounds(s), c.rounds)
	r.cell("", refusals(s), c.refuse)
	r.cell("", info(s), c.info)
	r.add("", s.Title)
	return r
}

func (c columns) showsWait(s frame.Story) bool {
	return cells(clean(info(s))) <= c.info
}

func (c columns) approval(a frame.Approval, selected bool) row {
	var r row
	r.add("", cursor(selected))
	r.cell("", a.ID, c.id)
	r.add("", a.Kind+" "+a.Item+" "+a.Question)
	return r
}

func (c columns) inbox(s frame.Story, selected bool) row {
	var r row
	r.add("", cursor(selected))
	r.cell("", s.ID, c.id)
	r.add(stateStyle(s.Inbox), s.Inbox)
	r.add("", fmt.Sprintf(" rev %d %s", s.Revision, s.Title))
	return r
}

const candidateWaitClip = 24

func candidateRows(cs []frame.Candidate, width int) []row {
	if len(cs) == 0 {
		return nil
	}
	var id, workflow, station, state, stories, rev int
	for _, c := range cs {
		id, workflow = max(id, cells(c.ID)), max(workflow, cells(c.Workflow))
		station, state = max(station, cells(cmp.Or(c.Station, "unplaced"))), max(state, cells(c.State))
		stories = max(stories, cells(candidateStories(c)))
		rev = max(rev, cells(candidateRevision(c)))
	}
	id, workflow, station, state = min(id, 12), min(workflow, 12), min(station, 18), min(state, 9)
	out := []row{styled(bold, "Candidates")}
	for _, c := range cs {
		var r row
		r.add("", cursor(false))
		r.cell("", c.ID, id)
		r.cell("", c.Workflow, workflow)
		r.cell("", cmp.Or(c.Station, "unplaced"), station)
		r.cell(stateStyle(c.State), c.State, state)
		r.cell("", candidateStories(c), stories)
		if rev > 0 {
			r.cell("", candidateRevision(c), rev)
		}
		switch {
		case c.Holder != "":
			r.add("", clip(c.Holder, 12))
		case c.Waiting != "":
			r.add("", clip(c.Waiting, candidateWaitClip))
		}
		out = append(out, r)
		var detail []string
		if c.Holder == "" && c.Waiting != "" && clip(c.Waiting, candidateWaitClip) != clean(c.Waiting) {
			detail = append(detail, indentWrap("    waits: "+c.Waiting, width, detailIndent)...)
		}
		if len(c.Stories) > 0 {
			detail = append(detail, indentWrap("    carries "+strings.Join(c.Stories, " "), width, detailIndent)...)
		}
		if c.Obligation != "" {
			detail = append(detail, indentWrap("    held: "+strings.TrimSuffix(c.Obligation+": "+c.Reason, ": "), width, detailIndent)...)
		}
		out = append(out, plain(detail...)...)
	}
	return out
}

func candidateStories(c frame.Candidate) string {
	return fmt.Sprintf("%d stories", len(c.Stories))
}

func candidateRevision(c frame.Candidate) string {
	if c.Revision == "" {
		return ""
	}
	return fmt.Sprintf("rev %.7s", c.Revision)
}
