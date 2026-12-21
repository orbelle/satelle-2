package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC3SatelleStatusShowsAnOpenBreakGlassAndAC4NotOnceClosed(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	b, err := f.OpenBreakGlass("bob", "sev-1: the hub is down", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := frame.Build(s, frame.Settings{Now: now})
	if fr.BreakGlass == nil || *fr.BreakGlass != b {
		t.Fatalf("AC3: the frame holds %+v", fr.BreakGlass)
	}
	text := strings.Join(Render(fr, View{}, 400, 0), "\n")
	if !strings.Contains(text, b.Line()) {
		t.Fatalf("AC3: satelle status lacks %q:\n%s", b.Line(), text)
	}
	if _, err := f.CloseBreakGlass("bob"); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if text := strings.Join(Render(frame.Build(s, frame.Settings{Now: now}), View{}, 400, 0), "\n"); strings.Contains(text, "BREAK-GLASS") {
		t.Fatalf("AC4: satelle status shows a closed break-glass:\n%s", text)
	}
}
