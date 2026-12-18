package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func deadGroup(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.ProcessState.Pid()
}

func (x *driverFixture) staleSession(t *testing.T, id string) {
	t.Helper()
	x.staleSessionOf(t, id, goneDriver(t))
}

func (x *driverFixture) staleSessionOf(t *testing.T, id, recorder string) {
	t.Helper()
	epoch := leaveSession(t, x.pastFactory(t), id, factory.Run{Group: deadGroup(t), Dir: x.repo, Driver: recorder})
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Lapse(id, epoch, factory.LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	if r := snapshotOf(t, x.project).Items[id].Run; r == nil || r.State != factory.RunLive || r.Epoch != epoch {
		t.Fatalf("%s's session is not recorded running: %+v", id, r)
	}
}

func (x *driverFixture) queueOf(t *testing.T, id string) string {
	t.Helper()
	var fr frame.Frame
	if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	for _, st := range fr.Stories {
		if st.ID == id {
			return st.Queue
		}
	}
	t.Fatalf("%s is not in the frame", id)
	return ""
}

func absentEnds(t *testing.T, s *factory.State, id string, epoch uint64) int {
	t.Helper()
	n := 0
	for _, e := range s.Events {
		if e.Subject != id || e.Operation != factory.OpRunState || e.Epoch != epoch {
			continue
		}
		var ev struct{ State, Why string }
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.State == factory.RunStopped && strings.HasPrefix(ev.Why, "absent") {
			n++
		}
	}
	return n
}

func TestAC4AQueuedStoryClaimsTheSlotADoneStorysStaleSessionWasRecordedAsHolding(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setParallel(t, 1)
	done := x.story(t, "done long ago", "")
	x.staleSession(t, done)
	x.c.expect(0, x.repo, "park", done, "--why", "landed outside the factory")
	landed := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	x.c.expect(0, x.repo, "story", "close", done, "--landed", landed, "--why", "merged")
	s := snapshotOf(t, x.project)
	if it := s.Items[done]; !it.Done || it.Run.State != factory.RunLive {
		t.Fatalf("AC4: the planted story: done %v run %+v", it.Done, it.Run)
	}
	queued := x.story(t, "queued behind it", "work")
	if got := x.queueOf(t, queued); strings.Contains(got, done) {
		t.Fatalf("AC1: %s shows %q: the done story's session takes a slot", queued, got)
	}

	p := x.inProcess(t, nil)
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.d.Wait()
	s = snapshotOf(t, x.project)
	if claimsOf(s, queued) != 1 || opsOf(s, queued, factory.OpLaunch) != 1 {
		t.Fatalf("AC4: %s did not claim the slot on the next sweep: %d claims\n%s", queued, claimsOf(s, queued), p.log.String())
	}
	if it := s.Items[done]; it.Run.State != factory.RunStopped || absentEnds(t, s, done, it.Run.Epoch) != 1 {
		t.Fatalf("AC1: the done story's session: %+v, %d absent ends\n%s", it.Run, absentEnds(t, s, done, it.Run.Epoch), p.log.String())
	}
	for range 2 {
		if err := p.d.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.d.Wait()
	}
	if n := absentEnds(t, snapshotOf(t, x.project), done, 1); n != 1 {
		t.Fatalf("AC1: the done story's session was recorded ended %d times, want once\n%s", n, p.log.String())
	}
}

func TestAC2AC3ServeStartedOverALapsedSessionWithNoProcessFreesItsSlot(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setParallel(t, 1)
	lapsed := x.story(t, "lapsed while serve was down", "await")
	x.staleSession(t, lapsed)
	queued := x.story(t, "queued behind it", "await")
	stale := fmt.Sprintf("%s (session %s-1 still running)", lapsed, lapsed)
	if got := x.queueOf(t, queued); !strings.HasPrefix(got, frame.QueueNoSlot) || !strings.Contains(got, stale) {
		t.Fatalf("AC3: before serve %s shows %q, want the stale holder %s", queued, got, stale)
	}

	srv := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	var running, waiting string
	within(t, 60*time.Second, "a session in the freed slot", srv.out.String, func() bool {
		s := snapshotOf(t, x.project)
		for _, id := range []string{lapsed, queued} {
			if r := s.Items[id].Run; r != nil && r.State == factory.RunLive && s.Items[id].Lease != nil {
				running = id
			}
		}
		return running != "" && absentEnds(t, s, lapsed, 1) == 1
	})
	t.Cleanup(func() {
		for _, id := range []string{lapsed, queued} {
			writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
		}
	})
	s := snapshotOf(t, x.project)
	epoch := s.Items[running].Run.Epoch
	pidFile := filepath.Join(x.agentDir, fmt.Sprintf("pid-%s-%d", running, epoch))
	within(t, 30*time.Second, "the session of "+running, srv.out.String, func() bool { return exists(pidFile) })
	pidOf(t, pidFile)
	if !strings.Contains(srv.out.String(), lapsed+": session "+lapsed+"-1 (epoch 1) recorded ended (absent") {
		t.Fatalf("AC2: serve did not record the lapsed session ended:\n%s", srv.out.String())
	}

	waiting = queued
	if running == queued {
		waiting = lapsed
	}
	got := x.queueOf(t, waiting)
	if strings.Contains(got, "still running") || strings.Contains(got, lapsed+"-1") {
		t.Fatalf("AC3: %s shows %q: a slot holder that is not a live session\n%s", waiting, got, srv.out.String())
	}
	if !strings.HasPrefix(got, frame.QueueNoSlot) || !strings.Contains(got, running+" (claude)") {
		t.Fatalf("AC3: %s shows %q, want the slot held by the live session of %s", waiting, got, running)
	}
}

func TestAC1AC2AC3AStaleSessionIsEndedThoughThePidOfTheDriverThatRecordedItRunsAgain(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setParallel(t, 1)
	host, _ := os.Hostname()
	reloaded := fmt.Sprintf("%s:%d:reloaded", host, os.Getpid())
	done := x.story(t, "done before serve reloaded itself", "")
	x.staleSessionOf(t, done, reloaded)
	x.c.expect(0, x.repo, "park", done, "--why", "landed outside the factory")
	landed := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	x.c.expect(0, x.repo, "story", "close", done, "--landed", landed, "--why", "merged")
	lapsed := x.story(t, "lapsed before the host restarted", "await")
	x.staleSessionOf(t, lapsed, liveDriver(t))
	queued := x.story(t, "queued behind them", "await")
	if got := x.queueOf(t, queued); !strings.Contains(got, lapsed+"-1 still running") && !strings.Contains(got, "session "+lapsed+"-1") {
		t.Fatalf("AC3: before the sweep %s shows %q, want the stale holder %s", queued, got, lapsed)
	}

	p, _ := x.adopter(t)
	if err := p.d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.d.Wait()
	s := snapshotOf(t, x.project)
	for _, id := range []string{done, lapsed} {
		if it := s.Items[id]; it.Run.State != factory.RunStopped || absentEnds(t, s, id, it.Run.Epoch) != 1 {
			t.Fatalf("AC1 AC2: %s's session, recorded by a driver whose pid runs again: %+v, %d absent ends\n%s", id, it.Run, absentEnds(t, s, id, it.Run.Epoch), p.log.String())
		}
	}
	if got := x.queueOf(t, queued); strings.Contains(got, "still running") {
		t.Fatalf("AC3: %s shows %q: a slot holder that is not a live session\n%s", queued, got, p.log.String())
	}
}
