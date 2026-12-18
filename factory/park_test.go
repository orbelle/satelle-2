package factory

import (
	"slices"
	"testing"
)

// x01 D9: a person parks an item so the driver leaves it alone and
// unparks it; the first driver on a ledger never driven parks what was
// already placed unless it adopts it; a ledger already driven is adopted.
func TestParkUnparkAndFirstEnable(t *testing.T) {
	f, _ := trainLedger(t)
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "placed early", Body: "## Intent\nearly\n"})
	if err != nil {
		t.Fatal(err)
	}
	early := r.ID
	parked, err := f.EnableDriver(false)
	if err != nil || !slices.Equal(parked, []string{early}) {
		t.Fatalf("first enable parked %v: %v", parked, err)
	}
	if again, err := f.EnableDriver(false); err != nil || len(again) != 0 {
		t.Fatalf("a second enable parked %v: %v", again, err)
	}
	s, _ := f.Snapshot()
	if h := s.Items[early].Hold; h == nil || h.Obligation != Parked {
		t.Fatalf("not parked: %+v", h)
	}
	if _, err := f.Claim("dev", Claim{Item: early}); err == nil {
		t.Fatal("claimed a parked item")
	}
	if err := f.Unpark("dev", early, ""); err == nil {
		t.Fatal("an agent unparked")
	}
	if err := f.Unpark("bob", early, "work it"); err != nil {
		t.Fatal(err)
	}
	if err := f.Park("dev", early, "stop"); err == nil {
		t.Fatal("an agent parked")
	}
	it, err := f.Claim("dev", Claim{Item: early})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", early, "stop"); err == nil {
		t.Fatal("parked under a live lease")
	}
	if err := f.Release("dev", early, it.Lease.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", early, "stop"); err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", early, "again"); err == nil {
		t.Fatal("parked twice")
	}

	// A not-built hold is recorded once and a person releases it.
	r, _ = raiseConfirmed(f, "bob", StoryFile{Title: "not built", Body: "## Intent\nnb\n"})
	if wrote, err := f.DriverHold(r.ID, "code", "the x action is not built yet"); !wrote || err != nil {
		t.Fatalf("hold: %v %v", wrote, err)
	}
	if wrote, err := f.DriverHold(r.ID, "code", "the x action is not built yet"); wrote || err != nil {
		t.Fatalf("second hold: %v %v", wrote, err)
	}
	if err := f.Unpark("bob", r.ID, "built now"); err != nil {
		t.Fatal(err)
	}

	// A launch hold is recorded once, released once by the driver and
	// again by a person.
	r, _ = raiseConfirmed(f, "bob", StoryFile{Title: "unlaunchable", Body: "## Intent\nul\n"})
	detail := map[string]any{"agents": []string{"gemini"}, "depends": "policy x"}
	if wrote, err := f.LaunchHold(r.ID, "code", "argument list too long", detail); !wrote || err != nil {
		t.Fatalf("launch hold: %v %v", wrote, err)
	}
	if wrote, err := f.LaunchHold(r.ID, "code", "argument list too long", detail); wrote || err != nil {
		t.Fatalf("second launch hold: %v %v", wrote, err)
	}
	s, _ = f.Snapshot()
	if h := s.Items[r.ID].Hold; h == nil || h.Obligation != LaunchFailed || h.Station != "code" {
		t.Fatalf("launch hold: %+v", h)
	}
	if wrote, err := f.ReleaseLaunchHold(r.ID, "installed"); !wrote || err != nil {
		t.Fatalf("release: %v %v", wrote, err)
	}
	if wrote, err := f.ReleaseLaunchHold(r.ID, "installed"); wrote || err != nil {
		t.Fatalf("second release: %v %v", wrote, err)
	}
	if _, err := f.LaunchHold(r.ID, "code", "not found", detail); err != nil {
		t.Fatal(err)
	}
	if err := f.Unpark("bob", r.ID, "fixed"); err != nil {
		t.Fatal(err)
	}

	// A ledger already driven is adopted as it is.
	g, _ := trainLedger(t)
	r, _ = raiseConfirmed(g, "bob", StoryFile{Title: "driven", Body: "## Intent\nd\n"})
	if _, err := g.DriverWait(r.ID, "code", "no agent"); err != nil {
		t.Fatal(err)
	}
	if parked, err := g.EnableDriver(false); err != nil || len(parked) != 0 {
		t.Fatalf("a driven ledger parked %v: %v", parked, err)
	}
}
