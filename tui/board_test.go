package tui

import (
	"bytes"
	"context"
	"flag"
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

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

var update = flag.Bool("update", false, "rewrite the golden renders under testdata")

var escape = regexp.MustCompile("\x1b\\[[0-9;]*m")

func board() frame.Frame {
	f := fixture()
	f.Driver = &frame.Driver{Version: "2.0.0", Commit: "0123456789abcdef", Running: true, Member: "app", State: frame.DriverCurrent}
	f.Flow = &frame.Flow{Open: 4, Limit: 8, OpenWork: factory.OpenWork{Active: 3, Backlog: 1}}
	f.Agents = []frame.Agent{
		{Agent: "claude", State: frame.AgentCooling, Until: "2026-12-18T10:00:00Z", Cause: "quota"},
		{Agent: "gemini", State: frame.AgentAvailable},
		{Agent: "claude-api", State: frame.AgentBackup, InsteadOf: []string{"claude"}, Items: []string{"sto_1a2b3c4d"}, Spend: "paid"},
	}
	wait := "unit: queue on go-test, 4 of 4 slots busy"
	f.Stories[2].Waiting = &wait
	f.Stories[3].Hold.Reason = "diff touched cmd/satelle and docs/SPEC.md, both outside the story's declared scope of tui/**"
	route := []string{"approved-prs", "merge-candidate", "integration-tests", "release", "done"}
	categories := []string{kernel.CategoryApproved, kernel.CategoryMerge, kernel.CategoryIntegrationTest, kernel.CategoryRelease, kernel.CategoryRelease}
	f.Candidates = []frame.Candidate{
		{ID: "cnd_1a2b3c4d", Member: "self", Workflow: "release", Station: "integration-tests", State: "held",
			Route: route, RouteCategories: categories, FlowCategory: kernel.CategoryIntegrationTest,
			Stories: []string{"sto_1a2b3c4d", "sto_00000001"}, Revision: strings.Repeat("ab", 20),
			Obligation: "gate-failed", Reason: "integration failed on abababa: TestTUIReadsStatusFrame timed out after 10m waiting for the hub"},
		{ID: "cnd_5e6f7a8b", Member: "self", Workflow: "release", Station: "merge-candidate", State: "running", Holder: "satelle",
			Route: route, RouteCategories: categories, FlowCategory: kernel.CategoryMerge},
	}
	return f
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("%s differs (go test ./tui -run %s -update rewrites it):\ngot:\n%s\nwant:\n%s", path, t.Name(), got, want)
	}
}

func TestAC6GoldenBoardsAtEightyAndOneTwentyColumnsWithAndWithoutColour(t *testing.T) {
	for _, width := range []int{80, 120} {
		for _, colour := range []bool{false, true} {
			name := "board-" + strconv.Itoa(width)
			if colour {
				name += "-colour"
			}
			lines, _ := draw(board(), View{}, width, 0, colour)
			got := strings.Join(lines, "\n") + "\n"
			golden(t, name+".txt", got)
			if !colour && got != strings.Join(Render(board(), View{}, width, 0), "\n")+"\n" {
				t.Fatalf("AC6: %s is not what Render gives", name)
			}
			if colour && escape.ReplaceAllString(got, "") != strings.Join(Render(board(), View{}, width, 0), "\n")+"\n" {
				t.Fatalf("AC6: %s without its escapes is not the plain board", name)
			}
		}
	}
}

func TestAC1TheAgentsPanelSitsTopRightFromAHundredColumnsAndStacksBelow(t *testing.T) {
	for _, width := range []int{100, 120, 160} {
		lines := Render(board(), View{}, width, 0)
		at := strings.Index(lines[0], "agents:")
		if at <= len("press  policy c03e1a1234 observe  hub ok") {
			t.Fatalf("AC1: width %d: agents not beside the header:\n%s", width, strings.Join(lines, "\n"))
		}
		var left, right []string
		for _, line := range lines {
			if line == "" {
				break
			}
			left = append(left, strings.TrimRight(line[:min(at, len(line))], " "))
			switch {
			case len(line) <= at:
			case strings.HasPrefix(line[at:], "    ") && len(right) > 0:
				right[len(right)-1] += " " + strings.TrimSpace(line[at:])
			default:
				right = append(right, line[at:])
			}
		}
		for _, want := range []string{"press  policy c03e1a1234", "open work: 4 of 8"} {
			if !slices.ContainsFunc(left, func(l string) bool { return strings.HasPrefix(l, want) }) {
				t.Fatalf("AC1: width %d: %q is not in the left column:\n%s", width, want, strings.Join(left, "\n"))
			}
		}
		if want := []string{"agents:", "  claude cooling until 2026-12-18T10:00:00Z (quota)", "  gemini available",
			"  claude-api (paid) backup for claude on sto_1a2b3c4d"}; strings.Join(squeezeAll(right), "|") != strings.Join(squeezeAll(want), "|") {
			t.Fatalf("AC1: width %d: the right column holds more or less than the agents:\n%q", width, right)
		}
		for _, line := range lines[len(left):] {
			if len(line) > at && strings.TrimSpace(line[:at]) == "" {
				t.Fatalf("AC1: width %d: %q moved to the right column", width, line)
			}
		}
	}
	lines := Render(board(), View{}, 99, 0)
	text := strings.Join(lines, "\n")
	if !strings.Contains(text, "\nopen work: 4 of 8 not started ([flow] open_limit), below the limit") ||
		!strings.Contains(text, "below the limit\nagents:\n  claude cooling until 2026-12-18T10:00:00Z (quota)\n  gemini available\n") {
		t.Fatalf("AC1: below 100 columns the agents do not stack under the header:\n%s", text)
	}
}

func squeezeAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.Join(strings.Fields(line), " ")
	}
	return out
}

func TestAC2StatesHeadingsAndUnavailableAgentsAreColouredOnlyWhenColourIsOn(t *testing.T) {
	lines, _ := draw(board(), View{}, 120, 0, true)
	text := strings.Join(lines, "\n")
	for _, want := range []string{
		"\x1b[32mrunning\x1b[0m", "\x1b[33mwaiting\x1b[0m", "\x1b[33mqueued\x1b[0m", "\x1b[31mheld\x1b[0m",
		"\x1b[1mIn progress (2)\x1b[0m", "\x1b[1mHeld (1)\x1b[0m", "\x1b[1mNext (1 of 1 queued)\x1b[0m", "\x1b[1mCandidates\x1b[0m",
		"\x1b[1magents:\x1b[0m", "\x1b[31mclaude cooling until 2026-12-18T10:00:00Z (quota)\x1b[0m",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC2: %q missing:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[31mgemini") {
		t.Fatalf("AC2: an available agent is red:\n%s", text)
	}
	for state, want := range map[string]string{"running": green, "gates": green, "waiting": yellow, "queued": yellow,
		"held": red, "parked": dim, "cancelled": dim, "done": dimGreen} {
		f := frame.Frame{Candidates: []frame.Candidate{{ID: "cnd_00000001", Workflow: "release", Station: "land", State: state}}}
		lines, _ := draw(f, View{}, 80, 0, true)
		if !strings.Contains(strings.Join(lines, "\n"), "\x1b["+want+"m"+state+"\x1b[0m") {
			t.Fatalf("AC2: state %s is not coloured %s: %q", state, want, lines)
		}
	}
	for _, width := range []int{80, 120} {
		if plain := strings.Join(Render(board(), View{}, width, 0), "\n"); strings.Contains(plain, "\x1b") {
			t.Fatalf("AC2: the plain board at %d columns writes an escape sequence", width)
		}
	}
}

func TestAC2NoColourUnderNO_COLORADumbTerminalOrOutputThatIsNotATerminal(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	for _, tc := range []struct {
		terminal bool
		vars     map[string]string
		want     bool
	}{
		{true, map[string]string{"TERM": "xterm-256color"}, true},
		{true, map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, false},
		{true, map[string]string{"TERM": "dumb"}, false},
		{false, map[string]string{"TERM": "xterm-256color"}, false},
	} {
		if got := colourful(tc.terminal, env(tc.vars)); got != tc.want {
			t.Errorf("AC2: colourful(%v, %v) = %v, want %v", tc.terminal, tc.vars, got, tc.want)
		}
	}
	for _, colour := range []bool{false, true} {
		var out bytes.Buffer
		read := func(bool) (frame.Frame, error) { return board(), nil }
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		err := loop(ctx, read, Options{Once: true}, colour, signals{}, &out, func() (int, int) { return 80, 0 })
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "\x1b") != colour {
			t.Fatalf("AC2: --once with colour %v wrote:\n%s", colour, out.String())
		}
	}
}

func TestAC3RowsShareTheHeaderOffsetsTruncateOnceAndIndentWrappedDetail(t *testing.T) {
	for _, width := range []int{80, 120} {
		lines := Render(board(), View{}, width, 0)
		at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "  Story ") })
		if at < 0 {
			t.Fatalf("AC3: width %d: no column header", width)
		}
		var offsets []int
		for _, name := range []string{"Story", "Progress", "Station", "State", "r/rej", "!", "Who/Wait", "Title"} {
			offsets = append(offsets, strings.Index(lines[at], name))
		}
		rows := 0
		for _, line := range lines[at+1:] {
			if !regexp.MustCompile(`^[> ] sto_`).MatchString(line) {
				continue
			}
			rows++
			for _, o := range offsets[1:] {
				if o >= len(line) || line[o-1] != ' ' || line[o] == ' ' {
					t.Fatalf("AC3: width %d: a field of %q does not start at offset %d of the header %q", width, line, o, lines[at])
				}
			}
			info := strings.TrimRight(line[offsets[6]:offsets[7]], " ")
			if strings.Count(info, "~") > 1 || strings.HasSuffix(info, "~") && len(info) != offsets[7]-offsets[6]-1 {
				t.Fatalf("AC3: width %d: Who/Wait %q is not cut to its column with one marker", width, info)
			}
		}
		if rows != 4 {
			t.Fatalf("AC3: width %d: %d story rows, want 4", width, rows)
		}
		text := strings.Join(lines, "\n")
		if width == 80 && !strings.Contains(text, "> sto_1a2b3c4d [##>.....] 3/8 code     running r2/3  !1 claude@nuc~ Lease holder") {
			t.Fatalf("AC3: the running row's Who/Wait is not cut once to its column:\n%s", text)
		}
		for _, detail := range []string{"    why: ", "    waits: ", "    carries ", "    held: "} {
			i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, detail) })
			if i < 0 {
				t.Fatalf("AC3: width %d: no %q line:\n%s", width, detail, text)
			}
			for _, next := range lines[i+1:] {
				if !strings.HasPrefix(next, detailIndent) {
					break
				}
				if strings.TrimSpace(next) == "" {
					t.Fatalf("AC3: width %d: blank continuation under %q", width, detail)
				}
			}
		}
		for _, line := range lines[at+1:] {
			if line == "" || line[0] == ' ' || line[0] == '>' {
				continue
			}
			if !regexp.MustCompile(`^(In progress|Held|Requests waiting|Next|Inbox|Candidates|Flow by category)\b`).MatchString(line) {
				t.Fatalf("AC3: width %d: %q starts at column 0", width, line)
			}
		}
	}
	text := strings.Join(Render(board(), View{}, 80, 0), "\n")
	for _, want := range []string{
		"    why: diff touched cmd/satelle and docs/SPEC.md, both outside the story's\n      declared scope of tui/**",
		"    held: gate-failed: integration failed on abababa: TestTUIReadsStatusFrame\n      timed out after 10m waiting for the hub",
		"    waits: unit: queue on go-test, 4 of 4 slots busy",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC3: %q not wrapped under its item:\n%s", want, text)
		}
	}
}

func TestAC4OneBlankLineSeparatesEachSectionAndNoneTrails(t *testing.T) {
	for _, width := range []int{80, 120} {
		for _, v := range []View{{}, {Detail: true}, {Requests: true}} {
			lines := Render(board(), v, width, 0)
			if lines[len(lines)-1] == "" {
				t.Fatalf("AC4: width %d view %+v ends with a blank line", width, v)
			}
			for i, line := range lines {
				if line != "" {
					continue
				}
				if i == 0 || lines[i+1] == "" {
					t.Fatalf("AC4: width %d view %+v: two blank lines or a leading blank at %d", width, v, i)
				}
			}
		}
		lines := Render(board(), View{}, width, 0)
		for _, heading := range []string{"[Activity] Requests Flow", "In progress (2)", "Held (1)", "Requests waiting (1)", "Next (1 of 1 queued)", "Candidates", "Flow by category"} {
			i := slices.Index(lines, heading)
			if i < 1 || lines[i-1] != "" {
				t.Fatalf("AC4: width %d: %q is not one blank line after the section above it:\n%s", width, heading, strings.Join(lines, "\n"))
			}
		}
		for i, line := range lines[:len(lines)-1] {
			if line == "" && !slices.Contains([]string{"[Activity] Requests Flow", "In progress (2)", "Held (1)", "Requests waiting (1)", "Next (1 of 1 queued)", "Candidates", "Flow by category"}, lines[i+1]) {
				t.Fatalf("AC4: width %d: a blank line inside a section, before %q", width, lines[i+1])
			}
		}
	}
}

func TestAC5NoLineIsWiderThanEightyColumns(t *testing.T) {
	f := board()
	f.Stories[0].Title = strings.Repeat("a long title ", 10)
	f.Stories[0].Station = "integration-tests"
	for _, v := range []View{{}, {Detail: true}, {Requests: true}, {Selected: 3}} {
		for _, colour := range []bool{false, true} {
			lines, _ := draw(f, v, 80, 0, colour)
			for _, line := range lines {
				if n := cells(escape.ReplaceAllString(line, "")); n > 80 {
					t.Fatalf("AC5: %d columns: %q", n, line)
				}
			}
		}
	}
}

func TestAC6TheTUIAddsNoModule(t *testing.T) {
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
			if strings.Contains(first, ".") && !strings.HasPrefix(path, "github.com/orbelle/satelle/v2/") && path != "golang.org/x/term" {
				t.Fatalf("AC6: %s imports %s, a module go.mod did not already need", file, path)
			}
		}
	}
}
