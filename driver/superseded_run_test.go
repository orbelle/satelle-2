package driver

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC6ARunSupersededWhileItsStopWasRecordedIsStillKnownSupersededAfterwards(t *testing.T) {
	clock := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return clock }
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"driver-a", "driver-b"} {
		if err := f.AddPrincipal("bob", d, kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
			t.Fatal(err)
		}
	}
	applyProcess(t, f, reconcileProcess(3), revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Fenced", Body: "## Intent\nfence\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	on := func(host string) *factory.Factory {
		g := *f
		g.Origin = factory.Origin{Host: host}
		return &g
	}
	a := on("machine-a")
	it, err := a.Claim("driver-a", factory.Claim{Item: id, For: "claude", Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	e := it.Lease.Epoch
	if err := a.RecordLaunch(id, e, factory.Run{Session: id + "-a", Launcher: "headless", Driver: "machine-a:4242:toka"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetRunState(id, e, factory.RunLive, 4242, ""); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	d := &Driver{Factory: a, Log: &log, Host: "machine-a"}
	if d.supersededRun(id, e) {
		t.Fatal("AC6: a run no other host superseded is reported superseded")
	}
	if !d.setRun(id, e, factory.RunStopping, 0, "its lease was settled elsewhere") {
		t.Fatal(log.String())
	}
	clock = clock.Add(factory.LeaseSeconds*time.Second + time.Second)
	if _, err := f.Lapse(id, e, factory.LapseExpired, 3, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := on("machine-b").Claim("driver-b", factory.Claim{Item: id, For: "claude", Selection: "{}"}); err != nil {
		t.Fatal(err)
	}
	if !d.setRun(id, e, factory.RunStopped, 0, "stopped after its lease was settled") {
		t.Fatal(log.String())
	}
	s, _ := f.Snapshot()
	if n := len(s.Items[id].Superseded); n != 0 {
		t.Fatalf("the stop did not settle the superseded run: %d left", n)
	}
	if !d.supersededRun(id, e) {
		t.Fatal("AC6: a run superseded while its stop was recorded is not known superseded once recorded, so its unpushed commits are never kept as orphan/X-E")
	}
	if (&Driver{Factory: a, Log: &log, Host: "machine-b"}).supersededRun(id, e) {
		t.Fatal("AC6: another host's superseded run is taken for this host's")
	}
}
