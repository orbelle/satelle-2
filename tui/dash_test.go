package tui

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/orbelle/satelle/v2/frame"
)

var widths = []int{60, 100, 140, 220}

var looks = []struct {
	name string
	look look
}{
	{"utf8", look{utf8: true}},
	{"utf8-colour", look{utf8: true, colour: true}},
	{"ascii", look{}},
	{"ascii-colour", look{colour: true}},
}

func shown(t *testing.T, f frame.Frame, v View, cols, rows int, lk look) (*model, string) {
	t.Helper()
	m := newModel(func(bool) (frame.Frame, error) { return f, nil }, Options{}, lk)
	m.Update(tea.WindowSizeMsg{Width: cols, Height: rows})
	m.Update(frameMsg{f: f})
	m.v = v
	m.Update(nil)
	return m, m.View().Content
}

func screen(t *testing.T, f frame.Frame, cols, rows int, lk look) []string {
	t.Helper()
	_, content := shown(t, f, View{}, cols, rows, lk)
	return strings.Split(content, "\n")
}

func bare(s string) string {
	return escape.ReplaceAllString(s, "")
}

func crowded() frame.Frame {
	f := backlog(66)
	route := []string{"backlog", "code", "unit", "done"}
	for i := range 24 {
		f.Stories = append(f.Stories, frame.Story{ID: fmt.Sprintf("sto_busy%04d", i), Title: "busy", Route: route, Station: "code", State: "running",
			Who: &frame.Who{Agent: "claude", Session: fmt.Sprintf("s%04d", i)}})
	}
	for i := range 30 {
		f.Candidates = append(f.Candidates, frame.Candidate{ID: fmt.Sprintf("cnd_%08d", i), Workflow: "release", Station: "land", State: "queued"})
	}
	return f
}

func TestAC11GoldenViewsAtSixtyAHundredOneFortyAndTwoTwentyColumnsInColourAndPlainUTF8AndASCII(t *testing.T) {
	for _, cols := range widths {
		for _, l := range looks {
			name := fmt.Sprintf("dash-%d-%s.txt", cols, l.name)
			_, content := shown(t, board(), View{}, cols, 0, l.look)
			golden(t, name, content+"\n")
		}
	}
	for _, l := range looks {
		_, content := shown(t, crowded(), View{}, 140, 40, l.look)
		golden(t, "dash-140x40-crowded-"+l.name+".txt", content+"\n")
	}
}

func TestAC1EachSectionIsATitledBorderedPanelAndPanelsInARowShareItsHeightAndWidth(t *testing.T) {
	titles := []string{"press", "Flow (5)", "Agents (3)", "In progress (2)", "Candidates (2)", "Held (1) and parked (1)"}
	for _, cols := range widths {
		for _, l := range looks {
			lines := screen(t, board(), cols, 0, l.look)
			g := l.look.glyphs()
			text := bare(strings.Join(lines, "\n"))
			for _, title := range titles {
				if !strings.Contains(text, g.border.TopLeft+g.border.Top+" "+title+" "+g.border.Top) {
					t.Fatalf("AC1: %d %s: no panel titled %q:\n%s", cols, l.name, title, text)
				}
			}
			want := min(cols, maxWidth)
			for _, line := range lines {
				line = strings.TrimLeft(bare(line), " ")
				if n := width(line); n != want {
					t.Fatalf("AC1: %d %s: a row is %d wide, not %d: %q", cols, l.name, n, want, line)
				}
				top := strings.HasPrefix(line, g.border.TopLeft)
				bottom := strings.HasPrefix(line, g.border.BottomLeft)
				inside := strings.HasPrefix(line, g.border.Left) && !top && !bottom
				if top && strings.Contains(line, g.border.Left+" ") || bottom && strings.Contains(line, g.border.Left+" ") ||
					inside && (strings.HasPrefix(line, g.border.TopLeft) || strings.HasSuffix(line, g.border.BottomRight)) {
					t.Fatalf("AC1: %d %s: panels in one row end on different lines: %q", cols, l.name, line)
				}
			}
		}
	}
	lines := screen(t, board(), 140, 0, look{utf8: true})
	if !strings.HasPrefix(lines[0], "╭─ press ") || !strings.HasSuffix(lines[0], "╮") || !strings.HasPrefix(lines[len(lines)-1], "╰") {
		t.Fatalf("AC1: corners are not rounded in UTF-8:\n%s", strings.Join(lines, "\n"))
	}
}

func TestAC2AWideTerminalGetsABoardOfOneSixtyColumnsCentred(t *testing.T) {
	for _, cols := range []int{161, 200, 220, 400} {
		margin := (cols - maxWidth) / 2
		for _, l := range looks {
			for _, line := range screen(t, board(), cols, 50, l.look) {
				line = bare(line)
				if strings.TrimLeft(line[:min(margin, len(line))], " ") != "" {
					t.Fatalf("AC2: %d columns: %q is not centred by %d columns", cols, line, margin)
				}
				if n := width(line[min(margin, len(line)):]); n > maxWidth {
					t.Fatalf("AC2: %d columns: a board line is %d wide: %q", cols, n, line)
				}
			}
			lines := screen(t, board(), cols, 0, l.look)
			if n := width(bare(lines[0])[margin:]); n != maxWidth {
				t.Fatalf("AC2: %d columns: the board is %d wide, not %d", cols, n, maxWidth)
			}
		}
	}
}

func topBorders(lines []string, g glyphs) [][]string {
	var rows [][]string
	title := regexp.MustCompile(regexp.QuoteMeta(g.border.TopLeft+g.border.Top+" ") + `(.*?) ` + regexp.QuoteMeta(g.border.Top))
	for _, line := range lines {
		line = strings.TrimSpace(bare(line))
		if !strings.HasPrefix(line, g.border.TopLeft+g.border.Top+" ") {
			continue
		}
		var names []string
		for _, m := range title.FindAllStringSubmatch(line, -1) {
			names = append(names, m[1])
		}
		rows = append(rows, names)
	}
	return rows
}

func TestAC3ThreeColumnsFromOneTwentyTwoFromEightyAndOneBelow(t *testing.T) {
	for _, l := range looks {
		g := l.look.glyphs()
		for _, cols := range []int{120, 140, 160} {
			want := [][]string{{"press", "Flow (5)", "Agents (3)"}, {"In progress (2)"}, {"Candidates (2)", "Held (1) and parked (1)"}}
			if got := topBorders(screen(t, board(), cols, 0, l.look), g); !slices.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("AC3: %d columns %s: rows %q, want %q", cols, l.name, got, want)
			}
		}
		for _, cols := range []int{80, 100, 119} {
			want := [][]string{{"press", "Agents (3)"}, {"Flow (5)"}, {"In progress (2)"}, {"Candidates (2)", "Held (1) and parked (1)"}}
			if got := topBorders(screen(t, board(), cols, 0, l.look), g); !slices.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("AC3: %d columns %s: rows %q, want %q", cols, l.name, got, want)
			}
		}
		for _, cols := range []int{20, 40, 60, 79} {
			lines := screen(t, board(), cols, 0, l.look)
			want := [][]string{{"press"}, {"Flow (5)"}, {"Agents (3)"}, {"In progress (2)"}, {"Candidates (2)"}, {"Held (1) and parked (1)"}}
			if got := topBorders(lines, g); cols >= 40 && !slices.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("AC3: %d columns %s: rows %q, want %q", cols, l.name, got, want)
			}
			for _, line := range lines {
				if n := width(bare(line)); n > cols {
					t.Fatalf("AC3: %d columns %s: a line is %d wide: %q", cols, l.name, n, line)
				}
			}
		}
	}
}

func panelLines(lines []string, title string) []string {
	var out []string
	at := -1
	for _, line := range lines {
		cells := []rune(bare(line))
		if at < 0 {
			if i := strings.Index(string(cells), " "+title+" "); i >= 0 {
				at = len([]rune(string(cells)[:i])) - 2
			}
			continue
		}
		if at >= len(cells) || cells[at] == '╰' || cells[at] == '+' {
			break
		}
		rest := string(cells[min(at+2, len(cells)):])
		end := strings.IndexAny(rest, "│|")
		if end < 0 {
			end = len(rest)
		}
		out = append(out, strings.TrimRight(rest[:end], " "))
	}
	return out
}

func TestAC4TheFlowPanelDrawsEachStationsCountAsABarScaledToTheLargestAndColouredByWhatWaits(t *testing.T) {
	lines := screen(t, board(), 140, 0, look{utf8: true})
	flow := panelLines(lines, "Flow (5)")
	text := strings.Join(flow, "\n")
	if !strings.Contains(strings.Join(flow, " "), "backlog → plan → code → unit → pr → approval → approved → done") {
		t.Fatalf("AC4: no pipeline of stations joined by arrows:\n%s", text)
	}
	bars := map[string]int{}
	for _, line := range flow {
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] != "→" && slices.Contains([]string{"backlog", "plan", "code", "unit", "pr", "approval", "approved", "done"}, f[0]) {
			n, err := strconv.Atoi(f[1])
			if err != nil {
				t.Fatalf("AC4: %q has no count", line)
			}
			bar := strings.Join(f[2:], "")
			if n == 0 && bar != "" || n > 0 && strings.Trim(bar, "█▏▎▍▌▋▊▉") != "" {
				t.Fatalf("AC4: %q: the bar is not block characters for its count", line)
			}
			bars[f[0]] = width(bar)
		}
	}
	if bars["code"] < 2*bars["unit"]-1 || bars["unit"] != bars["pr"] || bars["unit"] == 0 || bars["plan"] != 0 {
		t.Fatalf("AC4: bars are not scaled to the largest count: %v\n%s", bars, text)
	}
	coloured := strings.Join(screen(t, board(), 140, 0, look{utf8: true, colour: true}), "\n")
	for station, colour := range map[string]string{"code": "32", "unit": "33", "pr": "31"} {
		if !regexp.MustCompile(station + ` +\d+ \x1b\[` + colour + `m█`).MatchString(coloured) {
			t.Fatalf("AC4: the %s bar is not coloured %s:\n%s", station, colour, coloured)
		}
	}
	ascii := strings.Join(screen(t, board(), 140, 0, look{}), "\n")
	if !strings.Contains(ascii, "backlog -> plan -> code") || !regexp.MustCompile(`code +2 #+ `).MatchString(ascii) {
		t.Fatalf("AC4: no ASCII pipeline and bars:\n%s", ascii)
	}
}

func TestAC5AnItemInProgressShowsAnEighthBlockBarAndItsFieldsWithTheTitleCutOnce(t *testing.T) {
	f := board()
	f.Stories[0].Title = strings.Repeat("a long title ", 20)
	for _, cols := range widths {
		lines := screen(t, f, cols, 0, look{utf8: true})
		work := panelLines(lines, "In progress (2)")
		i := slices.IndexFunc(work, func(l string) bool { return strings.Contains(l, "sto_1a2b3c4d") })
		if i < 0 {
			t.Fatalf("AC5: %d: no row for the item:\n%s", cols, strings.Join(work, "\n"))
		}
		row := strings.Join(strings.Fields(work[i]), " ")
		if !strings.Contains(row, "sto_1a2b3c4d ██▍····· 3/8 code running r2/3 !1") || strings.Contains(row, "[") {
			t.Fatalf("AC5: %d: the row is not an eighth-block bar with its fields: %q", cols, work[i])
		}
		item := strings.Join(work[i:min(i+2, len(work))], " ")
		if !strings.Contains(item, "claude@nuc 7f3a") || !strings.Contains(item, "a long title") {
			t.Fatalf("AC5: %d: who or title missing: %q", cols, item)
		}
		title := work[i]
		if !strings.Contains(work[i], "a long") {
			title = work[i+1]
		}
		if strings.Count(title, "…") != 1 || !strings.HasSuffix(title, "…") {
			t.Fatalf("AC5: %d: the title is not cut once at the panel's width: %q", cols, title)
		}
	}
	waiting := strings.Join(screen(t, board(), 140, 0, look{utf8: true}), "\n")
	if !strings.Contains(waiting, "sto_00000001 ███▋···· 4/8 unit") {
		t.Fatalf("AC5: a waiting item's sub-step is not a partial cell:\n%s", waiting)
	}
	if ascii := strings.Join(screen(t, board(), 140, 0, look{}), "\n"); !strings.Contains(ascii, "sto_1a2b3c4d ##=..... 3/8 code") {
		t.Fatalf("AC5: no ASCII bar:\n%s", ascii)
	}
}

func header(t *testing.T, f frame.Frame) (plain, coloured string) {
	t.Helper()
	p := panelLines(screen(t, f, 140, 0, look{utf8: true}), f.Factory)
	c := screen(t, f, 140, 0, look{utf8: true, colour: true})
	return strings.Join(p, "\n"), strings.Join(c[:len(p)+1], "\n")
}

func TestAC6TheHeaderGivesDriverPolicyAndHubAsLabelledLinesColouredByHealth(t *testing.T) {
	f := board()
	plain, coloured := header(t, f)
	for _, want := range []string{"driver  2.0.0 0123456 running", "build   release, latest release 2.0.0", "main    app current", "policy  c03e1a observe", "hub     ok"} {
		if !slices.Contains(strings.Split(plain, "\n"), want) {
			t.Fatalf("AC6: no line %q:\n%s", want, plain)
		}
	}
	for _, want := range []string{"\x1b[32m2.0.0 0123456 running", "\x1b[32mrelease, latest release 2.0.0", "\x1b[32mapp current", "\x1b[33mc03e1a observe", "\x1b[32mok"} {
		if !strings.Contains(coloured, want) {
			t.Fatalf("AC6: %q missing:\n%s", want, coloured)
		}
	}
	f.Driver = &frame.Driver{Version: "2.0.0", Commit: "0123456789abcdef", Modified: true, Build: "dev", Latest: "2.0.3", Releases: 3, Running: false, Member: "app", Main: "fedcba9876543210", Ahead: 3, State: frame.DriverBehind}
	f.Mode, f.Hub = "enforce", frame.Hub{AgeMS: 4000}
	plain, coloured = header(t, f)
	if flat := strings.Join(strings.Fields(plain), " "); !strings.Contains(flat, "driver 2.0.0 0123456+modified not running build dev, 3 releases behind release 2.0.3 main app fedcba9, 3 ahead of the driver") {
		t.Fatalf("AC6: the driver and main lines:\n%s", plain)
	}
	for _, want := range []string{"\x1b[31m2.0.0 0123456+modified", "\x1b[33mdev, 3 releases behind", "\x1b[33mapp fedcba9, 3 ahead", "\x1b[32mc03e1a enforce", "\x1b[33mstale 4000ms"} {
		if !strings.Contains(coloured, want) {
			t.Fatalf("AC6: %q missing:\n%s", want, coloured)
		}
	}
	f.Driver.Running = true
	f.Driver.Latest, f.Driver.Releases, f.Driver.LatestWhy = "", 0, "no release check has answered yet"
	f.Invalid = &frame.InvalidPolicy{Revision: "c03e1a1234", Build: "2.0.0"}
	f.Hub = frame.Hub{UnreachableSince: "2026-12-18T09:00:00Z"}
	_, coloured = header(t, f)
	for _, want := range []string{"\x1b[33m2.0.0 0123456+modified", "\x1b[33mdev, latest release unknown", "\x1b[31mc03e1a enforce", "\x1b[31munreachable since"} {
		if !strings.Contains(coloured, want) {
			t.Fatalf("AC6: %q missing:\n%s", want, coloured)
		}
	}
}

func TestAC7NoEscapeWithoutColourTheSameLayoutAndASCIIOutsideAUTF8Locale(t *testing.T) {
	for _, cols := range widths {
		for _, utf := range []bool{true, false} {
			plain := screen(t, board(), cols, 0, look{utf8: utf})
			coloured := screen(t, board(), cols, 0, look{utf8: utf, colour: true})
			if strings.Contains(strings.Join(plain, "\n"), "\x1b") {
				t.Fatalf("AC7: %d: an escape without colour", cols)
			}
			if bare(strings.Join(coloured, "\n")) != strings.Join(plain, "\n") {
				t.Fatalf("AC7: %d: colour changes the layout", cols)
			}
			if !utf {
				for _, line := range plain {
					if i := strings.IndexFunc(line, func(r rune) bool { return r > 0x7e }); i >= 0 {
						t.Fatalf("AC7: %d: a non-ASCII character outside a UTF-8 locale: %q", cols, line)
					}
				}
			}
		}
	}
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }
	for _, tc := range []struct {
		vars map[string]string
		want bool
	}{
		{map[string]string{"LANG": "en_AU.UTF-8"}, true},
		{map[string]string{"LC_CTYPE": "C.utf8", "LANG": "C"}, true},
		{map[string]string{"LC_ALL": "C", "LANG": "en_AU.UTF-8"}, false},
		{map[string]string{"LANG": "POSIX"}, false},
		{map[string]string{}, false},
	} {
		if got := utf8Locale(env(tc.vars)); got != tc.want {
			t.Errorf("AC7: utf8Locale(%v) = %v", tc.vars, got)
		}
	}
	for _, tc := range []struct {
		terminal bool
		vars     map[string]string
		want     bool
	}{
		{true, map[string]string{"TERM": "xterm"}, true},
		{true, map[string]string{"TERM": "xterm", "NO_COLOR": "1"}, false},
		{true, map[string]string{"TERM": "dumb"}, false},
		{false, map[string]string{"TERM": "xterm"}, false},
	} {
		if got := colourful(tc.terminal, env(tc.vars)); got != tc.want {
			t.Errorf("AC7: colourful(%v, %v) = %v", tc.terminal, tc.vars, got)
		}
	}
	var piped bytes.Buffer
	read := func(bool) (frame.Frame, error) { return board(), nil }
	if err := once(read, Options{Once: true}, look{colour: colourful(false, env(nil)), utf8: true}, 80, &piped); err != nil {
		t.Fatal(err)
	}
	want, _ := dashboard(board(), View{}, 80, 0, look{utf8: true, colour: true})
	if strings.Contains(piped.String(), "\x1b") || piped.String() != bare(want)+"\n" {
		t.Fatalf("AC7: --once piped is not the plain board:\n%s", piped.String())
	}
}

func TestAC8OnAShortTerminalInProgressAndCandidatesShowWhatFitsAndCountTheRest(t *testing.T) {
	f := crowded()
	for _, rows := range []int{40, 50} {
		for _, l := range looks {
			lines := screen(t, f, 140, rows, l.look)
			if len(lines) > rows {
				t.Fatalf("AC8: %d rows: %d lines", rows, len(lines))
			}
			g := l.look.glyphs()
			text := bare(strings.Join(lines, "\n"))
			work := panelLines(lines, "In progress (26)")
			shownItems := 0
			for _, line := range work {
				if regexp.MustCompile(`^[> ] sto_`).MatchString(line) {
					shownItems++
				}
			}
			more := regexp.MustCompile(regexp.QuoteMeta(g.ellipsis) + ` (\d+) more stories`).FindStringSubmatch(strings.Join(work, "\n"))
			if more == nil || !strings.HasPrefix(work[len(work)-1], g.ellipsis) {
				t.Fatalf("AC8: %d rows %s: in progress does not end with how many more:\n%s", rows, l.name, text)
			}
			if n, _ := strconv.Atoi(more[1]); n+shownItems != len(View{}.ids(f))-2 {
				t.Fatalf("AC8: %d rows %s: %d shown and %d more of %d", rows, l.name, shownItems, n, len(View{}.ids(f))-2)
			}
			cands := panelLines(lines, "Candidates (30)")
			if !strings.Contains(cands[len(cands)-1], " more candidates") {
				t.Fatalf("AC8: %d rows %s: candidates do not end with how many more:\n%s", rows, l.name, text)
			}
			for _, want := range []string{"Agents (0)", "backlog 44", "26 running  1 held  1 approvals", "sto_held0001", "why: rounds; failed tests; round 3/3",
				"req_appr0001", "Parked (22)", "+17 more parked"} {
				if !strings.Contains(text, want) {
					t.Fatalf("AC8: %d rows %s: %q dropped from a panel that keeps its content:\n%s", rows, l.name, want, text)
				}
			}
		}
	}
}

func key(code rune) tea.KeyPressMsg {
	if code >= 'a' && code <= 'z' {
		return tea.KeyPressMsg{Code: code, Text: string(code)}
	}
	return tea.KeyPressMsg{Code: code}
}

func run(t *testing.T, m *model, cmd tea.Cmd) {
	t.Helper()
	for queue := []tea.Cmd{cmd}; len(queue) > 0; queue = queue[1:] {
		if queue[0] == nil {
			continue
		}
		switch msg := settle(queue[0]).(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case frameMsg, changedMsg:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

func settle(cmd tea.Cmd) tea.Msg {
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		return msg
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}

func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestAC9TheBubbleTeaModelDrivesTheKeysAResizeARefreshAndQuitting(t *testing.T) {
	f := board()
	var asked []bool
	m := newModel(func(mine bool) (frame.Frame, error) {
		asked = append(asked, mine)
		g := f
		if mine {
			g.View = "mine"
		}
		return g, nil
	}, Options{}, look{utf8: true})
	init := m.Init()
	if m.View().Content != "satelle tui: reading the ledger" || !m.View().AltScreen {
		t.Fatalf("AC9: before the first frame: %+v", m.View())
	}
	run(t, m, init)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	view := m.View().Content
	if !strings.Contains(view, "> sto_1a2b3c4d") || topBorders(strings.Split(view, "\n"), look{utf8: true}.glyphs())[0][1] != "Agents (3)" {
		t.Fatalf("AC9: the first frame at 100 columns:\n%s", view)
	}
	m.Update(tea.WindowSizeMsg{Width: 220, Height: 60})
	if view := m.View().Content; !strings.HasPrefix(view, strings.Repeat(" ", 30)+"╭─ press") {
		t.Fatalf("AC9: a resize does not re-lay the board at once:\n%s", view)
	}
	m.Update(key(tea.KeyDown))
	if view := m.View().Content; !strings.Contains(view, "> sto_00000001") || strings.Contains(view, "> sto_1a2b3c4d") {
		t.Fatalf("AC9: down does not select the next row:\n%s", view)
	}
	m.Update(key(tea.KeyUp))
	m.Update(key(tea.KeyEnter))
	if view := m.View().Content; !strings.Contains(view, "Story sto_1a2b3c4d") || !strings.Contains(view, "Route: backlog -> plan -> code") ||
		!strings.Contains(view, "arrows scroll  Enter back") {
		t.Fatalf("AC9: Enter does not open the details:\n%s", view)
	}
	m.Update(key(tea.KeyEnter))
	m.Update(key(tea.KeyTab))
	if view := m.View().Content; !strings.Contains(view, "Requests (1)") || !strings.Contains(view, "Activity [Requests] Flow") ||
		!strings.Contains(view, "> req_12345678 decision sto_00000001 Which plan?") || !strings.Contains(view, "[x] free") {
		t.Fatalf("AC9: Tab does not switch to requests:\n%s", view)
	}
	m.Update(key('o'))
	if view := m.View().Content; !strings.Contains(view, "[x] paid") {
		t.Fatalf("AC9: o does not step the decision's options:\n%s", view)
	}
	_, cmd := m.Update(key('a'))
	run(t, m, cmd)
	if view := m.View().Content; !strings.Contains(view, "answering is refused") {
		t.Fatalf("AC9: a without a ledger to answer in is not refused:\n%s", view)
	}
	m.Update(key(tea.KeyTab))
	if view := m.View().Content; !strings.Contains(view, "Activity Requests [Flow]") || !strings.Contains(view, "No flow figures in this frame") {
		t.Fatalf("AC9: Tab does not switch to flow:\n%s", view)
	}
	m.Update(key(tea.KeyTab))
	if view := m.View().Content; !strings.Contains(view, "[Activity] Requests Flow") || !strings.Contains(view, "In progress (2)") {
		t.Fatalf("AC9: Tab does not switch back:\n%s", view)
	}
	_, cmd = m.Update(key('m'))
	run(t, m, cmd)
	if !m.mine || asked[len(asked)-1] != true || !strings.Contains(m.View().Content, "view    mine") {
		t.Fatalf("AC9: m does not toggle mine: %v\n%s", asked, m.View().Content)
	}
	f.Stories[0].State, f.Stories[0].Station = "gates", "unit"
	_, cmd = m.Update(tickMsg{})
	run(t, m, cmd)
	if view := m.View().Content; !strings.Contains(view, "sto_1a2b3c4d ███▊···· 4/8 unit     gates") {
		t.Fatalf("AC9: the board does not refresh as the ledger changes:\n%s", view)
	}
	for _, k := range []tea.KeyPressMsg{key('q'), {Code: 'c', Mod: tea.ModCtrl}} {
		if _, cmd := m.Update(k); !quits(cmd) {
			t.Fatalf("AC9: %s does not quit", k)
		}
	}
	failing := newModel(func(bool) (frame.Frame, error) { return frame.Frame{}, os.ErrNotExist }, Options{}, look{})
	_, cmd = failing.Update(frameMsg{err: os.ErrNotExist})
	if !quits(cmd) || failing.err != os.ErrNotExist {
		t.Fatal("AC9: a read error does not end the program with it")
	}
	var out bytes.Buffer
	if err := once(func(bool) (frame.Frame, error) { return f, nil }, Options{Once: true}, look{}, 80, &out); err != nil || strings.Contains(out.String(), "\x1b[?1049h") {
		t.Fatalf("AC9: --once enters the program: %v %q", err, out.String())
	}
}

func TestAC9DetailScrollsWithinItsPanelOnAShortTerminal(t *testing.T) {
	m, view := shown(t, board(), View{Detail: true}, 100, 26, look{utf8: true})
	if !strings.Contains(view, "Story sto_1a2b3c4d") || !strings.Contains(view, "more lines") {
		t.Fatalf("AC9: a long detail is not cut with how much more:\n%s", view)
	}
	for range 40 {
		m.Update(key(tea.KeyDown))
	}
	if view := m.View().Content; !strings.Contains(view, "#41 claim claude code") || m.v.Scroll == 0 || m.v.Scroll > 20 {
		t.Fatalf("AC9: scrolling does not reach the last event or overruns (scroll %d):\n%s", m.v.Scroll, view)
	}
}

func TestAC10TheNewDirectModulesAreBubbleTeaAndLipGlossPinnedWithTheirLicences(t *testing.T) {
	mod, err := os.ReadFile("../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	before := []string{"github.com/aws/aws-sdk-go-v2", "github.com/aws/aws-sdk-go-v2/config", "github.com/aws/aws-sdk-go-v2/credentials",
		"github.com/aws/aws-sdk-go-v2/service/s3", "github.com/aws/smithy-go", "github.com/jackc/pgx/v5", "github.com/pelletier/go-toml/v2",
		"golang.org/x/sys", "golang.org/x/term", "modernc.org/sqlite"}
	pinned := regexp.MustCompile(`^v2\.\d+\.\d+$`)
	var added []string
	for _, line := range strings.Split(string(mod), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.Contains(line, "// indirect") || !strings.Contains(f[0], ".") || f[0] == "module" {
			continue
		}
		if !slices.Contains(before, f[0]) {
			added = append(added, f[0])
			if !pinned.MatchString(f[1]) {
				t.Errorf("AC10: %s is at %s, not a pinned v2 release", f[0], f[1])
			}
		}
	}
	if want := []string{"charm.land/bubbletea/v2", "charm.land/lipgloss/v2"}; !slices.Equal(added, want) {
		t.Fatalf("AC10: new direct modules %q, want %q", added, want)
	}
	notices, err := os.ReadFile("../THIRD_PARTY_NOTICES")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"charm.land/bubbletea/v2", "charm.land/lipgloss/v2", "github.com/charmbracelet/colorprofile",
		"github.com/charmbracelet/ultraviolet", "github.com/charmbracelet/x/ansi", "github.com/charmbracelet/x/term",
		"github.com/charmbracelet/x/termios", "github.com/charmbracelet/x/windows", "github.com/clipperhouse/displaywidth",
		"github.com/clipperhouse/uax29/v2", "github.com/lucasb-eyer/go-colorful", "github.com/mattn/go-runewidth",
		"github.com/muesli/cancelreader", "github.com/rivo/uniseg", "github.com/xo/terminfo"} {
		if !strings.Contains(string(mod), "\t"+m+" ") {
			t.Errorf("AC10: go.mod does not pin %s", m)
		}
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(m) + ` \(satelle tui\)\n\n(MIT License|The MIT License|Copyright)`).Match(notices) {
			t.Errorf("AC10: THIRD_PARTY_NOTICES lacks the licence of %s", m)
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			first, _, _ := strings.Cut(path, "/")
			if strings.Contains(first, ".") && !strings.HasPrefix(path, "github.com/orbelle/satelle/v2/") &&
				!slices.Contains([]string{"golang.org/x/term", "charm.land/bubbletea/v2", "charm.land/lipgloss/v2"}, path) {
				t.Fatalf("AC10: %s imports %s", file, path)
			}
		}
	}
}

func TestAC7ColourCutsNoCharacterAndKeepsThePlainLayoutAtEveryWidth(t *testing.T) {
	for cols := 30; cols <= 220; cols++ {
		for _, utf := range []bool{true, false} {
			plain := strings.Join(screen(t, board(), cols, 0, look{utf8: utf}), "\n")
			coloured := strings.Join(screen(t, board(), cols, 0, look{utf8: utf, colour: true}), "\n")
			if !utf8.ValidString(coloured) {
				t.Fatalf("AC7: %d utf8=%v: colour splits a character:\n%q", cols, utf, coloured)
			}
			if bare(coloured) != plain {
				t.Fatalf("AC7: %d utf8=%v: colour changes the layout:\n%s\n%s", cols, utf, bare(coloured), plain)
			}
		}
	}
}

func TestAC1AParkedStoryKeepsItsWholeIDWhenNothingIsHeld(t *testing.T) {
	f := frame.Frame{Factory: "press", Policy: "c03e1a", Mode: "observe", Hub: frame.Hub{OK: true}}
	for i := range 2 {
		f.Stories = append(f.Stories, frame.Story{ID: fmt.Sprintf("sto_0000000%d", i), Title: "Shelved", Route: []string{"queue", "done"},
			Station: "queue", State: "parked", Hold: &frame.Hold{Parked: true}})
	}
	for _, l := range looks {
		g := l.look.glyphs()
		held := strings.Join(panelLines(screen(t, f, 140, 0, l.look), "Held (0) and parked (2)"), "\n")
		held = bare(held)
		if !strings.Contains(held, "sto_00000000 queue Shelved") || !strings.Contains(held, "sto_00000001 queue Shelved") {
			t.Fatalf("AC1: %s: a parked ID is cut:\n%s", l.name, held)
		}
		if g.ellipsis != "~" && strings.Contains(held, "~") {
			t.Fatalf("AC1: %s: an ASCII marker in UTF-8:\n%s", l.name, held)
		}
	}
	f.Stories = append(f.Stories, frame.Story{ID: "sto_0123456789abcdef", Title: "Long", Route: []string{"queue", "done"},
		Station: "queue", State: "parked", Hold: &frame.Hold{Parked: true}})
	held := strings.Join(panelLines(screen(t, f, 140, 0, look{utf8: true}), "Held (0) and parked (3)"), "\n")
	if !strings.Contains(held, "sto_0123456… queue Long") || strings.Contains(held, "~") {
		t.Fatalf("AC1: a long ID is not cut once with the UTF-8 marker:\n%s", held)
	}
}

func TestAC5TheProgressHeadingIsWholeForAShortRoute(t *testing.T) {
	for _, route := range [][]string{{"queue", "done"}, {"queue", "code", "done"}, nil} {
		f := frame.Frame{Factory: "press", Policy: "c03e1a", Mode: "observe", Hub: frame.Hub{OK: true}}
		f.Stories = []frame.Story{{ID: "sto_00000001", Title: "First", Route: route, Station: "queue", State: "queued"}}
		for _, l := range looks {
			text := bare(strings.Join(screen(t, f, 140, 0, l.look), "\n"))
			if !strings.Contains(text, "Progress") || strings.Contains(text, "Prog"+l.look.glyphs().ellipsis) {
				t.Fatalf("AC5: route %v %s: the Progress heading is cut:\n%s", route, l.name, text)
			}
		}
	}
}
