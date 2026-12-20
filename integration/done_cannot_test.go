package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	noFlyctl   = "flyctl is not installed on this host"
	noDocker   = "docker is not running on this host"
	cannotWait = 90 * time.Second
)

type cannotHosts struct {
	j    *joinedHub
	a, b *machine
	w    *sweeps
	id   string
}

func twoHostsWithACannotStory(t *testing.T, cannot string) *cannotHosts {
	t.Helper()
	j := balancedHubOf(t, 1)
	j.pin(aheadOfWall)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	for _, m := range []*machine{a, b} {
		m.patient(t)
	}
	logs := func() string {
		return a.log.String() + a.sessionLogs() + "\n--- machine B\n" + b.log.String() + b.sessionLogs()
	}
	w := &sweeps{j: j, hosts: []*machine{a, b}, logs: logs}
	w.until(t, 2, "both hosts' driver reports", func(s *factory.State) bool { return len(s.Hosts(j.now().UnixMilli())) == 2 })
	h := &cannotHosts{j: j, a: a, b: b, w: w}
	h.id = j.x.story(t, "needs a program one host lacks", "cannot")
	writeFile(t, filepath.Join(j.x.agentDir, "cannot-"+h.id), cannot)
	t.Cleanup(func() {
		a.d.Wait()
		b.d.Wait()
	})
	return h
}

func (h *cannotHosts) sweepUntil(t *testing.T, what string, cond func(*factory.State) bool) *factory.State {
	t.Helper()
	for deadline := time.Now().Add(cannotWait); time.Now().Before(deadline); time.Sleep(sweepInterval) {
		h.w.round(t)
		if s := h.j.state(t); cond(s) {
			return s
		}
	}
	t.Fatalf("timed out waiting for %s\n%s", what, h.w.logs())
	return nil
}

func claimHost(t *testing.T, e factory.Event) string {
	t.Helper()
	var c struct {
		Host string `json:"host"`
	}
	if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
		t.Fatal(err)
	}
	return c.Host
}

func cannotEvents(t *testing.T, s *factory.State, id string) []factory.Cannot {
	t.Helper()
	var out []factory.Cannot
	for _, e := range hubEvents(s, id, factory.OpCannot) {
		var c factory.Cannot
		if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func TestAC1AC2ASessionThatCannotDoTheWorkReturnsTheStoryAndOnlyAnotherHostTakesIt(t *testing.T) {
	t.Parallel()
	h := twoHostsWithACannotStory(t, "machine-a "+noFlyctl+"\n")
	s := h.sweepUntil(t, "machine A's session to return the story with satelle done --cannot", func(s *factory.State) bool {
		return len(cannotEvents(t, s, h.id)) > 0
	})
	got := cannotEvents(t, s, h.id)
	if len(got) != 1 || got[0].Host != h.a.name || got[0].Reason != noFlyctl || got[0].Station != "code" {
		t.Fatalf("AC1: the return records %+v, not host %s, station code and %q\n%s", got, h.a.name, noFlyctl, h.w.logs())
	}
	returned := hubEvents(s, h.id, factory.OpCannot)[0].Sequence
	it := s.Items[h.id]
	if it.Hold != nil || it.Station != "code" || it.Lease != nil && it.Lease.Epoch == got[0].Epoch {
		t.Fatalf("AC1: after the return the story is held %+v at %s with lease %+v, not back in code's queue\n%s", it.Hold, it.Station, it.Lease, h.w.logs())
	}
	if c := it.CannotOn("code", h.a.name); c == nil || c.Reason != noFlyctl {
		t.Fatalf("AC1: the story does not record host %s and its reason: %+v\n%s", h.a.name, it.Cannot, h.w.logs())
	}
	out, err := os.ReadFile(filepath.Join(h.j.x.agentDir, fmt.Sprintf("cannot-out-%s-%d", h.id, got[0].Epoch)))
	if err != nil || !strings.Contains(string(out), "returned "+h.id) || strings.Contains(string(out), "exit ") {
		t.Fatalf("AC1: satelle done --cannot answered %q (%v)\n%s", out, err, h.w.logs())
	}
	s = h.sweepUntil(t, "machine B to claim the returned story", func(s *factory.State) bool {
		for _, e := range hubEvents(s, h.id, factory.OpClaim) {
			if e.Sequence > returned && claimHost(t, e) == h.b.name {
				return true
			}
		}
		return false
	})
	for range 3 {
		h.w.round(t)
	}
	s = h.j.state(t)
	for _, e := range hubEvents(s, h.id, factory.OpClaim) {
		if e.Sequence > returned && claimHost(t, e) == h.a.name {
			t.Fatalf("AC2: machine A claimed the story again at code after returning it\n%s", h.w.logs())
		}
	}
	if strings.Contains(h.a.log.String(), h.id+": waits at code") {
		t.Fatalf("AC2: machine A recorded a wait while machine B could take the story\n%s", h.w.logs())
	}
	if n := len(hubEvents(s, h.id, factory.OpHold)); n != 0 {
		t.Fatalf("AC1: the story was held %d time(s)\n%s", n, h.w.logs())
	}
}

func TestAC3AStoryEveryJoinedHostReturnedWaitsAtItsStationNamingEachHostAndReason(t *testing.T) {
	t.Parallel()
	h := twoHostsWithACannotStory(t, "machine-a "+noFlyctl+"\nmachine-b "+noDocker+"\n")
	h.sweepUntil(t, "both hosts to return the story", func(s *factory.State) bool {
		return len(cannotEvents(t, s, h.id)) == 2
	})
	s := h.sweepUntil(t, "the story to wait naming both hosts", func(s *factory.State) bool {
		it := s.Items[h.id]
		return it.CheckWait != nil && strings.Contains(it.CheckWait.Cause, "--cannot")
	})
	it := s.Items[h.id]
	for _, want := range []string{"host machine-a: " + noFlyctl, "host machine-b: " + noDocker, "waits at code"} {
		if !strings.Contains(it.CheckWait.Cause, want) {
			t.Fatalf("AC3: the wait %q does not name %q\n%s", it.CheckWait.Cause, want, h.w.logs())
		}
	}
	claims := len(hubEvents(s, h.id, factory.OpClaim))
	for range 3 {
		h.w.round(t)
	}
	s = h.j.state(t)
	if it := s.Items[h.id]; it.Hold != nil || it.Station != "code" || len(hubEvents(s, h.id, factory.OpClaim)) != claims {
		t.Fatalf("AC3: the story did not keep waiting at code: hold %+v station %s claims %d then %d\n%s",
			it.Hold, it.Station, claims, len(hubEvents(s, h.id, factory.OpClaim)), h.w.logs())
	}
}
