package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func fixture() frame.Frame {
	route := []string{"backlog", "plan", "code", "unit", "pr", "approval", "approved", "done"}
	categories := []string{"backlog", "plan", "code", "test", "test", "test", "approved", "release"}
	wait := "unit: quota"
	f := frame.Frame{
		Factory: "press", Mode: "observe", Policy: "c03e1a1234", Hub: frame.Hub{OK: true}, View: "all",
		Stories: []frame.Story{
			{ID: "sto_1a2b3c4d", Title: "Lease holder", Station: "code", Route: route, State: "running", Round: 2, Rejections: 3, WouldRefuse: 1,
				Who:    &frame.Who{Agent: "claude", Host: "nuc", Session: "7f3abcde"},
				Events: []frame.Event{{Seq: 42, Op: "gate.result", Actor: "satelle", Station: "unit", Gate: "tests", Result: "reject", Evidence: "sha256:" + strings.Repeat("a", 64)}, {Seq: 41, Op: "claim", Actor: "claude", Station: "code"}}},
			{ID: "sto_12345678", Title: "Hidden", State: "done"},
			{ID: "sto_00000001", Title: "Retry", State: "waiting", Station: "unit", Route: route, Waiting: &wait},
			{ID: "sto_00000002", Title: "Scope", State: "held", Station: "pr", Route: route, Obligation: "diff",
				Hold: &frame.Hold{Station: "pr", Reason: "diff touched cmd/", Recovery: "fix the cause"}},
			{ID: "sto_00000004", Title: "Shelved", State: "parked", Station: "code", Route: route, Obligation: "parked",
				Hold: &frame.Hold{Station: "code", Reason: "waiting on vendor", Parked: true}},
			{ID: "sto_00000003", Title: "Queued", State: "queued"},
		},
		Approvals: []frame.Approval{
			{ID: "req_12345678", Kind: "decision", Item: "sto_00000001", Question: "Which plan?", Options: []string{"free", "paid"}, Screening: &frame.Screening{Verdict: "forward", Screener: "grok", Family: "xai"}},
		},
	}
	for i := range f.Stories {
		s := &f.Stories[i]
		if s.Station == "" {
			continue
		}
		s.RouteCategories = categories
		s.FlowCategory = categories[slices.Index(s.Route, s.Station)]
	}
	return f
}

func TestGolden(t *testing.T) {
	const header = "press  policy c03e1a1234 observe  hub ok\n\n"
	const counts = "1 running  1 waiting  1 held  1 approvals  1 parked  1 queued  1 done\n"
	const stories = header + "[Activity] Requests Flow\n" + counts
	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"stories", View{}, stories + `  Story        Progress       Station  State   r/rej !  Who/Wait    Title

In progress (2)
> sto_1a2b3c4d [##>.....] 3/8 code     running r2/3  !1 claude@nuc~ Lease holder
  sto_00000001 [###>....] 4/8 unit     waiting r0/0  !0 unit: quota Retry

Held (1)
  sto_00000002 [####>...] 5/8 pr       held    r0/0  !0 diff        Scope
    why: diff touched cmd/

Requests waiting (1)
  req_12345678 decision sto_00000001 Which plan?

Next (1 of 1 queued)
  sto_00000003 [........] -/- unplaced queued  r0/0  !0 -           Queued

Flow by category
  backlog                1  1 queued
    unplaced             1  1 queued
  plan                   0
  code                   2  1 running, 1 parked
    code                 2  1 running, 1 parked
  test                   2  1 waiting, 1 held
    unit                 1  1 waiting
    pr                   1  1 held
  approved               0
  merge                  0
  integration test       0
  release                0`},
		{"detail", View{Detail: true}, stories + `
sto_1a2b3c4d  Lease holder
running  code  round 2  rejections 3  would-refuse 1
Route: backlog -> plan -> code -> unit -> pr -> approval -> approved -> done
Holder: claude@nuc 7f3abcde
Last events (newest first)
#42 gate.result satelle unit tests reject
  sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
#41 claim claude code`},
		{"held detail", View{Detail: true, Selected: 2}, stories + `
sto_00000002  Scope
held  pr  round 0  rejections 0  would-refuse 0
Route: backlog -> plan -> code -> unit -> pr -> approval -> approved -> done
Held (needs attention) at pr: diff
Reason: diff touched cmd/
Recovery: fix the cause
Last events (newest first)`},
		{"approval detail from activity", View{Detail: true, Selected: 3}, stories + `
req_12345678  decision  sto_00000001
Which plan?
satelle answer req_12345678 ANSWER
Options: free | paid
Screening: forward grok xai`},
		{"approvals", View{Requests: true}, header + "Activity [Requests] Flow\n" + counts + `
Needs you (1):  1 decide  0 to do  0 FYI
> decide sto_00000001 - - Which plan?
  [x] free
  [ ] paid
Keys: o next option  a choose free  d deny
satelle answer req_12345678 ANSWER
Options: free | paid
Screening: forward grok xai`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(Render(fixture(), tc.view, 80, 0), "\n"); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

// backlog returns a frame of n stories cycling through done, parked and
// queued, with active work raised after the backlog: two running sessions,
// a held item with its reason and a waiting approval.
func backlog(n int) frame.Frame {
	route := []string{"backlog", "code", "unit", "done"}
	f := frame.Frame{Factory: "press", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all"}
	for i := range n {
		s := frame.Story{ID: fmt.Sprintf("sto_b%07d", i), Title: "backlog", Route: route, Station: "backlog", State: "queued"}
		switch i % 3 {
		case 0:
			s.State, s.Station = "done", "done"
		case 1:
			s.State, s.Obligation = "parked", "parked"
			s.Hold = &frame.Hold{Station: "backlog", Reason: "later", Parked: true}
		}
		f.Stories = append(f.Stories, s)
	}
	f.Stories = append(f.Stories,
		frame.Story{ID: "sto_run00001", Title: "First session", Route: route, Station: "code", State: "running", Who: &frame.Who{Agent: "claude", Session: "s1"}},
		frame.Story{ID: "sto_run00002", Title: "Second session", Route: route, Station: "unit", State: "running", Who: &frame.Who{Agent: "codex", Session: "s2"}},
		frame.Story{ID: "sto_held0001", Title: "Gate hold", Route: route, Station: "unit", State: "held", Obligation: "tests",
			Hold: &frame.Hold{Station: "unit", Reason: "rounds; failed tests; round 3/3"}},
	)
	f.Approvals = []frame.Approval{{ID: "req_appr0001", Kind: "decision", Item: "sto_run00001", Question: "Pay for the API?"}}
	return f
}

// AC1: active work in priority order, a capped queued preview with +N more,
// and no done, parked or excess backlog rows.
func TestActivityGroupsActiveWorkAndCapsTheQueue(t *testing.T) {
	f := backlog(66) // 22 done, 22 parked, 22 queued
	for _, height := range []int{25, 0} {
		lines := Render(f, View{}, 80, height)
		text := strings.Join(lines, "\n")
		order := []string{"In progress (2)", "sto_run00001", "sto_run00002", "Held (1)", "sto_held0001",
			"why: rounds; failed tests; round 3/3", "Requests waiting (1)", "req_appr0001", "Next (5 of 22 queued)", "+17 more queued"}
		at := -1
		for _, want := range order {
			i := strings.Index(text, want)
			if i <= at {
				t.Fatalf("height %d: %q missing or out of order:\n%s", height, want, text)
			}
			at = i
		}
		queued := 0
		for _, line := range lines {
			line = squeeze(line)
			if strings.Contains(line, " queued r") {
				queued++
			}
			if strings.Contains(line, " done r") || strings.Contains(line, " held r") && !strings.Contains(line, "sto_held0001") {
				t.Fatalf("height %d: listed a done or parked row: %q", height, line)
			}
		}
		if queued != Preview {
			t.Fatalf("height %d: %d queued rows, want %d:\n%s", height, queued, Preview, text)
		}
		if height > 0 && len(lines) > height {
			t.Fatalf("%d lines for %d rows", len(lines), height)
		}
	}
}

// AC2: 700 stories never scroll running sessions, a held item with its
// reason or a waiting approval off an 80x24 screen, wherever the cursor is.
func TestLargeBacklogKeepsActiveWorkOnScreen(t *testing.T) {
	f := backlog(696)
	if len(f.Stories) != 699 || len(f.Approvals) != 1 {
		t.Fatalf("fixture: %d stories", len(f.Stories))
	}
	f.Stories = append(f.Stories, frame.Story{ID: "sto_last0001", Title: "Last", State: "queued"}) // 700
	n := len(View{}.ids(f))
	for sel := range n {
		lines := Render(f, View{Selected: sel}, 80, 24)
		if len(lines) > 24 {
			t.Fatalf("selected %d: %d lines", sel, len(lines))
		}
		text := strings.Join(lines, "\n")
		for _, want := range []string{"sto_run00001", "sto_run00002", "sto_held0001", "why: rounds; failed tests", "req_appr0001",
			"2 running  1 held  1 approvals  232 parked  233 queued  232 done"} {
			if !strings.Contains(text, want) {
				t.Fatalf("selected %d: %q scrolled off:\n%s", sel, want, text)
			}
		}
	}
}

// AC3: the summary counts running, held (not parked), approvals, parked,
// queued and done stories.
func TestSummaryCounts(t *testing.T) {
	lines := Render(fixture(), View{}, 80, 24)
	if lines[3] != "1 running  1 waiting  1 held  1 approvals  1 parked  1 queued  1 done" {
		t.Fatalf("summary: %q", lines[3])
	}
}

// AC4: a parked item's detail shows its reason and that a person parked it.
func TestParkedDetailShowsReason(t *testing.T) {
	f := fixture()
	f.Stories = []frame.Story{f.Stories[4]}
	f.Approvals = nil
	if text := strings.Join(Render(f, View{}, 80, 0), "\n"); strings.Contains(text, "sto_00000004") {
		t.Fatalf("listed a parked story:\n%s", text)
	}
	// A parked story is a count, not a row; its detail still says why.
	text := strings.Join(detail(f.Stories[0], 80), "\n")
	if !strings.Contains(text, "Held (parked) at code: parked") || !strings.Contains(text, "Reason: waiting on vendor") {
		t.Fatal(text)
	}
}

// AC5: a story rejected at unit and returned to code shows its round there
// (0) with the rejection it spent, stays queued rather than running, and is
// scheduled ahead of the untouched backlog.
func TestReturnedStoryKeepsRejectionsAndState(t *testing.T) {
	route := []string{"backlog", "code", "unit", "done"}
	f := frame.Frame{Stories: []frame.Story{
		{ID: "sto_fresh001", State: "queued", Station: "backlog", Route: route},
		{ID: "sto_return01", State: "queued", Station: "code", Route: route, Progress: 0.25, Round: 0, Rejections: 1},
		{ID: "sto_live0001", State: "running", Station: "code", Route: route, Progress: 0.25, Round: 0, Rejections: 2},
	}}
	lines := Render(f, View{}, 80, 0)
	text := squeeze(strings.Join(lines, "\n"))
	if !strings.Contains(text, "sto_return01 [##>.....] 2/4 code queued r0/1") || !strings.Contains(text, "sto_live0001 [##>.....] 2/4 code running r0/2") {
		t.Fatal(text)
	}
	if strings.Index(text, "sto_return01") > strings.Index(text, "sto_fresh001") {
		t.Fatalf("returned story scheduled after the backlog:\n%s", text)
	}
	if d := strings.Join(detail(f.Stories[1], 80), "\n"); !strings.Contains(d, "queued  code  round 0  rejections 1") {
		t.Fatal(d)
	}
}

func TestPaneAndPlainText(t *testing.T) {
	f := fixture()
	f.Stories[5].Title = "x\r\n\x1b[2J\t" + strings.Repeat("界", 60)
	f.Stories[3].Hold.Reason = "\x1b]0;evil\a" + strings.Repeat("界", 60)
	for _, width := range []int{1, 40, 80, 100} {
		lines := Render(f, View{Selected: 4}, width, 6)
		if len(lines) != 6 || !strings.HasPrefix(lines[5], ">") {
			t.Fatalf("selected row lost: %q", lines)
		}
		lines = append(lines, Render(f, View{}, width, 0)...)
		lines = append(lines, Render(f, View{Selected: 2, Detail: true}, width, 0)...)
		for _, line := range lines {
			if !utf8.ValidString(line) || strings.IndexFunc(line, unicode.IsControl) >= 0 || utf8.RuneCountInString(line)+strings.Count(line, "界") > width {
				t.Fatalf("unsafe or wide: %q", line)
			}
		}
	}
	f.Approvals = nil
	if !strings.Contains(strings.Join(Render(f, View{Requests: true}, 80, 24), "\n"), "No pending requests") {
		t.Fatal("missing empty approvals message")
	}
}

// sto_a5511fb2 AC5: active and held candidates render below the stories,
// with their stories, revision and a held one's cause and reason; a
// carried story's detail names its candidate.
func TestCandidatesRender(t *testing.T) {
	f := fixture()
	f.Stories[0].Candidate = "cnd_1a2b3c4d"
	f.Candidates = []frame.Candidate{
		{ID: "cnd_1a2b3c4d", Member: "self", Workflow: "release", Station: "integration-tests", State: "held",
			Stories: []string{"sto_1a2b3c4d", "sto_00000001"}, Revision: strings.Repeat("ab", 20),
			Obligation: "gate-failed", Reason: "integration failed on abababa"},
		{ID: "cnd_5e6f7a8b", Member: "self", Workflow: "release", Station: "merge-candidate", State: "running", Holder: "satelle"},
	}
	got := strings.Join(Render(f, View{}, 80, 0), "\n")
	want := `  sto_00000003 [........] -/- unplaced queued  r0/0  !0 -           Queued

Candidates
  cnd_1a2b3c4d release integration-tests held    2 stories rev abababa
    carries sto_1a2b3c4d sto_00000001
    held: gate-failed: integration failed on abababa
  cnd_5e6f7a8b release merge-candidate   running 0 stories             satelle`
	if !strings.Contains(got, want+"\n\nFlow by category\n") {
		t.Fatalf("got:\n%s\nwant before the flow section:\n%s", got, want)
	}
	if d := strings.Join(Render(f, View{Detail: true}, 80, 0), "\n"); !strings.Contains(d, "Candidate: cnd_1a2b3c4d (satelle show cnd_1a2b3c4d)") {
		t.Fatalf("detail lacks the candidate:\n%s", d)
	}
	// Candidates alone are still listed, and fit any width.
	f.Stories, f.Approvals = nil, nil
	for _, width := range []int{1, 40, 80} {
		for _, line := range Render(f, View{}, width, 0) {
			if utf8.RuneCountInString(line) > width {
				t.Fatalf("line wider than %d: %q", width, line)
			}
		}
	}
	if lines := Render(f, View{}, 80, 0); !slices.Contains(lines, "No active stories") || !slices.Contains(lines, "Candidates") {
		t.Fatalf("candidates without stories: %q", lines)
	}
}

// AC6: the header's second line is the driver's build: version, commit,
// running or not, and whether the member's main is ahead of it.
func TestHeaderShowsTheDriverBuild(t *testing.T) {
	for _, tc := range []struct {
		d    frame.Driver
		want string
	}{
		{frame.Driver{Version: "2.0.0", Commit: "0123456789abcdef", Running: true, Member: "app", Main: "fedcba9876543210", Ahead: 3, State: frame.DriverBehind},
			"driver 2.0.0 0123456 unknown build (running)  latest release unknown  app main fedcba9 is 3 ahead"},
		{frame.Driver{Version: "2.0.0", Commit: "0123456789abcdef", Modified: true, Running: true, Member: "app", State: frame.DriverCurrent},
			"driver 2.0.0 0123456+modified unknown build (running)  latest release unknown  app main current"},
		{frame.Driver{Version: "2.0.0", State: frame.DriverUnknown, Why: "no commit"},
			"driver 2.0.0 no commit unknown build (not running)  latest release unknown  main ? (no commit)"},
	} {
		lines := Render(frame.Frame{Factory: "press", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all", Driver: &tc.d}, View{Full: true}, 120, 0)
		if len(lines) < 4 || lines[1] != tc.want || lines[2] != "" || lines[3] != "[Activity] Requests Flow" {
			t.Errorf("header %q, want %q", lines[:4], tc.want)
		}
	}
}

func TestAC1AC4TheDriverLineNamesTheBuildKindAndItsStandingAgainstTheLatestRelease(t *testing.T) {
	for _, tc := range []struct {
		d    frame.Driver
		want string
	}{
		{frame.Driver{Version: "2.2.79", Commit: "f3f82165b1e2", Build: "dev", Running: true, Latest: "2.2.90", Releases: 11, Member: "satelle-2", Main: "abcdef0123", Ahead: 106, State: frame.DriverBehind},
			"driver 2.2.79 f3f8216 dev build (running)  11 releases behind release 2.2.90  satelle-2 main abcdef0 is 106 ahead"},
		{frame.Driver{Version: "2.2.89", Commit: "0123456789ab", Build: "release", Running: true, Latest: "2.2.90", Releases: 1, Member: "app", State: frame.DriverCurrent},
			"driver 2.2.89 0123456 release build (running)  1 release behind release 2.2.90  app main current"},
		{frame.Driver{Version: "2.2.90", Commit: "0123456789ab", Build: "release", Running: true, Latest: "2.2.90", Member: "app", State: frame.DriverCurrent},
			"driver 2.2.90 0123456 release build (running)  latest release 2.2.90  app main current"},
		{frame.Driver{Version: "2.2.79", Commit: "0123456789ab", Build: "dev", Running: true, LatestWhy: "no answer", Member: "app", State: frame.DriverCurrent},
			"driver 2.2.79 0123456 dev build (running)  latest release unknown  app main current"},
	} {
		lines := Status(frame.Frame{Factory: "press", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all", Driver: &tc.d}, 160)
		if len(lines) < 2 || lines[1] != tc.want {
			t.Errorf("AC1/AC4: header %q, want %q", lines, tc.want)
		}
	}
	d := frame.Driver{Version: "2.2.79", Commit: "f3f82165b1e2", Build: "dev", Running: true, Latest: "2.2.90", Releases: 11, Member: "satelle-2", Main: "abcdef0123", Ahead: 106, State: frame.DriverBehind}
	lines := Status(frame.Frame{Factory: "press", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all", Driver: &d}, 80)
	if want := []string{"driver 2.2.79 f3f8216 dev build (running)  11 releases behind release 2.2.90", "  satelle-2 main abcdef0 is 106 ahead"}; !slices.Equal(lines[1:3], want) {
		t.Errorf("AC1: at 80 columns the driver line wraps between its parts: %q, want %q", lines[1:3], want)
	}
}

// AC8 (story sto_d3626b04): satelle tui shows a paid backup in use with
// the item it serves, in the header and in the story's detail.
func TestAPaidBackupInUseShows(t *testing.T) {
	f := fixture()
	f.Backups = []frame.Backup{{Agent: "claude-api", Item: "sto_1a2b3c4d", Station: "code", InsteadOf: "claude", Spend: "paid"}}
	f.Stories[0].Who = &frame.Who{Agent: "claude-api", Host: "nuc", Session: "7f3abcde", InsteadOf: "claude", Spend: "paid"}
	lines := Render(f, View{Full: true}, 120, 0)
	if len(lines) < 4 || lines[1] != "backups in use: claude-api (paid) for claude on sto_1a2b3c4d at code" || lines[3] != "[Activity] Requests Flow" {
		t.Fatalf("header: %q", lines[:4])
	}
	detail := strings.Join(Render(f, View{Detail: true, Selected: 0}, 120, 0), "\n")
	if !strings.Contains(detail, "Holder: claude-api@nuc 7f3abcde (backup for claude, paid)") {
		t.Fatalf("detail:\n%s", detail)
	}
}

func TestAC7QueuedLineWrapsSoEverySlotHolderIsShown(t *testing.T) {
	f := fixture()
	holders := []string{"sto_1a2b3c4d (claude)", "sto_00000001 (claude)", "sto_00000002 (claude)"}
	f.Stories[len(f.Stories)-1].Queue = "no performer slot: max_parallel 3, held by " + strings.Join(holders, ", ")
	for _, width := range []int{40, 80} {
		lines := Render(f, View{}, width, 0)
		for _, line := range lines {
			if utf8.RuneCountInString(line) > width {
				t.Fatalf("AC7: width %d: line %q is wider", width, line)
			}
		}
		got := strings.Join(lines, "\n")
		if !strings.Contains(got, "    queued: no performer slot") {
			t.Fatalf("AC7: width %d: no queued line:\n%s", width, got)
		}
		for _, h := range holders {
			if !strings.Contains(got, h) {
				t.Fatalf("AC7: width %d: holder %s is hidden:\n%s", width, h, got)
			}
		}
	}
}

func TestAC4StatusGivesAQueueWaitsResourceAndBusySlotsWhole(t *testing.T) {
	f := fixture()
	wait := "unit: queue on go-test, 4 of 4 slots busy"
	f.Stories[2].Waiting = &wait
	out := strings.Join(Render(f, View{}, 80, 0), "\n")
	if !strings.Contains(out, "\n    waits: unit: queue on go-test, 4 of 4 slots busy\n") {
		t.Fatalf("AC4: status lacks the whole queue wait:\n%s", out)
	}
	short := fixture()
	if out := strings.Join(Render(short, View{}, 80, 0), "\n"); strings.Contains(out, "waits:") {
		t.Fatalf("a wait that fits its line is repeated:\n%s", out)
	}
}

func TestAC4StatusGivesAQueueWaitingCandidatesResourceAndBusySlotsWhole(t *testing.T) {
	f := fixture()
	f.Candidates = []frame.Candidate{{ID: "cnd_1a2b3c4d", Member: "self", Workflow: "release", Station: "integration-tests", State: "waiting",
		Waiting: "integration: queue on go-test, 4 of 4 slots busy"}}
	out := strings.Join(Render(f, View{}, 80, 0), "\n")
	if !strings.Contains(out, "\n    waits: integration: queue on go-test, 4 of 4 slots busy") {
		t.Fatalf("AC4: status lacks the candidate's whole queue wait:\n%s", out)
	}
	f.Candidates[0].Waiting = "queue"
	if out := strings.Join(Render(f, View{}, 80, 0), "\n"); strings.Contains(out, "waits:") {
		t.Fatalf("a candidate wait that fits its line is repeated:\n%s", out)
	}
}

func TestAC1TheHeaderNamesTheMemberAfterTheFactoryWhenAMemberCheckoutResolvedIt(t *testing.T) {
	base := frame.Frame{Factory: "press", Policy: "abcdef123", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all"}
	if got := Status(base, 120)[0]; got != "press  policy abcdef123 observe  hub ok" {
		t.Fatalf("control checkout header: %q", got)
	}
	base.Member = "docs"
	if got := Status(base, 120)[0]; got != "press  member docs  policy abcdef123 observe  hub ok" {
		t.Fatalf("member checkout header: %q", got)
	}
}

func squeeze(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lead := line[:len(line)-len(strings.TrimLeft(line, " "))]
		lines[i] = lead + strings.Join(strings.Fields(line), " ")
	}
	return strings.Join(lines, "\n")
}

func TestAC4ShortPaneDetailGivesUpSpacingBeforeItsEvents(t *testing.T) {
	full := Render(fixture(), View{Detail: true}, 80, 0)
	last := full[len(full)-1]
	short := Render(fixture(), View{Detail: true}, 80, len(full)-1)
	if !slices.Contains(short, last) {
		t.Fatalf("last event %q cut from a pane of %d rows:\n%s", last, len(full)-1, strings.Join(short, "\n"))
	}
	if short[len(short)-1] != "arrows scroll  Enter back  Tab views  m mine/all  q quit" {
		t.Fatalf("footer missing:\n%s", strings.Join(short, "\n"))
	}
	tall := Render(fixture(), View{Detail: true}, 80, len(full)+1)
	if !slices.Equal(tall[:len(full)], full) {
		t.Fatalf("a pane with room lost its spacing:\n%s", strings.Join(tall, "\n"))
	}
}

func TestAC1TheTUIHeaderFlashesARedFactoryStoppedBannerWithTheReasonSinceAndWhatIsStopped(t *testing.T) {
	f := frame.Frame{Factory: "press", Mode: "observe", View: "all", Hub: frame.Hub{OK: true},
		Stopped: &factory.StoppedSpell{Since: "2026-12-18T09:02:00Z", Reason: "the driver lost and re-claimed its lease 3 times in 10m0s",
			Stopped: factory.StoppedWork{Sessions: 1, Reviews: 2, Trains: 1}}}
	lines, _ := draw(f, View{}, 200, 0, true)
	want := "\x1b[" + alarmStyle + "mFACTORY STOPPED since 2026-12-18T09:02:00Z: the driver lost and re-claimed its lease 3 times in 10m0s; stopped: 1 session, 2 reviews, 1 train\x1b[0m"
	if lines[0] != want {
		t.Fatalf("AC1: the first line is %q, want %q", lines[0], want)
	}
	if !strings.HasPrefix(alarmStyle, "5;") || !strings.Contains(alarmStyle, "41") {
		t.Fatalf("AC1: the banner style %q is not flashing red", alarmStyle)
	}
	f.Stopped = nil
	if plain := Render(f, View{}, 200, 0); strings.Contains(strings.Join(plain, "\n"), "FACTORY STOPPED") {
		t.Fatal("AC4: the banner shows with no stop")
	}
}

func TestAC3ASlowHubIsAmberWithItsMedianNeverOK(t *testing.T) {
	f := frame.Frame{Factory: "press", Mode: "observe", View: "all", Hub: frame.Hub{OK: true, SlowMedianMS: 3240}}
	lines, _ := draw(f, View{}, 200, 0, true)
	if !strings.Contains(lines[0], "\x1b["+amber+"mhub slow 3.2s\x1b[0m") || strings.Contains(lines[0], "hub ok") {
		t.Fatalf("AC3: the header reads %q", lines[0])
	}
}

func TestAC1AC3TheSideBySideAgentsLayoutKeepsTheFlashingBannerAndTheAmberHub(t *testing.T) {
	f := frame.Frame{Factory: "press", Mode: "observe", View: "all", Hub: frame.Hub{OK: true, SlowMedianMS: 3240},
		Stopped: &factory.StoppedSpell{Since: "2026-12-18T09:02:00Z", Reason: "the driver lost and re-claimed its lease 3 times in 10m0s",
			Stopped: factory.StoppedWork{Sessions: 1, Reviews: 2, Trains: 1}},
		Agents: []frame.Agent{{Agent: "claude", State: frame.AgentCooling}, {Agent: "gemini", State: frame.AgentAvailable}}}
	for _, width := range []int{panelWidth, 160} {
		lines, _ := draw(f, View{Full: true}, width, 0, true)
		if !strings.Contains(lines[0], "agents") && !strings.Contains(strings.Join(lines[:4], "\n"), "claude") {
			t.Fatalf("width %d does not lay the agents beside the header:\n%s", width, strings.Join(lines, "\n"))
		}
		if !strings.HasPrefix(lines[0], "\x1b["+alarmStyle+"mFACTORY STOPPED") {
			t.Fatalf("AC1: at width %d the banner is not flashing red: %q", width, lines[0])
		}
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, "\x1b["+amber+"mhub slow 3.2s\x1b[0m") || strings.Contains(joined, "hub ok") {
			t.Fatalf("AC3: at width %d the hub is not amber:\n%q", width, joined)
		}
		var banner []string
		for _, m := range regexp.MustCompile(regexp.QuoteMeta("\x1b["+alarmStyle+"m")+"(.*?)"+regexp.QuoteMeta("\x1b[0m")).FindAllStringSubmatch(joined, -1) {
			banner = append(banner, strings.TrimSpace(m[1]))
		}
		if !strings.Contains(strings.Join(banner, " "), "stopped: 1 session, 2 reviews, 1 train") {
			t.Fatalf("AC1: at width %d the red banner reads %q", width, banner)
		}
	}
}

func TestAC3AnUnreachableHubIsNeverAmber(t *testing.T) {
	f := frame.Frame{Factory: "press", Mode: "observe", View: "all", Hub: frame.Hub{UnreachableSince: "2026-12-18T09:00:00Z", SlowMedianMS: 30000}}
	lines, _ := draw(f, View{}, 200, 0, true)
	if strings.Contains(lines[0], amber) || !strings.Contains(lines[0], "\x1b["+red+"mhub unreachable since 2026-12-18T09:00:00Z\x1b[0m") {
		t.Fatalf("AC3: an unreachable hub reads %q", lines[0])
	}
}
