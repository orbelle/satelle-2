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
	r, err := f.NewStory("bob", StoryFile{Title: "placed early", Body: "## Intent\nearly\n"})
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
	r, _ = f.NewStory("bob", StoryFile{Title: "not built", Body: "## Intent\nnb\n"})
	if wrote, err := f.DriverHold(r.ID, "code", "the x action is not built yet"); !wrote || err != nil {
		t.Fatalf("hold: %v %v", wrote, err)
	}
	if wrote, err := f.DriverHold(r.ID, "code", "the x action is not built yet"); wrote || err != nil {
		t.Fatalf("second hold: %v %v", wrote, err)
	}
	if err := f.Unpark("bob", r.ID, "built now"); err != nil {
		t.Fatal(err)
	}

	// A ledger already driven is adopted as it is.
	g, _ := trainLedger(t)
	r, _ = g.NewStory("bob", StoryFile{Title: "driven", Body: "## Intent\nd\n"})
	if _, err := g.DriverWait(r.ID, "code", "no agent"); err != nil {
		t.Fatal(err)
	}
	if parked, err := g.EnableDriver(false); err != nil || len(parked) != 0 {
		t.Fatalf("a driven ledger parked %v: %v", parked, err)
	}
}
