package testutil

import (
	"os"
	"os/exec"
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
	var mu sync.Mutex
	in, most := 0, 0
	t.Cleanup(func() { os.Stdout.WriteString("at most " + strconv.Itoa(most) + " ran at once\n") })
	count := func(by int) int {
		mu.Lock()
		defer mu.Unlock()
		in += by
		most = max(most, in)
		return most
	}
	for n := range 12 {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			OnTheRealClock(t, "it counts the tests beside it")
			count(1)
			defer count(-1)
			Until(t, time.Millisecond, "four run at once", func() bool { return count(0) >= 4 }, nil)
			time.Sleep(20 * time.Millisecond)
		})
	}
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
