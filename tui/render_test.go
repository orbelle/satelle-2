package tui

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/frame"
)

func fixture() frame.Frame {
	route := []string{"backlog", "plan", "code", "unit", "pr", "approval", "approved", "done"}
	wait := "unit: quota"
	return frame.Frame{
		Factory: "press", Mode: "observe", Policy: "c03e1a1234", Hub: frame.Hub{OK: true}, View: "all",
		Stories: []frame.Story{
			{ID: "sto_1a2b3c4d", Title: "Lease holder", Station: "code", Route: route, State: "running", Round: 2, WouldRefuse: 1,
				Who:    &frame.Who{Agent: "claude", Host: "nuc", Session: "7f3abcde"},
				Events: []frame.Event{{Seq: 42, Op: "gate.result", Actor: "satelle", Station: "unit", Gate: "tests", Result: "reject", Evidence: "sha256:" + strings.Repeat("a", 64)}, {Seq: 41, Op: "claim", Actor: "claude", Station: "code"}}},
			{ID: "sto_12345678", Title: "Hidden", State: "done"},
			{ID: "sto_00000001", Title: "Retry", State: "waiting", Station: "unit", Route: route, Waiting: &wait},
			{ID: "sto_00000002", Title: "Scope", State: "held", Station: "pr", Route: route, Obligation: "diff"},
			{ID: "sto_00000003", Title: "Queued", State: "queued"},
		},
		Approvals: []frame.Approval{
			{ID: "req_12345678", Kind: "decision", Item: "sto_00000001", Question: "Which plan?", Options: []string{"free", "paid"}, Screening: &frame.Screening{Verdict: "forward", Screener: "grok", Family: "xai"}},
		},
	}
}

func TestGolden(t *testing.T) {
	const header = "press  policy c03e1a  observe  hub ok  all\n"
	const stories = header + "[Stories] Approvals  1 running  1 held  1 done  1 approvals\n"
	for _, tc := range []struct {
		name string
		view View
		want string
	}{
		{"stories", View{}, stories + `  Story        Progress   i/n Station State r:round !:would-refuse Who/Wait
> sto_1a2b3c4d [##>.....] 3/8 code running r2 !1 claude@nuc 7f3a Lease holder
  sto_00000001 [###>....] 4/8 unit waiting r0 !0 - unit: quota Retry
  sto_00000002 [####>...] 5/8 pr held r0 !0 - diff Scope
  sto_00000003 [........] -/- unplaced queued r0 !0 - Queued`},
		{"detail", View{Detail: true}, stories + `sto_1a2b3c4d  Lease holder
running  code  round 2  would-refuse 1
Route: backlog -> plan -> code -> unit -> pr -> approval -> approved -> done
Holder: claude@nuc 7f3abcde
Last events (newest first)
#42 gate.result satelle unit tests reject
  sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
#41 claim claude code`},
		{"approvals", View{Approvals: true}, header + `Stories [Approvals]  1 running  1 held  1 done  1 approvals
> req_12345678 decision sto_00000001 Which plan?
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

func TestPaneAndPlainText(t *testing.T) {
	f := fixture()
	f.Stories[4].Title = "x\r\n\x1b[2J\t" + strings.Repeat("界", 60)
	for _, width := range []int{1, 40, 80, 100} {
		lines := Render(f, View{Selected: 3}, width, 5)
		if len(lines) != 5 || !strings.HasPrefix(lines[3], ">") {
			t.Fatalf("selected row lost: %q", lines)
		}
		for _, line := range lines {
			if !utf8.ValidString(line) || strings.IndexFunc(line, unicode.IsControl) >= 0 || utf8.RuneCountInString(line)+strings.Count(line, "界") > width {
				t.Fatalf("unsafe or wide: %q", line)
			}
		}
	}
	f.Approvals = nil
	if !strings.Contains(strings.Join(Render(f, View{Approvals: true}, 80, 24), "\n"), "No pending approvals") {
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
	want := `  sto_00000003 [........] -/- unplaced queued r0 !0 - Queued
Candidates
  cnd_1a2b3c4d release integration-tests held 2 stories rev abababa
    carries sto_1a2b3c4d sto_00000001
    held: gate-failed: integration failed on abababa
  cnd_5e6f7a8b release merge-candidate running 0 stories satelle`
	if !strings.HasSuffix(got, want) {
		t.Fatalf("got:\n%s\nwant suffix:\n%s", got, want)
	}
	if d := strings.Join(Render(f, View{Detail: true}, 80, 0), "\n"); !strings.Contains(d, "Candidate: cnd_1a2b3c4d (satelle show cnd_1a2b3c4d)") {
		t.Fatalf("detail lacks the candidate:\n%s", d)
	}
	// Candidates alone are still listed, and fit any width.
	f.Stories = nil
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
