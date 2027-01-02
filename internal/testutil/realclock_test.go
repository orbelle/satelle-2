package testutil

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const clocksRun = "SATELLE_TEST_CLOCKS"

func TestTheRealClockOfAnotherRun(t *testing.T) {
	run := os.Getenv(clocksRun)
	if run == "" {
		return
	}
	if run == "without a reason" {
		OnTheRealClock(t, "")
		return
	}
	t.Run("sets a variable", func(t *testing.T) {
		t.Setenv(clocksRun, run)
		OnTheRealClock(t, "it sets a variable", Alone)
	})
	const tests = 12
	var mu sync.Mutex
	in, most, settled := 0, 0, false
	t.Cleanup(func() { os.Stdout.WriteString("at most " + strconv.Itoa(most) + " ran at once\n") })
	count := func(by int) {
		mu.Lock()
		defer mu.Unlock()
		in += by
		most = max(most, in)
	}
	for n := range tests {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			OnTheRealClock(t, "it counts the tests beside it")
			count(1)
			defer count(-1)
			Until(t, time.Millisecond, "each test runs or waits for its place", func() bool {
				mu.Lock()
				defer mu.Unlock()
				settled = settled || in+waitForAPlace() == tests
				return settled
			}, nil)
		})
	}
}

func waitForAPlace() (n int) {
	stacks := make([]byte, 1<<20)
	for one := range strings.SplitSeq(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
		state, calls, _ := strings.Cut(one, "\n")
		if strings.Contains(state, "[chan send") && strings.Contains(calls, ".OnTheRealClock(") {
			n++
		}
	}
	return n
}

func TestAtMostFourTestsOnTheRealClockRunAtOnce(t *testing.T) {
	t.Parallel()
	runs := func(run string) (string, error) {
		again := exec.Command(os.Args[0], "-test.run=^TestTheRealClockOfAnotherRun$", "-test.count=1", "-test.parallel=16", "-test.timeout=10m")
		again.Env = append(os.Environ(), clocksRun+"="+run)
		out, err := again.CombinedOutput()
		return string(out), err
	}
	if out, err := runs("twelve"); err != nil || !strings.Contains(out, "at most 4 ran at once") {
		t.Errorf("twelve tests on the real clock: %v\n%s", err, out)
	}
	if out, err := runs("without a reason"); err == nil || !strings.Contains(out, "only for a reason") {
		t.Errorf("a test on the real clock without a reason: %v\n%s", err, out)
	}
}
