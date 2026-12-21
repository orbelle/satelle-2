package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAC3TheReleaseRunsTheCostTestsUnderACgroupOfSixPointTwoFivePercentOfOneCoreAndPublishesNothingOnAFailure(t *testing.T) {
	wf := workflow(t, "release.yml")
	cost := section(t, wf, "  cost:")
	requireAll(t, "AC3", "the cost job", cost,
		"needs: nightly",
		"ref: ${{ inputs.commit || github.sha }}",
		"image: postgres:17-alpine",
		"SATELLE_TEST_POSTGRES_URL: postgres://postgres:release@localhost:5432/postgres?sslmode=disable",
		"sh scripts/cost-gate.sh --sudo || status=$?",
		`exit "$status"`,
	)
	if strings.Contains(cost, "continue-on-error") || strings.Contains(cost, "if:") {
		t.Error("AC3: the cost job can pass on a failed cost test")
	}
	requireAll(t, "AC3", "the images job", section(t, wf, "  images:"), "needs: [nightly, test, load, cost]")
	release := section(t, wf, "  release:")
	requireAll(t, "AC3", "the release job", release, "needs: [nightly, test, load, cost, images]")
	if strings.Contains(release, "if:") || strings.Contains(section(t, wf, "  images:"), "if: always()") {
		t.Error("AC3: the release publishes after a failed cost job")
	}

	script := repoFile(t, "scripts", "cost-gate.sh")
	requireAll(t, "AC3", "scripts/cost-gate.sh", script,
		"quota=6.25%",
		`cpu_max="6250 100000"`,
		"-p CPUQuota=$quota",
		`sudo systemd-run --scope --quiet --uid=$(id -u) --gid=$(id -g)`,
		`/proc/self/cgroup)/cpu.max`,
		`if [ "$max" != "$COST_CPU_MAX" ]; then`,
		"exit $status",
	)
	if build, scope := strings.Index(script, "go test -c"), strings.Index(script, "$scope -p CPUQuota"); build < 0 || scope < build {
		t.Error("AC3: the cost tests are not built before the cgroup runs them")
	}
	if strings.Contains(script[strings.Index(script, "$scope -p CPUQuota"):], "go test ") {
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
	for _, dir := range []string{"server", filepath.Join("server", "ledgerpg")} {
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
			t.Errorf("AC3: the cgroup runs %s, which no test in server or server/ledgerpg defines", n)
		}
	}
}
