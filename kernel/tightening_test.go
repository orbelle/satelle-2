package kernel

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func currentRelease(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../.version")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^satelle-hub\.version:\s*(\S+)`).FindSubmatch(data)
	if m == nil {
		t.Fatal("no satelle-hub.version in .version")
	}
	return string(m[1])
}

func TestAC2EveryTighteningIsAnAdvisoryBeforeTheReleaseItBecomesAnError(t *testing.T) {
	release := currentRelease(t)
	seen := map[string]bool{}
	for _, tg := range Tightenings {
		if seen[tg.Code] {
			t.Fatalf("tightening %s is listed twice", tg.Code)
		}
		seen[tg.Code] = true
		if err := tg.Check(release); err != nil {
			t.Fatal(err)
		}
		d := tg.diagnostic("f.toml", "loc", "message", "consequence", "suggestion")
		if d.Severity != SeverityWarning || d.Code() != tg.Code || d.ErrorIn != tg.ErrorIn ||
			!strings.Contains(d.String(), "an error from release "+tg.ErrorIn) {
			t.Fatalf("tightening %s reports %+v", tg.Code, d)
		}
	}
}

func TestAC2TighteningCheckRefusesAPassedOrInvertedRelease(t *testing.T) {
	tg := Tightening{Code: "x", Introduced: "2.3.0", ErrorIn: "2.4.0"}
	if err := tg.Check("2.3.1"); err != nil {
		t.Fatal(err)
	}
	if err := tg.Check("2.4.0-dev"); err == nil || !strings.Contains(err.Error(), "make its rule an error") {
		t.Fatalf("a release at the error release: %v", err)
	}
	if err := (Tightening{Code: "x", Introduced: "2.4.0", ErrorIn: "2.4.0"}).Check("2.2.0"); err == nil {
		t.Fatal("an error release that is not after the introducing one was accepted")
	}
	if err := (Tightening{Code: "x", Introduced: "2.3", ErrorIn: "2.4.0"}).Check("2.2.0"); err == nil {
		t.Fatal("a malformed release was accepted")
	}
}
