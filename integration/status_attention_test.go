package integration

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func TestStatusAttentionThroughTheCLI(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	claim := factory.DriverClaim{Host: "machine-a"}
	lease, err := f.ClaimDriver("satelle", claim)
	if err != nil {
		t.Fatal(err)
	}

	if code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention"); code != 0 || out != "" {
		t.Fatalf("AC2: nothing waits: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention", "--json"); code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("AC2/AC4: nothing waits as JSON: exit %d\n%s%s", code, out, errOut)
	}

	id := x.story(t, "held for infrastructure", "")
	station := snapshotOf(t, x.project).Items[id].Station
	if ok, err := f.InfrastructureHold(id, station, "every suited agent is out of quota", []string{"claude"}); !ok || err != nil {
		t.Fatalf("infrastructure hold: %v %v", ok, err)
	}
	release := "satelle unpark " + id + " --why REASON"
	code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], id+" story ") || !strings.Contains(lines[0], factory.Infrastructure) ||
		!strings.HasSuffix(lines[0], "release: "+release) {
		t.Fatalf("AC1: exit %d\n%s%s", code, out, errOut)
	}
	code, out, errOut = x.c.exec(x.repo, "", nil, "status", "--attention", "--json")
	var rows []frame.Attention
	if err := json.Unmarshal([]byte(out), &rows); code != 1 || err != nil || len(rows) != 1 || rows[0].ID != id ||
		rows[0].Command != release || rows[0].Age == "" || rows[0].Cause == "" || !sameAttentionLine(rows[0], lines[0]) {
		t.Fatalf("AC4: exit %d, %v, %+v\n%s%s", code, err, rows, out, errOut)
	}

	if err := f.ReleaseDriver("satelle", factory.DriverClaim{Host: claim.Host, Epoch: lease.Epoch}); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = x.c.exec(x.repo, "", nil, "status", "--attention")
	lines = strings.Split(strings.TrimSpace(out), "\n")
	if code != 1 || len(lines) != 2 || !strings.HasPrefix(lines[0], "primary primary ") || !strings.HasPrefix(lines[1], id+" ") {
		t.Fatalf("AC3: exit %d\n%s%s", code, out, errOut)
	}

	x.c.expect(0, x.repo, "unpark", id, "--why", "released")
	if code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention"); code != 1 || strings.Contains(out, id) {
		t.Fatalf("AC1: the released story is still listed: exit %d\n%s%s", code, out, errOut)
	}

	for _, other := range []string{"--raw", "--observe"} {
		if code, _, errOut := x.c.exec(x.repo, "", nil, "status", "--attention", other); code != 1 ||
			!strings.Contains(errOut, "status --attention cannot be combined with --raw or --observe") {
			t.Fatalf("--attention %s: exit %d\n%s", other, code, errOut)
		}
	}
}

func TestAC1AC2AFailedRegressionOnMainIsListedUntilALaterRunPasses(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	failed := factory.CheckRun{Member: "satelle-2", Workflow: "Regression", Branch: "main", Repo: "orbelle/satelle-2", Run: 7001, Attempt: 1,
		URL: "https://github.com/orbelle/satelle-2/actions/runs/7001", Commit: "4b1f0c2d9e8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c",
		Conclusion: "failure", Failing: []string{"TestRaceInSweep", "TestTrainLands/rebased"}}
	if wrote, err := f.RecordCheckRun(failed); !wrote || err != nil {
		t.Fatalf("AC1: record the failed run: %v %v", wrote, err)
	}
	code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], "check-7001 check ") ||
		!strings.Contains(lines[0], failed.URL) || !strings.Contains(lines[0], "commit 4b1f0c2d9e8a") ||
		!strings.Contains(lines[0], "failing: TestRaceInSweep, TestTrainLands/rebased") || !strings.Contains(lines[0], "Regression run 7001 on main of satelle-2 failed") {
		t.Fatalf("AC1: exit %d\n%s%s", code, out, errOut)
	}
	code, out, errOut = x.c.exec(x.repo, "", nil, "status", "--attention", "--json")
	var rows []frame.Attention
	if err := json.Unmarshal([]byte(out), &rows); code != 1 || err != nil || len(rows) != 1 || rows[0].Kind != frame.AttentionCheck ||
		rows[0].Command != "gh run view 7001 --repo orbelle/satelle-2 --log-failed" || !sameAttentionLine(rows[0], lines[0]) {
		t.Fatalf("AC1: exit %d, %v, %+v\n%s%s", code, err, rows, out, errOut)
	}

	passed := failed
	passed.Run, passed.URL, passed.Commit, passed.Conclusion, passed.Failing = 7002, "https://github.com/orbelle/satelle-2/actions/runs/7002", "9a8b7c6d5e4f", "success", nil
	if wrote, err := f.RecordCheckRun(passed); !wrote || err != nil {
		t.Fatalf("AC2: record the passing run: %v %v", wrote, err)
	}
	if code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention"); code != 0 || out != "" {
		t.Fatalf("AC2: the failure is still listed: exit %d\n%s%s", code, out, errOut)
	}
	if wrote, err := f.RecordCheckRun(passed); wrote || err != nil {
		t.Fatalf("AC2: a second pass with no failure open was recorded: %v %v", wrote, err)
	}
}

func sameAttentionLine(row frame.Attention, line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return false
	}
	row.Age = strings.TrimSuffix(fields[2], ":")
	return row.Line() == line
}
