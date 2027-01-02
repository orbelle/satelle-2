package host

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAProgramLacksItsRoleUntilALaterBriefOfItEnded(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	ago := func(seconds int) time.Time { return now.Add(-time.Duration(seconds) * time.Second) }
	brief := func(session string, began, ended int, fault string) briefNote {
		n := briefNote{Program: "claude", Session: session, Began: ago(began), Fault: fault}
		if ended >= 0 {
			n.Ended = ago(ended)
		}
		return n
	}
	act := func(session string, acted int) briefNote {
		return briefNote{Program: "claude", Session: session, Acted: ago(acted)}
	}
	const never = -1
	holding := func(t *testing.T, notes ...briefNote) *Factory {
		t.Helper()
		f := &Factory{Root: t.TempDir()}
		for _, n := range notes {
			kind := ofBrief
			if !n.Acted.IsZero() {
				kind = ofAct
			}
			n.path = f.briefNote(kind, n.Program, n.Session)
			must(t, n.write())
			must(t, os.Chtimes(n.path, now, now))
		}
		return f
	}
	says := func(t *testing.T, f *Factory, at time.Time) string {
		t.Helper()
		all, err := f.roleless(at)
		must(t, err)
		var said []string
		for _, r := range all {
			said = append(said, strings.TrimSpace(fmt.Sprintf("%s %.0f %s", r.Program, now.Sub(r.Since).Seconds(), r.Fault)))
		}
		return strings.Join(said, "; ")
	}
	for name, c := range map[string]struct {
		notes []briefNote
		want  string
	}{
		"nothing is noted":                       {nil, ""},
		"a brief is under way":                   {[]briefNote{brief("a", 59, never, "")}, ""},
		"a brief was cut off":                    {[]briefNote{brief("a", 60, never, "")}, "claude 60"},
		"a brief failed":                         {[]briefNote{brief("a", 1, never, "it broke")}, "claude 1 it broke"},
		"a brief ended late":                     {[]briefNote{brief("a", 300, 100, "")}, ""},
		"a brief failed after one that ended":    {[]briefNote{brief("a", 5, 50, "it broke")}, "claude 5 it broke"},
		"two sessions, and the later cause":      {[]briefNote{brief("a", 90, never, "it broke"), brief("b", 70, never, "it stopped")}, "claude 70 it stopped"},
		"a session acted without one":            {[]briefNote{act("a", 3)}, "claude 3"},
		"a session acted after its brief failed": {[]briefNote{brief("a", 90, never, "it broke"), act("a", 3)}, "claude 3 it broke"},
		"another session got it later":           {[]briefNote{act("a", 30), brief("b", 20, 10, "")}, ""},
		"another session got it before":          {[]briefNote{act("a", 3), brief("b", 20, 10, "")}, "claude 3"},
		"another program got it later":           {[]briefNote{act("a", 30), {Program: "agy", Began: ago(20), Ended: ago(10)}}, "claude 30"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := says(t, holding(t, c.notes...), now); got != c.want {
				t.Errorf("it says %q, and not %q", got, c.want)
			}
		})
	}
	for name, c := range map[string]struct {
		notes []briefNote
		noted bool
	}{
		"its own brief ended":                   {[]briefNote{brief("a", 20, 10, "")}, false},
		"its own brief ended before one failed": {[]briefNote{brief("a", 20, 30, ""), brief("b", 9, 8, "")}, false},
		"the last brief that ended named none":  {[]briefNote{brief("b", 40, 30, ""), brief("", 20, 10, "")}, false},
		"a brief that named none came before":   {[]briefNote{brief("", 40, 30, ""), brief("b", 20, 10, "")}, true},
		"it has none":                           {nil, true},
	} {
		t.Run("an act when "+name, func(t *testing.T) {
			f := holding(t, c.notes...)
			must(t, f.Acted("claude", "a"))
			first := says(t, f, time.Now())
			if (first != "") != c.noted {
				t.Errorf("after an act it says %q", first)
			}
			must(t, f.Acted("claude", "a"))
			if again := says(t, f, time.Now()); again != first {
				t.Errorf("after a second act it says %q, and not %q", again, first)
			}
		})
	}
	t.Run("what is old", func(t *testing.T) {
		f := holding(t, act("a", 90), act("b", 80), brief("c", 70, 60, ""), brief("d", 50, 40, ""), act("e", 30), act("f", 20))
		files := func() (names []string) {
			all, err := os.ReadDir(f.runtime(briefFiles))
			must(t, err)
			for _, file := range all {
				names = append(names, file.Name())
			}
			return names
		}
		if got := says(t, f, now.Add(briefKept-time.Hour)); got != "claude 20" || len(files()) != 6 {
			t.Errorf("before its time is over it says %q and keeps %q", got, files())
		}
		for range 2 {
			if got := says(t, f, now.Add(briefKept+time.Hour)); got != "claude 20" {
				t.Errorf("once it is old it says %q", got)
			}
		}
		if kept := files(); !slices.Equal(kept, []string{"act-claude-f.json", "brief-claude-d.json"}) {
			t.Errorf("it keeps %q", kept)
		}
	})
}
