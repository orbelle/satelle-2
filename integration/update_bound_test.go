//go:build !race

package integration

import (
	"fmt"
	"github.com/orbelle/satelle/v2/internal/release"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAC7StatusAndDoctorShowTheUpdateAndTheSessionStartDoesNot(t *testing.T) {
	srv := bothReleases(t)
	x := releaseDriverRepo(t, srv, olderAssets)
	want := fmt.Sprintf("satelle %s is installed, %s is the latest release (2 versions behind); update with: satelle update", olderVersion, fixtureVersion)
	if out := x.c.expect(0, x.repo, "status"); !strings.Contains(out, want) {
		t.Fatalf("AC7: status lacks %q:\n%s", want, out)
	}
	if _, out, errOut := x.c.exec(x.repo, "", nil, "doctor"); !strings.Contains(out, want) {
		t.Fatalf("AC7: doctor lacks %q:\n%s%s", want, out, errOut)
	}
	code, out, errOut := x.c.exec(x.repo, strings.ReplaceAll(mustRead(t, filepath.Join("testdata", "claude", "session_start.json")), "__CWD__", jsonEscaped(x.repo)),
		[]string{"CLAUDE_PROJECT_DIR=" + x.repo}, "hook", "claude", "SessionStart")
	if code != 0 || strings.Contains(out, "is the latest release") {
		t.Fatalf("AC3: the session-start context carries the update notice: exit %d\n%s%s", code, out, errOut)
	}
	latestAsked := func() int {
		n := 0
		for _, p := range srv.asked() {
			if p == "/releases/latest" {
				n++
			}
		}
		return n
	}
	if n := latestAsked(); n != 1 {
		t.Fatalf("AC7: the latest release was asked for %d times, want once (then cached)", n)
	}

	slow := releaseDriverRepo(t, srv, olderAssets)
	srv.setDelay(30 * time.Second)
	defer srv.setDelay(0)
	for _, args := range [][]string{{"status"}, {"doctor"}} {
		start := time.Now()
		slow.c.exec(slow.repo, "", nil, args...)
		if took := time.Since(start); took > release.CheckWait+3*time.Second {
			t.Fatalf("AC7: satelle %v waited %s on a release host that does not answer", args, took)
		}
	}
	if n := latestAsked(); n != 2 {
		t.Fatalf("AC7: after a failed check the next command asked again (%d asks), want it cached", n)
	}
}
