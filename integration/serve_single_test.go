package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// AC1, AC4 (sto_d93bc230) end to end: while satelle serve runs for a
// factory with a live session, a second satelle serve in the same control
// checkout, with or without --once, exits non-zero before its first sweep,
// naming the running serve's pid and satelle serve --drain and satelle
// service restart; the running serve and its session carry on. satelle
// serve --drain still finds and signals the running serve, which finishes
// the session and exits.
func TestASecondServeForTheFactoryIsRefused(t *testing.T) {
	x := driverRepo(t, false)
	id := x.story(t, "in flight", "await")
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	session := x.launchedAwait(t, srv, id)
	pid := srv.cmd.Process.Pid
	for _, args := range [][]string{{"serve", "--once", "--adopt-existing"}, {"serve", "--interval", "100ms"}} {
		code, out, stderr := x.c.exec(x.repo, "", nil, args...)
		for _, want := range []string{fmt.Sprintf("satelle serve (pid %d) already runs for this factory on this host", pid),
			"one satelle serve runs per factory per host", "satelle serve --drain", "satelle service restart"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("satelle %v: stderr lacks %q:\n%s", args, want, stderr)
			}
		}
		if code == 0 || strings.Contains(out, "driving") || strings.Contains(out, "parked") {
			t.Fatalf("satelle %v: exit %d, it swept:\n%s%s", args, code, out, stderr)
		}
	}
	if !srv.running() || !running(session) {
		t.Fatalf("the running serve or its session stopped\n%s", srv.out.String())
	}
	b, err := os.ReadFile(filepath.Join(x.project, "runtime", "serve.pid"))
	if err != nil || strings.TrimSpace(string(b)) != strconv.Itoa(pid) {
		t.Fatalf("serve.pid %q %v, want %d", b, err, pid)
	}
	if s := snapshotOf(t, x.project); claimsOf(s, id) != 1 || len(lapsesOf(s, id)) != 0 || s.Items[id].Lease == nil {
		t.Fatalf("%s: claims %d lapses %v lease %+v", id, claimsOf(s, id), lapsesOf(s, id), s.Items[id].Lease)
	}

	// AC4: --drain finds and signals it as before.
	if out := x.c.expect(0, x.repo, "serve", "--drain"); !strings.Contains(out, fmt.Sprintf("satelle serve (pid %d) is draining", pid)) {
		t.Fatalf("drain: %s", out)
	}
	within(t, 10*time.Second, "the drain", srv.out.String, func() bool { return strings.Contains(srv.out.String(), "draining:") })
	writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
	if err := srv.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, srv.out.String())
	}
	x.presentedOnce(t, id, srv.out.String())
	// The claim went with it: the next serve starts.
	x.serve(t)
}

// AC3 (sto_d93bc230) end to end: a serve killed with SIGKILL leaves
// serve.pid and serve.lock behind; the next serve starts and sweeps
// normally.
func TestServeStartsAfterAKilledServe(t *testing.T) {
	x := driverRepo(t, false)
	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	within(t, 30*time.Second, "the serve banner", srv.out.String, func() bool { return strings.Contains(srv.out.String(), "driving") })
	if err := srv.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = srv.exit(t, 30*time.Second)
	pid := strconv.Itoa(srv.cmd.Process.Pid)
	for _, name := range []string{"serve.pid", "serve.lock"} {
		if b, err := os.ReadFile(filepath.Join(x.project, "runtime", name)); err != nil || strings.TrimSpace(string(b)) != pid {
			t.Fatalf("%s after the kill: %q %v", name, b, err)
		}
	}
	if out := x.serve(t); strings.Contains(out, "already runs") {
		t.Fatalf("the stale files blocked the next serve:\n%s", out)
	}
	next := x.startServe(t, "--interval", "100ms", "--tick", "200ms")
	within(t, 30*time.Second, "the next serve's banner", next.out.String, func() bool { return strings.Contains(next.out.String(), "driving") })
	if b, _ := os.ReadFile(filepath.Join(x.project, "runtime", "serve.pid")); strings.TrimSpace(string(b)) != strconv.Itoa(next.cmd.Process.Pid) {
		t.Fatalf("serve.pid %q, want %d", b, next.cmd.Process.Pid)
	}
}
