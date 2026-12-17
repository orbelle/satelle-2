package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/release"
)

func TestAC4SelfTestChecksTheEmbeddedHelpAndPacks(t *testing.T) {
	var out bytes.Buffer
	if err := runSelfTest(&out); err != nil || !strings.HasPrefix(out.String(), "self-test: passed (") {
		t.Fatalf("AC4: %q %v", out.String(), err)
	}
	if err := versionCommand([]string{"--bogus"}, globals{}); err == nil || !strings.Contains(err.Error(), "--self-test") {
		t.Fatalf("AC4: an unknown version flag: %v", err)
	}
}

func TestAC3UpdateTakesOneMode(t *testing.T) {
	for _, args := range [][]string{{"--check", "--rollback"}, {"--to", "2.1.3", "--check"}, {"extra"}, {"--nope"}} {
		if err := updateCommand(args, globals{}); err == nil || err.Error() != updateUsage {
			t.Errorf("AC3: update %v: %v", args, err)
		}
	}
}

func TestAC7NoNoticeForABuildFromSource(t *testing.T) {
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if got := updateNotice(true); got != "" {
		t.Fatalf("AC7: a dev build printed %q", got)
	}
}
