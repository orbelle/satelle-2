package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/orbelle/satelle/v2/frame"
)

const (
	maxWidth  = 160
	wideWidth = 120
	midWidth  = 80
	labelW    = 8
	minShown  = 2
	gap       = 1
)

type look struct {
	colour, utf8 bool
}

type glyphs struct {
	border   lipgloss.Border
	arrow    string
	ellipsis string
	empty    string
	full     string
	partial  [8]string
}

func (lk look) glyphs() glyphs {
	if lk.utf8 {
		return glyphs{border: lipgloss.RoundedBorder(), arrow: " → ", ellipsis: "…", empty: "·", full: "█",
			partial: [8]string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉"}}
	}
	return glyphs{border: lipgloss.ASCIIBorder(), arrow: " -> ", ellipsis: "~", empty: ".", full: "#",
		partial: [8]string{"", "=", "=", "=", "=", "=", "=", "="}}
}

func utf8Locale(getenv func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := strings.ToLower(getenv(k)); v != "" {
			return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
		}
	}
	return false
}

var styles = map[string]lipgloss.Style{
	bold:     lipgloss.NewStyle().Bold(true),
	dim:      lipgloss.NewStyle().Faint(true),
	red:      lipgloss.NewStyle().Foreground(lipgloss.Red),
	green:    lipgloss.NewStyle().Foreground(lipgloss.Green),
	yellow:   lipgloss.NewStyle().Foreground(lipgloss.Yellow),
	dimGreen: lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Green),
}

var frameStyle = lipgloss.NewStyle().Foreground(lipgloss.BrightBlack)

func (lk look) paint(text string, spans []span) string {
	if !lk.colour {
		return text
	}
	var b strings.Builder
	at := 0
	for _, s := range spans {
		from, to := min(s.from, len(text)), min(s.to, len(text))
		if from < at || from >= to {
			continue
		}
		b.WriteString(text[at:from])
		b.WriteString(styles[s.style].Render(text[from:to]))
		at = to
	}
	b.WriteString(text[at:])
	return b.String()
}

func width(s string) int {
	return lipgloss.Width(s)
}

func cut(s string, w int, marker string) string {
	keep, tail := cutAt(s, w, marker)
	return keep + tail
}

func cutAt(s string, w int, marker string) (string, string) {
	if width(s) <= w {
		return s, ""
	}
	if w <= 0 {
		return "", ""
	}
	limit := w - width(marker)
	if limit < 0 {
		limit, marker = w, ""
	}
	used, end := 0, 0
	for i, r := range s {
		n := width(string(r))
		if used+n > limit {
			break
		}
		used, end = used+n, i+len(string(r))
	}
	return s[:end], marker
}

func (r row) cut(w int, marker string) row {
	keep, tail := cutAt(r.text, w, marker)
	if tail == "" && len(keep) == len(r.text) {
		return r
	}
	out := row{text: keep + tail, item: r.item}
	for _, s := range r.spans {
		if from, to := min(s.from, len(keep)), min(s.to, len(keep)); from < to {
			out.spans = append(out.spans, span{from, to, s.style})
		}
	}
	return out
}

func (lk look) line(r row, w int, g glyphs) string {
	r = r.cut(w, g.ellipsis)
	return lk.paint(r.text, r.spans)
}

func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-width(s)))
}

type panel struct {
	title  string
	rows   []row
	sel    int
	scroll int
	shrink bool
	fixed  int
	noun   string
	shown  int
}

func (p *panel) visible(g glyphs) []row {
	if len(p.rows) <= p.shown {
		return p.rows
	}
	fixed := min(p.fixed, max(0, p.shown-2))
	n := max(0, p.shown-1-fixed)
	start := p.scroll
	if p.sel >= 0 {
		start = 0
		if p.sel-fixed >= n {
			start = p.sel - fixed - n/2
		}
	}
	body := p.rows[fixed:]
	start = max(0, min(start, len(body)-n))
	hidden := slices.Concat(body[:start], body[start+n:])
	items := 0
	for _, r := range hidden {
		if r.item {
			items++
		}
	}
	more := fmt.Sprintf("%s %d more %s", g.ellipsis, items, p.noun)
	if items == 0 || p.noun == "" {
		more = fmt.Sprintf("%s %d more lines", g.ellipsis, len(hidden))
	}
	return slices.Concat(p.rows[:fixed], body[start:start+n], []row{styled(dim, more)})
}

func (lk look) top(title string, w int, g glyphs) string {
	if w < 2 {
		return strings.Repeat(g.border.Top, max(0, w))
	}
	title = cut(title, max(0, w-6), g.ellipsis)
	if title == "" {
		return lk.edge(g.border.TopLeft + strings.Repeat(g.border.Top, w-2) + g.border.TopRight)
	}
	rest := max(0, w-4-width(title)-1)
	head := g.border.TopLeft + g.border.Top + " "
	tail := " " + strings.Repeat(g.border.Top, rest) + g.border.TopRight
	if !lk.colour {
		return head + title + tail
	}
	return frameStyle.Render(head) + styles[bold].Render(title) + frameStyle.Render(tail)
}

func (lk look) edge(s string) string {
	if !lk.colour {
		return s
	}
	return frameStyle.Render(s)
}

func (lk look) draw(p *panel, w, h int, g glyphs) string {
	inner := max(0, w-2-2*gap)
	var lines []string
	for _, r := range p.visible(g) {
		lines = append(lines, lk.line(r, inner, g))
	}
	body := lipgloss.NewStyle().Border(g.border, false, true, true, true).Padding(0, gap).Width(w).Height(h + 1)
	if lk.colour {
		body = body.BorderForeground(lipgloss.BrightBlack)
	}
	return lk.top(p.title, w, g) + "\n" + body.Render(strings.Join(lines, "\n"))
}

func split(w, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = w / n
		if i < w%n {
			out[i]++
		}
	}
	return out
}

type slot struct {
	key string
	w   int
	p   *panel
}

func arrange(w int, focus bool) [][]slot {
	var keys [][]string
	switch {
	case w >= wideWidth:
		keys = [][]string{{"head", "flow", "agents"}, {"work"}, {"cands", "held"}}
	case w >= midWidth:
		keys = [][]string{{"head", "agents"}, {"flow"}, {"work"}, {"cands", "held"}}
	default:
		keys = [][]string{{"head"}, {"flow"}, {"agents"}, {"work"}, {"cands"}, {"held"}}
	}
	if focus {
		keys = slices.DeleteFunc(keys, func(r []string) bool { return r[0] == "work" || r[0] == "cands" || r[0] == "held" })
		keys = append(keys, []string{"focus"})
	}
	grid := make([][]slot, len(keys))
	for i, r := range keys {
		for j, wd := range split(w, len(r)) {
			grid[i] = append(grid[i], slot{key: r[j], w: wd})
		}
	}
	return grid
}

func rowHeight(r []slot) int {
	h := 0
	for _, s := range r {
		h = max(h, s.p.shown)
	}
	return h
}

func fitHeight(grid [][]slot, budget int) {
	total := 0
	for _, r := range grid {
		total += rowHeight(r) + 2
	}
	total = shrink(grid, total, budget, false)
	shrink(grid, total, budget, true)
}

func shrink(grid [][]slot, total, budget int, every bool) int {
	for total > budget {
		best := -1
		for i, r := range grid {
			h, ok := rowHeight(r), false
			for _, s := range r {
				if s.p.shown != h {
					continue
				}
				if !s.p.shrink && !every || h <= minShown {
					ok = false
					break
				}
				ok = true
			}
			if ok && (best < 0 || h > rowHeight(grid[best])) {
				best = i
			}
		}
		if best < 0 {
			return total
		}
		h := rowHeight(grid[best])
		for _, s := range grid[best] {
			if s.p.shown == h {
				s.p.shown--
			}
		}
		total--
	}
	return total
}

func dashboard(f frame.Frame, v View, termWidth, height int, lk look) (string, int) {
	if termWidth <= 0 {
		termWidth = midWidth
	}
	w := min(termWidth, maxWidth)
	margin := strings.Repeat(" ", (termWidth-w)/2)
	g := lk.glyphs()
	work, held, more := boardEntries(f)
	ordered := slices.Concat(work, held)
	focus := v.Requests || v.Flow || v.Detail && v.Selected >= 0 && v.Selected < len(ordered)
	grid := arrange(w, focus)
	for _, r := range grid {
		for i := range r {
			inner := max(1, r[i].w-2-2*gap)
			var p *panel
			switch r[i].key {
			case "head":
				p = headPanel(f, inner)
			case "flow":
				p = flowPanel(f, inner, g)
			case "agents":
				p = agentsPanel(f.Agents, inner)
			case "work":
				p = workPanel(f, work, more, selectedID(ordered, v), inner, g)
			case "cands":
				p = candidatesPanel(f.Candidates, inner)
			case "held":
				p = heldPanel(f, held, selectedID(ordered, v), inner, g)
			case "focus":
				p = focusPanel(f, v, ordered, inner)
			}
			if len(p.rows) == 0 {
				p.rows = []row{styled(dim, "none")}
			}
			p.shown = len(p.rows)
			r[i].p = p
		}
	}
	footer := height > 0
	if footer {
		fitHeight(grid, height-1)
	}
	var blocks []string
	scroll := 0
	for _, r := range grid {
		h := rowHeight(r)
		var cells []string
		for _, s := range r {
			if s.key == "focus" && s.p.shown < len(s.p.rows) {
				scroll = min(max(v.Scroll, 0), len(s.p.rows)-max(1, s.p.shown-1))
				s.p.scroll = scroll
			}
			cells = append(cells, lk.draw(s.p, s.w, h, g))
		}
		blocks = append(blocks, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
	}
	lines := strings.Split(strings.Join(blocks, "\n"), "\n")
	if footer {
		lines = append(lines[:min(len(lines), max(0, height-1))], lk.footer(v, w, g))
	}
	for i, line := range lines {
		lines[i] = strings.TrimRight(margin+line, " ")
	}
	return strings.Join(lines, "\n"), scroll
}

func (lk look) footer(v View, w int, g glyphs) string {
	var r row
	for i, tab := range []string{"Activity", "Requests", "Flow"} {
		if i > 0 {
			r.add("", " ")
		}
		if i == 1 && v.Requests || i == 2 && v.Flow || i == 0 && !v.Requests && !v.Flow {
			r.add(bold, "["+tab+"]")
		} else {
			r.add("", tab)
		}
	}
	keys := "Tab views  arrows select  Enter details  m mine/all  q quit"
	switch {
	case v.Detail:
		keys = "arrows scroll  Enter back  Tab views  m mine/all  q quit"
	case v.Flow:
		keys = "arrows scroll  Tab views  m mine/all  q quit"
	case v.Requests:
		keys = "Tab views  arrows select  Enter details  a approve  d deny  o option  m mine/all  q quit"
	}
	r.add(dim, "  "+keys)
	return lk.line(r, w, g)
}

func boardEntries(f frame.Frame) (work, held []entry, more int) {
	rows, more := activity(f)
	for _, e := range rows {
		if e.section == attention || e.section == approvals {
			held = append(held, e)
		} else {
			work = append(work, e)
		}
	}
	return work, held, more
}

func selectedID(ordered []entry, v View) string {
	if v.Selected < 0 || v.Selected >= len(ordered) {
		return ""
	}
	return ordered[v.Selected].id()
}

func kv(label, value, style string, inner int) []row {
	pieces := indentWrap(value, max(labelW, inner-labelW), "")
	out := make([]row, len(pieces))
	for i, piece := range pieces {
		lead := strings.Repeat(" ", labelW)
		if i == 0 {
			lead = pad(label, labelW)
		}
		out[i].add("", lead)
		out[i].add(style, piece)
	}
	return out
}

func headPanel(f frame.Frame, inner int) *panel {
	title := cmp.Or(clean(f.Factory), "satelle")
	if f.Member != "" {
		title += " / member " + clean(f.Member)
	}
	var rows []row
	if d := f.Driver; d != nil {
		rows = append(rows, kv("driver", driverValue(*d), driverStyle(*d), inner)...)
		build, style := buildValue(*d)
		rows = append(rows, kv("build", build, style, inner)...)
		main, style := mainValue(*d)
		rows = append(rows, kv("main", main, style, inner)...)
		if d.ReloadHold != "" {
			rows = append(rows, kv("reload", "HELD: "+d.ReloadHold, red, inner)...)
		}
	} else {
		rows = append(rows, kv("driver", "not recorded on this host", dim, inner)...)
	}
	policy, style := cmp.Or(fmt.Sprintf("%.6s", f.Policy), "-")+" "+cmp.Or(f.Mode, "-"), yellow
	switch {
	case f.Policy == "" || f.Invalid != nil:
		style = red
	case f.Mode == "enforce":
		style = green
	}
	rows = append(rows, kv("policy", policy, style, inner)...)
	hub, style := "ok", green
	switch {
	case f.Hub.UnreachableSince != "":
		hub, style = "unreachable since "+f.Hub.UnreachableSince+", no claim or gate run starts until it answers", red
	case !f.Hub.OK:
		hub, style = fmt.Sprintf("stale %dms", f.Hub.AgeMS), yellow
	}
	rows = append(rows, kv("hub", hub, style, inner)...)
	if f.View != "" {
		rows = append(rows, kv("view", f.View, "", inner)...)
	}
	if len(f.Hosts) > 0 {
		rows = append(rows, kv("hosts", strings.TrimPrefix(frame.HostsLine(f.Hosts), "hosts: "), "", inner)...)
	}
	if p := f.Primary; p != nil {
		style := yellow
		if p.Live {
			style = green
		}
		rows = append(rows, kv("primary", strings.TrimPrefix(p.Line(), "primary: "), style, inner)...)
	}
	if f.Reload != "" {
		rows = append(rows, kv("reload", f.Reload, "", inner)...)
	}
	if len(f.Backups) > 0 {
		rows = append(rows, kv("backups", strings.TrimPrefix(backupsLine(f.Backups), "backups in use: "), yellow, inner)...)
	}
	if f.Pending != nil {
		for _, line := range f.Pending.Lines(inner) {
			rows = append(rows, plain(indentWrap(line, inner, "  ")...)...)
		}
	}
	if f.Invalid != nil {
		for _, line := range f.Invalid.Lines() {
			for _, piece := range indentWrap(line, inner, "    ") {
				rows = append(rows, styled(red, piece))
			}
		}
	}
	return &panel{title: title, rows: rows, sel: -1}
}

func driverValue(d frame.Driver) string {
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
	return fmt.Sprintf("%s %s %s", cmp.Or(d.Version, "?"), commit, running)
}

func driverStyle(d frame.Driver) string {
	switch {
	case !d.Running:
		return red
	case d.Commit == "" || d.Modified:
		return yellow
	}
	return green
}

func buildValue(d frame.Driver) (string, string) {
	value := cmp.Or(d.Build, "unknown") + ", " + releaseStanding(d)
	switch {
	case d.Latest == "" && d.LatestWhy != "":
		return value + " (" + clean(d.LatestWhy) + ")", yellow
	case d.Latest == "" || d.Releases > 0:
		return value, yellow
	}
	return value, green
}

func mainValue(d frame.Driver) (string, string) {
	member := cmp.Or(d.Member, "member")
	switch d.State {
	case frame.DriverCurrent:
		return member + " current", green
	case frame.DriverBehind:
		return fmt.Sprintf("%s %.7s, %d ahead of the driver", member, d.Main, d.Ahead), yellow
	}
	return "? (" + cmp.Or(d.Why, "unknown") + ")", yellow
}

type pipeline struct {
	route  []string
	counts map[string]int
	states map[string]string
}

var urgency = []string{"held", "running", "gates", "waiting", "queued", "parked"}

func stationState(current, next string) string {
	ci, ni := slices.Index(urgency, current), slices.Index(urgency, next)
	if ci < 0 || ni >= 0 && ni < ci {
		return next
	}
	return current
}

func pipelines(f frame.Frame) ([]*pipeline, int) {
	var out []*pipeline
	byRoute := map[string]*pipeline{}
	unplaced := 0
	for _, s := range f.Stories {
		if s.State == "done" || s.State == "cancelled" || s.Inbox != "" {
			continue
		}
		if !slices.Contains(s.Route, s.Station) || s.Station == "" {
			unplaced++
			continue
		}
		key := strings.Join(s.Route, "\x00")
		p := byRoute[key]
		if p == nil {
			p = &pipeline{route: s.Route, counts: map[string]int{}, states: map[string]string{}}
			byRoute[key] = p
			out = append(out, p)
		}
		p.counts[s.Station]++
		p.states[s.Station] = stationState(p.states[s.Station], s.State)
	}
	return out, unplaced
}

func joinWrapped(parts []string, sep string, inner int) []string {
	var lines []string
	line := ""
	for _, p := range parts {
		switch {
		case line == "":
			line = p
		case width(line+sep+p) > inner:
			lines = append(lines, line)
			line = strings.TrimLeft(sep, " ") + p
		default:
			line += sep + p
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func bar(value, scale float64, cellsMax int, g glyphs) string {
	if value <= 0 || scale <= 0 || cellsMax <= 0 {
		return ""
	}
	eighths := max(1, int(value/scale*float64(cellsMax*8)+0.5))
	return strings.Repeat(g.full, eighths/8) + g.partial[eighths%8]
}

func flowPanel(f frame.Frame, inner int, g glyphs) *panel {
	pipes, unplaced := pipelines(f)
	largest, nameW, total := 1, 0, 0
	for _, p := range pipes {
		for _, st := range p.route {
			largest = max(largest, p.counts[st])
			nameW = max(nameW, width(clean(st)))
			total += p.counts[st]
		}
	}
	nameW = min(nameW, 16)
	countW := len(fmt.Sprint(largest))
	barW := max(1, inner-nameW-countW-2)
	var rows []row
	for i, p := range pipes {
		if i > 0 {
			rows = append(rows, row{})
		}
		var names []string
		for _, st := range p.route {
			names = append(names, clean(st))
		}
		for _, line := range joinWrapped(names, g.arrow, inner) {
			rows = append(rows, styled(bold, line))
		}
		for _, st := range p.route {
			var r row
			r.add("", pad(cut(clean(st), nameW, g.ellipsis), nameW)+" ")
			r.add("", fmt.Sprintf("%*d ", countW, p.counts[st]))
			r.add(stateStyle(p.states[st]), bar(float64(p.counts[st]), float64(largest), barW, g))
			rows = append(rows, r)
		}
	}
	if unplaced > 0 {
		rows = append(rows, row{text: fmt.Sprintf("unplaced %d", unplaced)})
	}
	if len(rows) > 0 {
		rows = append(rows, row{})
	}
	c := frame.Count(f.Stories, len(f.Approvals))
	for _, line := range joinWrapped(strings.Split(counts(c), "  "), "  ", inner) {
		rows = append(rows, row{text: line})
	}
	if c.Inbox != nil {
		rows = append(rows, plain(indentWrap(inboxCounts(*c.Inbox), inner, "  ")...)...)
	}
	if f.Flow != nil {
		for _, line := range flowLines(*f.Flow) {
			rows = append(rows, plain(indentWrap(line, inner, detailIndent)...)...)
		}
	}
	return &panel{title: fmt.Sprintf("Flow (%d)", total+unplaced), rows: rows, sel: -1}
}

func agentsPanel(as []frame.Agent, inner int) *panel {
	var rows []row
	for _, a := range as {
		text, style := agentLine(a)
		switch {
		case style != "":
		case a.State == frame.AgentBackup:
			style = yellow
		default:
			style = green
		}
		for _, piece := range indentWrap(text, inner, "  ") {
			body := strings.TrimLeft(piece, " ")
			r := row{text: piece[:len(piece)-len(body)]}
			r.add(style, body)
			rows = append(rows, r)
		}
	}
	return &panel{title: fmt.Sprintf("Agents (%d)", len(as)), rows: rows, sel: -1}
}

var substeps = map[string]int{"queued": 1, "parked": 1, "running": 3, "held": 4, "waiting": 5, "gates": 6}

func storyBar(s frame.Story, g glyphs) string {
	n := len(s.Route)
	i := slices.Index(s.Route, s.Station)
	if i < 0 || s.Station == "" {
		return strings.Repeat(g.empty, n)
	}
	if s.State == "done" {
		return strings.Repeat(g.full, n)
	}
	return strings.Repeat(g.full, i) + g.partial[cmp.Or(substeps[s.State], 1)] + strings.Repeat(g.empty, n-i-1)
}

func fraction(s frame.Story) string {
	i := slices.Index(s.Route, s.Station)
	if i < 0 || s.Station == "" {
		return "-/-"
	}
	return fmt.Sprintf("%d/%d", i+1, len(s.Route))
}

type workCols struct {
	id, bar, frac, station, state, rounds, refuse, info int
	stacked                                             bool
	g                                                   glyphs
}

func layoutWork(entries []entry, inner int, g glyphs) workCols {
	c := workCols{id: len("Story"), bar: 1, frac: 3, station: len("Station"), state: len("State"), rounds: len("r/rej"), refuse: len("!"), g: g}
	content := len("Who/Wait")
	for _, e := range entries {
		c.id = max(c.id, width(e.id()))
		if e.story == nil || e.section == inbox {
			continue
		}
		s := *e.story
		c.bar = max(c.bar, len(s.Route))
		c.frac = max(c.frac, len(fraction(s)))
		c.station = max(c.station, width(clean(cmp.Or(s.Station, "unplaced"))))
		c.state = max(c.state, len(s.State))
		c.rounds = max(c.rounds, len(rounds(s)))
		c.refuse = max(c.refuse, len(refusals(s)))
		content = max(content, width(clean(info(s))))
	}
	c.id, c.bar, c.station = min(c.id, 12), min(c.bar, 16), min(c.station, 14)
	c.frac = max(c.frac, len("Progress")-1-c.bar)
	c.state, c.rounds, c.refuse = min(c.state, 9), min(c.rounds, 7), min(c.refuse, 4)
	rest := inner - 2 - (c.id + c.bar + c.frac + c.station + c.state + c.rounds + c.refuse + 8)
	c.info = min(content, max(10, min(32, rest/2)))
	if rest-c.info < 16 {
		c.stacked, c.info = true, min(content, max(10, inner/2))
	}
	return c
}

func (c workCols) cell(r *row, style, text string, w int) {
	text = cut(clean(text), w, c.g.ellipsis)
	r.add(style, text)
	r.text += strings.Repeat(" ", w-width(text)+1)
}

func (c workCols) header() row {
	var r row
	r.add("", cursor(false))
	for _, h := range []struct {
		name string
		w    int
	}{{"Story", c.id}, {"Progress", c.bar + 1 + c.frac}, {"Station", c.station}, {"State", c.state},
		{"r/rej", c.rounds}, {"!", c.refuse}} {
		c.cell(&r, "", h.name, h.w)
	}
	if c.stacked {
		r.text = strings.TrimRight(r.text, " ")
	} else {
		c.cell(&r, "", "Who/Wait", c.info)
		r.add("", "Title")
	}
	r.spans = []span{{0, len(r.text), dim}}
	return r
}

func (c workCols) story(s frame.Story, selected bool) []row {
	var r row
	r.add("", cursor(selected))
	c.cell(&r, "", s.ID, c.id)
	c.cell(&r, stateStyle(s.State), storyBar(s, c.g), c.bar)
	c.cell(&r, "", fraction(s), c.frac)
	c.cell(&r, "", cmp.Or(s.Station, "unplaced"), c.station)
	c.cell(&r, stateStyle(s.State), s.State, c.state)
	c.cell(&r, "", rounds(s), c.rounds)
	c.cell(&r, "", refusals(s), c.refuse)
	r.item = true
	if c.stacked {
		r.text = strings.TrimRight(r.text, " ")
		var title row
		title.add("", "    ")
		title.add(dim, cut(clean(info(s)), c.info, c.g.ellipsis))
		title.add("", "  "+s.Title)
		return []row{r, title}
	}
	c.cell(&r, "", info(s), c.info)
	r.add("", s.Title)
	return []row{r}
}

func (c workCols) showsWait(s frame.Story) bool {
	return width(clean(info(s))) <= c.info
}

func (c workCols) inbox(s frame.Story, selected bool) row {
	var r row
	r.add("", cursor(selected))
	c.cell(&r, "", s.ID, c.id)
	r.add(stateStyle(s.Inbox), s.Inbox)
	r.add("", fmt.Sprintf(" rev %d %s", s.Revision, s.Title))
	r.item = true
	return r
}

func workPanel(f frame.Frame, entries []entry, more int, selected string, inner int, g glyphs) *panel {
	c := frame.Count(f.Stories, len(f.Approvals))
	p := &panel{title: fmt.Sprintf("In progress (%d)", c.Running+c.Gates+c.Waiting), sel: -1, shrink: true, noun: "stories"}
	cols := layoutWork(entries, inner, g)
	if len(entries) > 0 {
		p.rows, p.fixed = append(p.rows, cols.header()), 1
	}
	section := ""
	overflow := styled(dim, fmt.Sprintf("  +%d more queued (satelle story list)", more))
	for _, e := range entries {
		if e.section != section {
			if section == next && more > 0 {
				p.rows = append(p.rows, overflow)
			}
			if section != "" {
				p.rows = append(p.rows, row{})
			}
			if e.section != inProgress {
				p.rows = append(p.rows, styled(bold, heading(e.section, c, more)))
			}
			section = e.section
		}
		if e.id() == selected {
			p.sel = len(p.rows)
		}
		s := *e.story
		if e.section == inbox {
			p.rows = append(p.rows, cols.inbox(s, e.id() == selected))
			if r := raisedBy(s); r != "" {
				p.rows = append(p.rows, plain(wrapList("    "+r+", awaiting confirmation", inner, detailIndent)...)...)
			}
			p.rows = append(p.rows, plain(findingLines(s, inner)...)...)
			if h := s.Hold; h != nil && !h.Parked && h.Recovery != "" {
				p.rows = append(p.rows, plain(wrapList("    recovery: "+h.Recovery, inner, detailIndent)...)...)
			}
			continue
		}
		p.rows = append(p.rows, cols.story(s, e.id() == selected)...)
		if w := s.Waiting; w != nil && !cols.showsWait(s) {
			p.rows = append(p.rows, plain(indentWrap("    waits: "+*w, inner, detailIndent)...)...)
		}
		if q := s.Queue; q != "" {
			p.rows = append(p.rows, plain(wrapList("    queued: "+q, inner, detailIndent)...)...)
		}
		p.rows = append(p.rows, plain(findingLines(s, inner)...)...)
	}
	if section == next && more > 0 {
		p.rows = append(p.rows, overflow)
	}
	if len(entries) == 0 {
		p.rows = append(p.rows, row{text: "No active stories"})
	}
	if f.NoWorkflows {
		p.rows = append(p.rows, row{}, row{text: "no workflows"})
		for _, id := range f.Sessions {
			p.rows = append(p.rows, row{text: "  session " + id})
		}
	}
	return p
}

func candidatesPanel(cs []frame.Candidate, inner int) *panel {
	p := &panel{title: fmt.Sprintf("Candidates (%d)", len(cs)), sel: -1, shrink: true, noun: "candidates"}
	if rows := candidateRows(cs, inner); len(rows) > 1 {
		p.rows = rows[1:]
	}
	return p
}

func heldPanel(f frame.Frame, entries []entry, selected string, inner int, g glyphs) *panel {
	c := frame.Count(f.Stories, len(f.Approvals))
	p := &panel{title: fmt.Sprintf("Held (%d) and parked (%d)", c.Held, c.Parked), sel: -1, noun: "items"}
	var parked []frame.Story
	for _, s := range f.Stories {
		if s.State == "parked" && s.Inbox == "" {
			parked = append(parked, s)
		}
	}
	shownParked := parked[:min(len(parked), Preview)]
	idW, stationW := len("Story"), 0
	for _, e := range entries {
		idW = max(idW, width(clean(e.id())))
		if e.story != nil {
			stationW = max(stationW, width(clean(cmp.Or(e.story.Station, "-"))))
		}
	}
	for _, s := range shownParked {
		idW = max(idW, width(clean(s.ID)))
	}
	idW, stationW = min(idW, 12), min(stationW, 14)
	if n := len(f.FlowLimits); n > 0 {
		p.rows = append(p.rows, styled(bold, fmt.Sprintf("Over flow limits (%d)", n)))
		for _, b := range f.FlowLimits[:min(n, limitPreview)] {
			p.rows = append(p.rows, plain(indentWrap("  "+frame.FlowLimitLine(b), inner, detailIndent)...)...)
		}
		if more := n - limitPreview; more > 0 {
			p.rows = append(p.rows, styled(dim, fmt.Sprintf("  +%d more (satelle status --json, flow_limits)", more)))
		}
	}
	section := ""
	for _, e := range entries {
		if e.section != section {
			if len(p.rows) > 0 {
				p.rows = append(p.rows, row{})
			}
			if e.section == approvals {
				p.rows = append(p.rows, styled(bold, heading(approvals, c, 0)))
			}
			section = e.section
		}
		if e.id() == selected {
			p.sel = len(p.rows)
		}
		var r row
		r.add("", cursor(e.id() == selected))
		r.add("", pad(cut(clean(e.id()), idW, g.ellipsis), idW)+" ")
		r.item = true
		if a := e.approval; a != nil {
			r.add("", a.Kind+" "+a.Item+" "+a.Question)
			p.rows = append(p.rows, r)
			continue
		}
		s := *e.story
		r.add("", pad(cut(clean(cmp.Or(s.Station, "-")), stationW, g.ellipsis), stationW)+" ")
		r.add(red, cmp.Or(s.Obligation, s.State))
		r.add("", " "+s.Title)
		p.rows = append(p.rows, r)
		if h := s.Hold; h != nil && h.Reason != "" {
			p.rows = append(p.rows, plain(indentWrap("    why: "+h.Reason, inner, detailIndent)...)...)
		}
		p.rows = append(p.rows, plain(findingLines(s, inner)...)...)
	}
	if len(parked) > 0 {
		if len(p.rows) > 0 {
			p.rows = append(p.rows, row{})
		}
		p.rows = append(p.rows, styled(bold, fmt.Sprintf("Parked (%d)", len(parked))))
		for _, s := range shownParked {
			var r row
			r.add("", "  "+pad(cut(clean(s.ID), idW, g.ellipsis), idW)+" ")
			r.add(dim, cmp.Or(s.Station, "-")+" "+s.Title)
			p.rows = append(p.rows, r)
			if h := s.Hold; h != nil && h.Reason != "" {
				p.rows = append(p.rows, plain(indentWrap("    why: "+h.Reason, inner, detailIndent)...)...)
			}
		}
		if len(parked) > Preview {
			p.rows = append(p.rows, styled(dim, fmt.Sprintf("  +%d more parked (satelle story list)", len(parked)-Preview)))
		}
	}
	return p
}

func focusPanel(f frame.Frame, v View, ordered []entry, inner int) *panel {
	p := &panel{sel: -1, shrink: true, noun: "lines"}
	if v.Flow {
		p.title = "Flow"
		p.rows = flowViewRows(f, inner)
		return p
	}
	if v.Requests {
		p.title = fmt.Sprintf("Requests (%d)", len(f.Approvals))
		if len(f.Approvals) == 0 {
			p.rows = []row{{text: "No pending requests"}}
		} else if sel := max(0, min(v.Selected, len(f.Approvals)-1)); v.Detail {
			p.rows = plain(requestDetail(f.Approvals[sel], v.Option, inner)...)
		} else {
			for i, a := range f.Approvals {
				if i == sel {
					p.sel = len(p.rows)
				}
				p.rows = append(p.rows, row{text: cursor(i == sel) + a.ID + " " + a.Kind + " " + a.Item + " " + a.Question, item: true})
				for _, e := range a.Evidence {
					p.rows = append(p.rows, plain(indentWrap("    "+e, inner, detailIndent)...)...)
				}
			}
			for _, line := range requestExtra(f.Approvals[sel], v.Option) {
				p.rows = append(p.rows, plain(wordWrap(line, inner, "  ")...)...)
			}
		}
		if v.Notice != "" {
			p.rows = append(p.rows, plain(wordWrap(v.Notice, inner, "  ")...)...)
		}
		return p
	}
	e := ordered[v.Selected]
	if e.story != nil {
		p.title = "Story " + clean(e.story.ID)
		p.rows = plain(detail(*e.story, inner)...)
		return p
	}
	p.title = "Approval " + clean(e.approval.ID)
	p.rows = plain(approvalDetail(*e.approval, inner)...)
	return p
}
