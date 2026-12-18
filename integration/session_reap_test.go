package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type reapedRun struct {
	State string `json:"state"`
	Ended *struct {
		Count    int      `json:"count"`
		Commands []string `json:"commands"`
	} `json:"ended"`
}

func backgroundPids(t *testing.T, x *driverFixture, id string, log func() string) []int {
	t.Helper()
	path := filepath.Join(x.agentDir, "bg-"+id)
	within(t, 60*time.Second, id+"'s background processes", log, func() bool {
		_, err := os.Stat(path)
		return err == nil
	})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	if len(pids) != 2 {
		t.Fatalf("background pids %v", pids)
	}
	return pids
}

func TestAC4AC2ABackgroundSleepIsEndedWithinSixSecondsOfItsSessionAndTheEndEventNamesIt(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "leaves sleeps behind", "background")
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "100ms")
	pids := backgroundPids(t, x, id, srv.out.String)
	for _, pid := range pids {
		if !running(pid) {
			t.Fatalf("background process %d is not running before the session ends\n%s", pid, srv.out.String())
		}
	}
	within(t, 60*time.Second, "the agent's exit", srv.out.String, func() bool {
		_, err := os.Stat(filepath.Join(x.agentDir, "exiting-"+id))
		return err == nil
	})
	within(t, 6*time.Second, "AC4: the background processes' end", srv.out.String, func() bool {
		return !running(pids[0]) && !running(pids[1])
	})
	var end reapedRun
	within(t, 30*time.Second, "the session's end event", srv.out.String, func() bool {
		for _, r := range evidenceOf[reapedRun](t, snapshotOf(t, x.project), factory.OpRunState, id) {
			if r.State == factory.RunStopped {
				end = r
				return true
			}
		}
		return false
	})
	if end.Ended == nil || end.Ended.Count != 2 || len(end.Ended.Commands) != 2 {
		t.Fatalf("AC2: the end event's evidence %+v\n%s", end.Ended, srv.out.String())
	}
	if n := len(slices.DeleteFunc(slices.Clone(end.Ended.Commands), func(c string) bool { return c != "sleep" })); n != 2 {
		t.Fatalf("AC4: the end event does not name both sleeps: %v", end.Ended.Commands)
	}
	if !strings.Contains(srv.out.String(), "left 2 processes running; ended them: sleep, sleep") {
		t.Fatalf("AC2: serve's log does not report the ended processes\n%s", srv.out.String())
	}
}

func TestAC3ServeStoppingOnSIGTERMSignalsNoProcessOfALiveSession(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "handed over with sleeps", "background-await")
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "100ms")
	leader := x.launchedAwait(t, srv, id)
	pids := backgroundPids(t, x, id, srv.out.String)
	if err := srv.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := srv.exit(t, 30*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, srv.out.String())
	}
	if !strings.Contains(srv.out.String(), id+": handed over session "+id+"-1") {
		t.Fatalf("serve did not hand the session over\n%s", srv.out.String())
	}
	for _, pid := range append([]int{leader}, pids...) {
		if !running(pid) {
			t.Fatalf("AC3: process %d of the handed-over session was signalled\n%s", pid, srv.out.String())
		}
	}
	for _, r := range evidenceOf[reapedRun](t, snapshotOf(t, x.project), factory.OpRunState, id) {
		if r.State == factory.RunStopped || r.Ended != nil {
			t.Fatalf("AC3: the handed-over session was recorded ended: %+v", r)
		}
	}
}
