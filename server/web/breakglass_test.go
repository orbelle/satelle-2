package web

import (
	"html"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC3TheFactoryPageShowsAnOpenBreakGlassAndAC4NotOnceItEnds(t *testing.T) {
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
	body := renderFactory(t, FactoryOf("home", frame.Build(s, frame.Settings{Now: now}), now))
	want := `<p class="factory-breakglass" role="alert">` + html.EscapeString(b.Line()) + `</p>`
	if !strings.Contains(body, want) {
		t.Fatalf("AC3: the factory page lacks %s:\n%s", want, body)
	}
	later := now.Add(time.Hour)
	if body := renderFactory(t, FactoryOf("home", frame.Build(s, frame.Settings{Now: later}), later)); strings.Contains(body, "factory-breakglass") {
		t.Fatal("AC4: the factory page shows an expired break-glass")
	}
}
