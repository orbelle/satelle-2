package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const stationLandWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["scope"], return = "code", rounds = 3, next = "update" }
update = { action = "land", command = "land", %s next = "apply" }
apply = { action = "apply", next = "done" }
done = { terminal = true }
`

const landingScript = `#!/bin/sh
set -e
log=%s
if [ -e "$log.busy" ]; then echo overlap >> "$log"; fi
touch "$log.busy"
git fetch -q origin "$SATELLE_BRANCH"
git merge -q --no-edit -m "land $SATELLE_ITEM" "$SATELLE_SHA"
git push -q origin HEAD:refs/heads/main
echo "$SATELLE_ITEM" >> "$log"
echo "landed $SATELLE_ITEM"
rm "$log.busy"
`

const refusingScript = `#!/bin/sh
echo "main is protected: the push was refused" >&2
exit 1
`

func stationLandRepo(t *testing.T, script, route string) (*rebaseFixture, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "landed")
	x := rebaseRepoWith(t, fmt.Sprintf(stationLandWorkflow, route), map[string]string{
		".satelle/satelle.toml": "name = \"app\"\nmode = \"observe\"\n[members.self]\norigin = \"{origin}\"\nmain = \"main\"\n" +
			"[members.self.commands]\nland = \"sh land.sh\"\n",
		".satelle/gates.toml": "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\n",
		"land.sh":             fmt.Sprintf(script, policy.ShellQuote(log)),
	}, nil)
	x.fetchStory = true
	return x, log
}

func landEvent(t *testing.T, s *factory.State, id string) map[string]string {
	t.Helper()
	for _, e := range s.ItemEvents(id) {
		if e.Operation != "item.land" {
			continue
		}
		var ev map[string]string
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	return nil
}

func TestAC1ThePrimaryRunsTheLandCommandOfAStoryAtALandStationAndRecordsTheLanding(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "apply" && !it.Done || !slices.Contains(it.Completed, "update") {
		t.Fatalf("AC1: %s at %s (completed %v), not landed past update\n%s", id, it.Station, it.Completed, x.log)
	}
	tip := strings.TrimSpace(git(t, x.origin, "rev-parse", "refs/heads/main"))
	ev := landEvent(t, s, id)
	if ev == nil || ev["revision"] != tip || ev["reviewed"] != rev || ev["output"] == "" {
		t.Fatalf("AC1: item.land %v, want the landed tip %s, the reviewed revision %s and the output", ev, tip, rev)
	}
	if out, err := x.f.Blob(ev["output"]); err != nil || !strings.Contains(string(out), "landed "+id) {
		t.Fatalf("AC1: the recorded output %q does not hold the land command's: %v", out, err)
	}
	if s.LandedRevision(id) != tip {
		t.Fatalf("AC1: landed revision %s, want %s", s.LandedRevision(id), tip)
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != id+"\n" {
		t.Fatalf("AC1: the land command ran for %q, want %s: %v", got, id, err)
	}
}

func TestAC2ARefusedLandTakesTheStationsReturn(t *testing.T) {
	t.Parallel()
	x, _ := stationLandRepo(t, refusingScript, `return = "code", rounds = 2,`)
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "code" || it.Hold != nil {
		t.Fatalf("AC2: %s at %s held %+v, want returned to code\n%s", id, it.Station, it.Hold, x.log)
	}
	returned := false
	for _, e := range s.ItemEvents(id) {
		if e.Operation == factory.OpReturn && strings.Contains(e.Evidence, "main is protected") && strings.Contains(e.Evidence, `"gate":"land"`) {
			returned = true
		}
	}
	if !returned || landEvent(t, s, id) != nil {
		t.Fatalf("AC2: the return does not name the refusal, or a landing was recorded\n%s", x.log)
	}
}

func TestAC2ARefusedLandAtAStationWithoutAReturnHoldsTheStoryNamingTheRefusal(t *testing.T) {
	t.Parallel()
	x, _ := stationLandRepo(t, refusingScript, "")
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	it := x.state().Items[id]
	if it.Station != "update" || it.Hold == nil || it.Hold.Obligation != "land" || !strings.Contains(it.Hold.Evidence, "main is protected") {
		t.Fatalf("AC2: %s at %s held %+v, want held at update naming the refusal\n%s", id, it.Station, it.Hold, x.log)
	}
}

func TestAC3ThePrimaryLandsSeveralStoriesAtLandOneAtATimeInQueueOrder(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	first, _ := x.coded("the first process change", map[string]string{"first.txt": "1\n"})
	second, _ := x.coded("the second process change", map[string]string{"second.txt": "2\n"})
	third, _ := x.coded("the third process change", map[string]string{"third.txt": "3\n"})
	ours := []string{first, second, third}
	var queued []string
	for _, it := range x.state().Queue() {
		if slices.Contains(ours, it.ID) {
			queued = append(queued, it.ID)
		}
	}
	x.sweep()
	got, err := os.ReadFile(log)
	if err != nil || string(got) != strings.Join(queued, "\n")+"\n" {
		t.Fatalf("AC3: landed %q, want one at a time in queue order %v: %v\n%s", got, queued, err, x.log)
	}
	s := x.state()
	for _, id := range queued {
		if ev := landEvent(t, s, id); ev == nil {
			t.Fatalf("AC3: %s has no landing recorded\n%s", id, x.log)
		}
	}
}

const recordingRefusingScript = `#!/bin/sh
echo ran >> %s
echo "the land command ran again" >&2
exit 1
`

func TestAC1AReviewedRevisionAlreadyOnTheControlBranchIsRecordedAsLandedWithoutRunningTheLandCommandAgain(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, recordingRefusingScript, `return = "code", rounds = 2,`)
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	git(t, x.dev, "push", "-q", "origin", rev+":refs/heads/main")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if !slices.Contains(it.Completed, "update") || it.Hold != nil {
		t.Fatalf("AC1: %s at %s (completed %v, held %+v), want the landing on the control branch recorded\n%s", id, it.Station, it.Completed, it.Hold, x.log)
	}
	if ev := landEvent(t, s, id); ev == nil || ev["revision"] != rev || ev["reviewed"] != rev {
		t.Fatalf("AC1: item.land %v, want the remote tip %s fetched and recorded", ev, rev)
	}
	if got, err := os.ReadFile(log); err == nil {
		t.Fatalf("AC1: the land command ran (%q) for a revision already on the control branch", got)
	}
}

func TestAC2AStoryWhoseBaseIsBehindAProcessChangeOnTheControlBranchIsRefusedWithoutRunningTheLandCommand(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	first, _ := x.coded("the first process change", map[string]string{".satelle/notes/first.md": "first\n"})
	second, secondRev := x.coded("the second process change", map[string]string{".satelle/notes/second.md": "second\n"})
	x.sweep()
	s := x.state()
	if landEvent(t, s, first) == nil {
		t.Fatalf("AC2: the first story was not landed\n%s", x.log)
	}
	it := s.Items[second]
	if it.Station != "update" || it.Hold == nil || !strings.Contains(it.Hold.Evidence, ".satelle tree") || landEvent(t, s, second) != nil {
		t.Fatalf("AC2: %s at %s held %+v, want held at update naming the changed .satelle tree\n%s", second, it.Station, it.Hold, x.log)
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != first+"\n" {
		t.Fatalf("AC2: the land command ran for %q, want only %s: %v", got, first, err)
	}
	if err := fixtureCommand(t, "git", "-C", x.origin, "merge-base", "--is-ancestor", secondRev, "refs/heads/main").Run(); err == nil {
		t.Fatalf("AC2: the refused story's revision %s reached main", secondRev)
	}
}

type joinedLander struct {
	store *replica.Store
	d     *driver.Driver
	log   *syncBuffer
}

func (x *rebaseFixture) joinLander(t *testing.T, url, principal string) *joinedLander {
	t.Helper()
	if err := x.f.AddPrincipal("bob", principal, kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	token, err := hub.AddToken(x.f, "bob", principal)
	if err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(t.TempDir(), "runtime")
	if err := replica.Join(t.Context(), runtime, url, token); err != nil {
		t.Fatal(err)
	}
	store, err := replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	store.Origin = factory.Origin{Host: principal}
	l := &joinedLander{store: store, log: &syncBuffer{}}
	l.d = &driver.Driver{Factory: store, Control: x.repo, Log: l.log, Host: principal, Tick: 50 * time.Millisecond,
		Installed: func([]string) bool { return false }, SlotDir: x.slots,
		AtEpoch: func(n uint64) driver.Ledger { return store.AtDriverEpoch(n) },
		Pull:    func(ctx context.Context) error { return store.Sync(ctx, false) }}
	t.Cleanup(func() { l.d.Stop(time.Minute) })
	return l
}

func (l *joinedLander) sweep(t *testing.T) {
	t.Helper()
	if err := l.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := l.d.Sweep(t.Context()); err != nil {
		t.Fatalf("sweep: %v\n%s", err, l.log.String())
	}
	l.d.Wait()
}

func TestAC1AJoinedPrimaryLandsThroughTheHubWhichRefusesAnUnrecordedOutputAndTheStandbyLandsNothing(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	primary, standby := x.joinLander(t, srv.URL, "lander-a"), x.joinLander(t, srv.URL, "lander-b")
	primary.sweep(t)
	if !primary.d.Primary() {
		t.Fatalf("AC1: lander-a did not take the primary lease\n%s", primary.log.String())
	}
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})

	standby.sweep(t)
	if standby.d.Primary() || landEvent(t, x.state(), id) != nil {
		t.Fatalf("AC1: the standby landed %s\n%s", id, standby.log.String())
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("AC1: the standby ran the land command")
	}

	if err := primary.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	before, err := primary.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	forged := factory.StationLand{Station: "update", Reviewed: rev, Landed: rev, Output: factory.BlobDigest([]byte("never uploaded"))}
	err = primary.store.AtDriverEpoch(before.DriverLease.Epoch).RecordStationLand(before, id, forged)
	if err == nil || !strings.Contains(err.Error(), "does not hold") {
		t.Fatalf("AC1: the hub accepted a landing naming an output it does not hold: %v", err)
	}

	primary.sweep(t)
	s := x.state()
	tip := strings.TrimSpace(git(t, x.origin, "rev-parse", "refs/heads/main"))
	ev := landEvent(t, s, id)
	if ev == nil || ev["revision"] != tip || ev["reviewed"] != rev || ev["output"] == "" {
		t.Fatalf("AC1: item.land %v through the hub, want the landed tip %s and the reviewed %s\n%s", ev, tip, rev, primary.log.String())
	}
	for _, e := range s.ItemEvents(id) {
		if e.Operation == "item.land" && e.Host != "lander-a" {
			t.Fatalf("AC1: the landing was recorded from %q, not the primary lander-a", e.Host)
		}
	}
	if out, err := x.f.Blob(ev["output"]); err != nil || !strings.Contains(string(out), "landed "+id) {
		t.Fatalf("AC1: the hub holds output %q: %v", out, err)
	}
}

const blockingLandScript = `#!/bin/sh
dir=%s
echo $$ > "$dir.pid"
touch "$dir.started"
while [ ! -e "$dir.release" ]; do sleep 0.05; done
echo "$SATELLE_ITEM" >> "$dir"
`

func TestAC1APrimaryFencedWhileTheLandCommandRunsStopsItAndRecordsNothing(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, blockingLandScript, `return = "code", rounds = 2,`)
	var skew atomic.Int64
	x.f.Clock = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	primary := x.joinLander(t, srv.URL, "lander-a")
	primary.sweep(t)
	if !primary.d.Primary() {
		t.Fatalf("AC1: lander-a did not take the primary lease\n%s", primary.log.String())
	}
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	if err := x.f.AddPrincipal("bob", "lander-b", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	if err := primary.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	swept := make(chan error, 1)
	go func() { swept <- primary.d.Sweep(t.Context()) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(log + ".started"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("AC1: the land command did not start\n%s", primary.log.String())
		}
	}
	skew.Store(int64(factory.LeaseSeconds*time.Second + 2*time.Second))
	if _, err := x.f.ClaimDriver("lander-b", factory.DriverClaim{Host: "lander-b"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-swept:
		if err != nil {
			t.Fatalf("sweep: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("AC1: the fenced primary's land command was not stopped\n%s", primary.log.String())
	}
	primary.d.Wait()
	pid, err := os.ReadFile(log + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	group, err := strconv.Atoi(strings.TrimSpace(string(pid)))
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(-group, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("AC1: the land command's process group %d outlived the fenced lease", group)
		}
	}
	writeFile(t, log+".release", "")
	if got, err := os.ReadFile(log); err == nil {
		t.Fatalf("AC1: the land command outlived the fenced lease and ran to %q", got)
	}
	s := x.state()
	if it := s.Items[id]; it.Station != "update" || it.Hold != nil || landEvent(t, s, id) != nil {
		t.Fatalf("AC1: %s at %s held %+v after the fenced land, want it untouched at update\n%s", id, it.Station, it.Hold, primary.log.String())
	}
	if primary.d.Primary() || !strings.Contains(primary.log.String(), "not renewed while the land command ran") {
		t.Fatalf("AC1: the fenced primary did not stop as primary:\n%s", primary.log.String())
	}
}

func TestAC1APrimaryFencedBeforeTheLandCommandStartsDoesNotRunIt(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, `return = "code", rounds = 2,`)
	var skew atomic.Int64
	x.f.Clock = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	primary := x.joinLander(t, srv.URL, "lander-a")
	primary.d.Tick = time.Hour
	primary.sweep(t)
	if !primary.d.Primary() {
		t.Fatalf("AC1: lander-a did not take the primary lease\n%s", primary.log.String())
	}
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	if err := x.f.AddPrincipal("bob", "lander-b", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	if err := primary.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	skew.Store(int64(factory.LeaseSeconds*time.Second + 2*time.Second))
	if _, err := x.f.ClaimDriver("lander-b", factory.DriverClaim{Host: "lander-b"}); err != nil {
		t.Fatal(err)
	}
	if err := primary.d.Sweep(t.Context()); err != nil {
		t.Fatalf("sweep: %v\n%s", err, primary.log.String())
	}
	primary.d.Wait()
	if !strings.Contains(primary.log.String(), id+": land at update not run: the primary lease could not be renewed") {
		t.Fatalf("AC1: the fenced primary did not refuse to run the land command on renewing its lease:\n%s", primary.log.String())
	}
	if got, err := os.ReadFile(log); err == nil {
		t.Fatalf("AC1: the fenced primary ran the land command for %q", got)
	}
	s := x.state()
	if it := s.Items[id]; it.Station != "update" || it.Hold != nil || landEvent(t, s, id) != nil {
		t.Fatalf("AC1: %s at %s held %+v after the fenced primary's sweep, want it untouched at update\n%s", id, it.Station, it.Hold, primary.log.String())
	}
	if primary.d.Primary() {
		t.Fatalf("AC1: the fenced primary still leads:\n%s", primary.log.String())
	}
}

func TestAC1TheHubRefusesAStationLandReadAgainstAMovedOrChangedStory(t *testing.T) {
	t.Parallel()
	x, _ := stationLandRepo(t, landingScript, "")
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	primary := x.joinLander(t, srv.URL, "lander-a")
	primary.sweep(t)
	if !primary.d.Primary() {
		t.Fatalf("AC1: lander-a did not take the primary lease\n%s", primary.log.String())
	}
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	if err := primary.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	before, err := primary.store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	ledger := primary.store.AtDriverEpoch(before.DriverLease.Epoch)
	land := factory.StationLand{Station: "update", Reviewed: rev, Landed: rev}

	moved := *before
	moved.Items = maps.Clone(before.Items)
	at := *before.Items[id]
	at.Station = "code"
	moved.Items[id] = &at
	if err := ledger.RecordStationLand(&moved, id, land); err == nil || !strings.Contains(err.Error(), "is at update, not code") {
		t.Fatalf("AC1: the hub accepted a landing read at another station: %v", err)
	}

	if _, err := x.f.TagStory("bob", id, []string{"read-again"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ledger.RecordStationLand(before, id, land); err == nil || !strings.Contains(err.Error(), "check inputs changed") {
		t.Fatalf("AC1: the hub accepted a landing read before the story changed: %v", err)
	}

	s := x.state()
	if it := s.Items[id]; it.Station != "update" || it.Hold != nil || landEvent(t, s, id) != nil {
		t.Fatalf("AC1: %s at %s held %+v after the refused landings, want it untouched at update", id, it.Station, it.Hold)
	}
}
