package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AC3AResumeAtCodeAfterAnApprovalRejectLetsTheNextApprovalLaunch(t *testing.T) {
	x := reviewRepo(t, false)
	x.present(t, "approval refused", false, func(wt string) {
		writeFile(t, filepath.Join(wt, "fixture-check"), "true\n")
		git(t, wt, "add", "fixture-check")
	})
	first := x.run(t, "APPROVED", "reject")
	if first.Gates[1].Kind != "approval" || first.Gates[1].Result != "reject" || first.Gates[1].Round != 1 {
		t.Fatalf("the approval did not reject round 1: %+v", first)
	}
	it := snapshotOf(t, x.project).Items[x.id]
	if it.Station != "code" || it.Rejections["review"] != 1 {
		t.Fatalf("not returned to code after the approval reject: %+v", it)
	}
	claimed, err := x.f.Claim("claude", factory.Claim{Item: x.id})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := x.f.Lapse(x.id, claimed.Lease.Epoch, factory.LapseEnded, 0, nil); !held || err != nil {
		t.Fatalf("lapse held %v: %v", held, err)
	}
	if it := snapshotOf(t, x.project).Items[x.id]; it.Hold == nil || it.Station != "code" {
		t.Fatalf("not held at code: %+v", it)
	}
	x.c.expect(0, x.repo, "principal", "add", "orc", "--kind", "agent", "--roles", "orchestrator")
	if code, out, errOut := x.c.exec(x.repo, "", []string{"SATELLE_PRINCIPAL=orc", "CLAUDECODE=1"}, "resume", x.id, "--why", "the session crash is fixed"); code != 0 {
		t.Fatalf("resume (%d): %s%s", code, out, errOut)
	}
	if it := snapshotOf(t, x.project).Items[x.id]; it.Hold != nil || it.Station != "code" || it.Rejections["review"] != 1 {
		t.Fatalf("after the resume at code: %+v", it)
	}
	if err := os.Remove(filepath.Join(x.capture, "calls")); err != nil {
		t.Fatal(err)
	}
	next := x.present(t, "approval earned", false, func(wt string) {
		git(t, wt, "rm", "-q", "fixture-check")
	})
	second := x.run(t, "APPROVED", "pass")
	if len(second.Gates) != 2 || second.Gates[1].Kind != "approval" || second.Gates[1].Round != 2 ||
		second.Gates[1].Result != "pass" || second.Gates[1].Revision != next.Revision {
		t.Fatalf("AC1: the approval after the resume did not record a pass: %+v", second)
	}
	calls, err := os.ReadFile(filepath.Join(x.capture, "calls"))
	if err != nil || !strings.Contains(string(calls), "approver") {
		t.Fatalf("AC3: the approval review after the resume did not launch: %q %v", calls, err)
	}
	if it := snapshotOf(t, x.project).Items[x.id]; !it.Done || it.ApprovedBy != "approver" {
		t.Fatalf("AC1: the approved story did not finish: %+v", it)
	}
}
