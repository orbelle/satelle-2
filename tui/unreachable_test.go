package tui

import (
	"strings"
	"testing"
)

func TestAC1StatusShowsTheWholeUnreachableSinceTimeWhateverTheFactoryAndMemberNames(t *testing.T) {
	f := fixture()
	f.Factory, f.Member = "satelle-2-factory-with-a-long-name", "satelle-2-infra"
	f.Hub.OK, f.Hub.UnreachableSince = false, "2026-12-18T09:00:00Z"
	lines := Render(f, View{}, 80, 0)
	found := false
	for _, line := range lines {
		if len([]rune(line)) > 80 {
			t.Fatalf("AC1: a line is wider than 80 columns: %q", line)
		}
		if strings.Contains(line, "hub unreachable since 2026-12-18T09:00:00Z") {
			found = true
		}
	}
	if !found {
		t.Fatalf("AC1: no whole \"hub unreachable since 2026-12-18T09:00:00Z\" line in\n%s", strings.Join(lines, "\n"))
	}
}
