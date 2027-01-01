package host_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestARunThatIsToBeKilled(t *testing.T) {
	if !testutil.ToBeKilled() {
		return
	}
	m := hosttest.Alone(t, hosttest.AgentWork())
	m.Paused("sto_killed")
	m.ServeNow()
	m.RaiseAt("sto_killed")
	agent := m.AtWork("sto_killed")
	testutil.Started(t, fmt.Sprintln(agent, filepath.Dir(hosttest.TemporaryOf(t, agent))))
}

func TestAKilledRunLeavesNoAgent(t *testing.T) {
	testutil.Beside(t)
	for _, sig := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			testutil.Beside(t)
			dir := t.TempDir()
			run := exec.Command(os.Args[0], "-test.run=^TestARunThatIsToBeKilled$", "-test.count=1", "-test.timeout=10m")
			run.Env = append(os.Environ(), "TMPDIR="+dir)
			var agent int
			var temporary string
			_, err := fmt.Sscan(testutil.Killed(t, run, sig), &agent, &temporary)
			hosttest.Must(t, err)
			t.Cleanup(func() { os.RemoveAll(temporary) })
			testutil.Until(t, 100*time.Millisecond, "AC5: the agent ends with the run", func() bool { return hosttest.Dead(agent) && len(testutil.ProcessesUnder(dir)) == 0 },
				func() string { return fmt.Sprintf("%d was started, and %v run", agent, testutil.ProcessesUnder(dir)) })
		})
	}
}
