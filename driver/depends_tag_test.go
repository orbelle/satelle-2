package driver

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
)

func dependsRaiseTagged(t *testing.T, f *factory.Factory, source string, tags ...string) string {
	t.Helper()
	front := "+++\ntitle = \"" + source + "\"\n"
	if len(tags) > 0 {
		front += "tags = [\"" + strings.Join(tags, "\", \"") + "\"]\n"
	}
	st, err := factory.ParseStory([]byte(front + "+++\n## Description\n" + source + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = source
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	if r.Item.AwaitsConfirmation() {
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
	}
	return r.ID
}

func TestDependsOnTagAC1AC2ATaggedStoryWaitsAtItsStartThroughIntakeAndSweepsUntilItsDependencyIsDoneThenMovesOn(t *testing.T) {
	f, control := placedControl(t)
	dep := dependsRaiseTagged(t, f, "dep.md")
	main := dependsRaiseTagged(t, f, "main.md", factory.DependsOnTagPrefix+dep)
	for _, id := range []string{dep, main} {
		if err := gate.Intake(t.Context(), f, control, id); err != nil {
			t.Fatal(err)
		}
	}
	if it := dependsWait(t, f, dep); it.Station != "review" {
		t.Fatalf("intake did not move the dependency on: at %q", it.Station)
	}
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log}
	sweep := func() *factory.Item {
		t.Helper()
		if err := d.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		d.Wait()
		return dependsWait(t, f, main)
	}
	if it := dependsWait(t, f, main); it.Station != "queue" {
		t.Fatalf("AC1: intake moved main past its start before %s was done: at %q", dep, it.Station)
	}
	it := sweep()
	if it.Station != "queue" || it.Hold != nil || it.CheckWait == nil || !slices.Equal(it.CheckWait.WaitsFor, []string{dep}) ||
		it.CheckWait.Cause != factory.DependencyWaitCause([]string{dep}) {
		t.Fatalf("AC1: main at %q, hold %+v, wait %+v\n%s", it.Station, it.Hold, it.CheckWait, log.String())
	}
	if err := f.Park("bob", dep, "closing"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", dep, strings.Repeat("c", 40), "landed"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if it = sweep(); it.Station == "review" {
			break
		}
	}
	if it.Station != "review" || it.Hold != nil || it.WaitsForDependencies() {
		t.Fatalf("AC2: main was not released once %s was done: at %q, hold %+v, wait %+v\n%s", dep, it.Station, it.Hold, it.CheckWait, log.String())
	}
}
