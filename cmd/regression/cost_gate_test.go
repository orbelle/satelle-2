package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAC3TheReleaseRunsTheCostTestsUnderACgroupOfSixPointTwoFivePercentOfOneCoreAndPublishesNothingOnAFailure(t *testing.T) {
	build := repoFile(t, "scripts", "release", "build.sh")
	gate := `sh "$SRC/scripts/cost-gate.sh" >"$DIR/cost-gate.log" 2>&1 ||`
	requireAll(t, "AC3", "scripts/release/build.sh", build,
		`need_tool systemd-run "checking the tools" "$BOTH"`,
		gate,
		`fail "running the cost gate" "$SERVER_APP" "$(last_line "$DIR/cost-gate.log")"`,
	)
	at := strings.Index(build, gate)
	for _, later := range []string{`git -C "$ROOT" worktree add`, "go run ./cmd/dist -version", "docker build", "docker push", "docker save", `>"$SCRATCH/$RECORD"`, `mv "$SCRATCH/$RECORD" "$DIR/$RECORD"`} {
		i := strings.Index(build, later)
		if i < 0 || at < 0 {
			t.Errorf("AC3: scripts/release/build.sh lacks %q or the cost gate", later)
			continue
		}
		if later == `git -C "$ROOT" worktree add` {
			if i > at {
				t.Error("AC3: the cost gate runs before the commit is checked out")
			}
			continue
		}
		if i < at {
			t.Errorf("AC3: %q runs before the cost gate, so a failed cost gate does not stop it", later)
		}
	}
	if strings.Count(build, "scripts/cost-gate.sh") != 1 {
		t.Error("AC3: scripts/release/build.sh runs the cost gate other than once")
	}

	script := repoFile(t, "scripts", "cost-gate.sh")
	scope := "systemd-run --user --scope --quiet -p CPUQuota=$quota"
	requireAll(t, "AC3", "scripts/cost-gate.sh", script,
		"quota=6.25%",
		`cpu_max="6250 100000"`,
		scope,
		`/proc/self/cgroup)/cpu.max`,
		`if [ "$max" != "$COST_CPU_MAX" ]; then`,
		`if [ -n "$failed" ]; then`,
		"exit 1",
	)
	if strings.Contains(script, "set +e") || strings.Contains(script, "|| true") {
		t.Error("AC3: scripts/cost-gate.sh passes on a failed cost test")
	}
	if compile, at := strings.Index(script, "go test -c"), strings.Index(script, scope); compile < 0 || at < compile {
		t.Error("AC3: the cost tests are not built before the cgroup runs them")
	} else if strings.Contains(script[at:], "go test ") {
		t.Error("AC3: the cgroup compiles the tests instead of only running them")
	}
	ran := regexp.MustCompile(`-test\.run "\^\(([^)]*)\)\\\$"`).FindAllStringSubmatch(script, -1)
	var names []string
	for _, m := range ran {
		names = append(names, strings.Split(m[1], "|")...)
	}
	for _, want := range []string{
		"TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget",
		"TestAC4TheBudgetFailsWithTwoPointTwoPointOneNinetyFoursPerRequestExpiryRead",
		"TestAC2TheSameCommandsWriteTheSameBytesAt500And20000Items",
		"TestAC2TheSameCommandsCostTheSameCPUAt500And20000Items",
		"TestAC2TheSameCommandsWriteTheSameWALAt500And20000Items",
		"TestAC4UnderOverloadNoCommandCommitsForAGoneClientAndTheHubRecovers",
		"TestAC1TheSealOfAOneItemCommitCostsTheSameCPUAt800And20000Items",
		"TestAC4ACommitOnTheFactoryProfileLedgerCostsAtMostFiveMillisecondsOfCPU",
	} {
		found := false
		for _, n := range names {
			found = found || n == want
		}
		if !found {
			t.Errorf("AC3: the cgroup does not run %s: %v", want, names)
		}
	}
	sources := ""
	for _, dir := range []string{"server", filepath.Join("server", "ledgerpg"), "factory"} {
		files, err := filepath.Glob(filepath.Join("..", "..", dir, "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			sources += string(raw)
		}
	}
	for _, n := range names {
		if !strings.Contains(sources, "func "+n+"(t *testing.T)") {
			t.Errorf("AC3: the cgroup runs %s, which no test in server, server/ledgerpg or factory defines", n)
		}
	}
}
