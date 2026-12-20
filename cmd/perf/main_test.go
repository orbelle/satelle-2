package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fixtureCost = `package fixture

const Loads = %LOADS%

func StateLoads(commands int) int { return commands * Loads }
`

const fixturePerfTest = `//go:build perf

package fixture

import (
	"fmt"
	"testing"
)

func TestCommandCostDoesNotGrowWithTheLedger(t *testing.T) {
	fmt.Printf("satelle-perf\t%s\tallocated-per-command-bytes\t%d\t1.5\t16384\n", t.Name(), 50000+StateLoads(1)*4000000)
	fmt.Printf("satelle-perf\t%s\tcpu-per-command-ns\t%d\t2\t100000\n", t.Name(), 70000)
}
`

const fixtureUnitTest = `package fixture

import "testing"

func TestAStateLoadIsCounted(t *testing.T) {
	if StateLoads(2) != 2*Loads {
		t.Fatal("miscounted")
	}
}
`

type fixture struct {
	t   *testing.T
	dir string
}

func newFixture(t *testing.T, loads string) *fixture {
	t.Helper()
	x := &fixture{t: t, dir: t.TempDir()}
	x.write("go.mod", "module example.org/fixture\n\ngo 1.25\n")
	x.write("cost.go", strings.ReplaceAll(fixtureCost, "%LOADS%", loads))
	x.write("cost_perf_test.go", fixturePerfTest)
	x.write("cost_test.go", fixtureUnitTest)
	x.git("init", "-q", "-b", "main")
	x.commit("the cost of a command")
	return x
}

func (x *fixture) write(name, body string) {
	x.t.Helper()
	if err := os.WriteFile(filepath.Join(x.dir, name), []byte(body), 0o644); err != nil {
		x.t.Fatal(err)
	}
}

func (x *fixture) git(args ...string) {
	x.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=fixture", "-c", "user.email=fixture@example.org", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = x.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		x.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (x *fixture) commit(msg string) {
	x.t.Helper()
	x.git("add", "-A")
	x.git("commit", "-q", "-m", msg)
}

func (x *fixture) perf(base string) (int, string) {
	x.t.Helper()
	var out bytes.Buffer
	code := Run(x.t.Context(), x.dir, base, 2, &out)
	return code, out.String()
}

func TestAC2PerfAgainstTheRevisionItRunsOnPasses(t *testing.T) {
	x := newFixture(t, "0")
	code, out := x.perf("HEAD")
	if code != 0 || !strings.Contains(out, "perf: pass against BASE") || !strings.Contains(out, "best of 1 interleaved round(s)") || strings.Contains(out, "measuring again") {
		t.Fatalf("AC2: perf against the revision it runs on exited %d or measured a passing package again:\n%s", code, out)
	}
	for _, metric := range []string{"allocated-per-command-bytes", "cpu-per-command-ns"} {
		if !strings.Contains(out, "ok TestCommandCostDoesNotGrowWithTheLedger "+metric) {
			t.Errorf("AC2: %s was not compared:\n%s", metric, out)
		}
	}
	if strings.Contains(out, "TestAStateLoadIsCounted") {
		t.Errorf("AC2: perf ran a test without the perf tag:\n%s", out)
	}
}

func TestAC4PerfFailsAndNamesTheTestWhenARevisionRestoresAFullStateLoadPerCommand(t *testing.T) {
	x := newFixture(t, "0")
	x.write("cost.go", strings.ReplaceAll(fixtureCost, "%LOADS%", "1"))
	x.commit("one full state load per command")
	code, out := x.perf("HEAD~1")
	if code != 1 {
		t.Fatalf("AC4: perf exited %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, "round 2 of 2: measuring again ., where HEAD exceeds") {
		t.Errorf("AC4: the exceeding package was not measured again before failing:\n%s", out)
	}
	if !strings.Contains(out, "FAIL TestCommandCostDoesNotGrowWithTheLedger allocated-per-command-bytes") {
		t.Errorf("AC4: the failure does not name the test and its metric:\n%s", out)
	}
	if !strings.Contains(out, "ok TestCommandCostDoesNotGrowWithTheLedger cpu-per-command-ns") {
		t.Errorf("AC4: a metric within its ratio was not passed:\n%s", out)
	}
}

func TestAC4APerfTestThatFailsAtHeadFailsTheRunAndIsNamed(t *testing.T) {
	x := newFixture(t, "0")
	x.write("cost_perf_test.go", strings.Replace(fixturePerfTest, "\tfmt.Printf(\"satelle-perf", "\tt.Fatal(\"the command did not run\")\n\tfmt.Printf(\"satelle-perf", 1))
	code, out := x.perf("HEAD")
	if code != 1 || !strings.Contains(out, "FAIL TestCommandCostDoesNotGrowWithTheLedger at HEAD") {
		t.Fatalf("AC4: a perf test failing at HEAD gave exit %d:\n%s", code, out)
	}
}

func TestAC2AMetricBeyondItsRatioButWithinItsFloorPasses(t *testing.T) {
	x := newFixture(t, "0")
	x.write("cost_perf_test.go", strings.Replace(fixturePerfTest, "t.Name(), 70000)", "t.Name(), 70000+Extra)", 1))
	x.write("extra.go", "package fixture\n\nconst Extra = 0\n")
	x.commit("a cost that can grow")
	x.write("extra.go", "package fixture\n\nconst Extra = 90000\n")
	code, out := x.perf("HEAD")
	if code != 0 || !strings.Contains(out, "ok TestCommandCostDoesNotGrowWithTheLedger cpu-per-command-ns: 160000 at HEAD, 70000 at BASE") {
		t.Fatalf("AC2: a cost over twice its base by less than its floor did not pass (exit %d):\n%s", code, out)
	}
	x.write("extra.go", "package fixture\n\nconst Extra = 110000\n")
	if code, out := x.perf("HEAD"); code != 1 || !strings.Contains(out, "FAIL TestCommandCostDoesNotGrowWithTheLedger cpu-per-command-ns") {
		t.Fatalf("AC4: a cost over twice its base and its floor did not fail (exit %d):\n%s", code, out)
	}
}

func TestAStoppedRunRemovesItsTreeAndReportsNoComparison(t *testing.T) {
	x := newFixture(t, "0")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	var out bytes.Buffer
	if code := Run(ctx, x.dir, "HEAD", 2, &out); code != 2 || !strings.Contains(out.String(), "perf: stopped") || strings.Contains(out.String(), "pass") {
		t.Fatalf("a stopped run exited %d:\n%s", code, out.String())
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Fatalf("a stopped run left %v in its temporary directory: %v", left, err)
	}
}

func TestPackagesFindsOnlyTestsBehindThePerfTag(t *testing.T) {
	x := newFixture(t, "0")
	if err := os.MkdirAll(filepath.Join(x.dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	x.write("sub/linux_perf_test.go", "//go:build linux && perf\n\npackage sub\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n\nfunc TestA(t *testing.T) {}\n")
	x.write("sub/not_perf_test.go", "//go:build !perf\n\npackage sub\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n")
	pkgs, err := Packages(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(pkgs["."], ","); got != "TestCommandCostDoesNotGrowWithTheLedger" {
		t.Errorf("perf tests of the root: %s", got)
	}
	if got := strings.Join(pkgs["sub"], ","); got != "TestA,TestB" {
		t.Errorf("perf tests of sub: %s", got)
	}
	if len(pkgs) != 2 {
		t.Errorf("packages: %v", pkgs)
	}
}
