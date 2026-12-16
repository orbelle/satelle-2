package kernel

import (
	"strings"
	"testing"
	"time"
)

// AC2: the default cooldown is 30m and doubles at each consecutive
// unavailable launch up to 4h; a declared cooldown is the base.
func TestCooldownDoublesUpToFourHours(t *testing.T) {
	var u Unavailability
	for n, want := range map[int]time.Duration{1: 30 * time.Minute, 2: time.Hour, 3: 2 * time.Hour, 4: 4 * time.Hour, 5: 4 * time.Hour, 9: 4 * time.Hour} {
		if got := u.CooldownFor(n); got != want {
			t.Errorf("default cooldown for launch %d: %s, want %s", n, got, want)
		}
	}
	u.Cooldown = "10m"
	if got := u.CooldownFor(2); got != 20*time.Minute {
		t.Errorf("declared 10m, second launch: %s", got)
	}
}

// AC2: an output pattern names the cause from what it matched; no pattern,
// no cause (AC3).
func TestOutputPatternsNameTheCause(t *testing.T) {
	u := Unavailability{Output: []string{"(?i)session (has )?expired"}}
	if got := u.Match("Error: Your session has expired. Sign in again.\n"); got != CauseExpired {
		t.Fatalf("expired: %q", got)
	}
	if got := u.Match("panic: nil pointer\n"); got != "" {
		t.Fatalf("no match: %q", got)
	}
	g := Unavailability{Output: []string{"(?i)resource.?exhausted|quota|429", "(?i)rate.?limit", "(?i)unauthori[sz]ed"}}
	for out, want := range map[string]string{"RESOURCE_EXHAUSTED": CauseQuota, "you hit the rate limit": CauseRateLimit, "401 Unauthorized": CauseAuth, "HTTP 429": CauseRateLimit} {
		if got := g.Match(out); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}

// The SATELLE-WAIT first line, now every launch's convention.
func TestWaitLine(t *testing.T) {
	cause, reset, ok := WaitLine([]byte("SATELLE-WAIT quota 2026-12-17T07:00:00Z\nmore"))
	if !ok || cause != CauseQuota || reset != "2026-12-17T07:00:00Z" {
		t.Fatalf("quota: %q %q %v", cause, reset, ok)
	}
	if cause, reset, ok := WaitLine([]byte("SATELLE-WAIT expired\n")); !ok || cause != CauseExpired || reset != "" {
		t.Fatalf("expired: %q %q %v", cause, reset, ok)
	}
	for _, out := range []string{"", "hello\nSATELLE-WAIT quota", "SATELLE-WAIT later", "SATELLE-WAIT"} {
		if _, _, ok := WaitLine([]byte(out)); ok {
			t.Errorf("%q read as a wait line", out)
		}
	}
}

// AC9: an output pattern that is not a valid regular expression, or a
// cooldown that is not a duration, is an error naming the file, the agent
// and the repair.
func TestValidateRejectsBadUnavailableDeclarations(t *testing.T) {
	p := Process{}
	p.Agents = map[string]Agent{
		"gemini": {Harness: "agy", Family: "google", Launch: []string{"agy"}, Unavailable: Unavailability{Output: []string{"(?i)session (has expired"}, Cooldown: "half an hour"}},
		"claude": {Harness: "claude", Family: "anthropic", Launch: []string{"claude"}, Unavailable: Unavailability{Output: []string{"(?i)usage limit"}, Cooldown: "30m"}},
	}
	got := p.diagnoseUnavailable()
	if len(got) != 2 {
		t.Fatalf("diagnostics: %+v", got)
	}
	for i, want := range []struct{ loc, msg, fix string }{
		{"agents.gemini.unavailable.output[0]", "not a valid regular expression", "fix the pattern"},
		{"agents.gemini.unavailable.cooldown", "not a positive duration", "use a duration"},
	} {
		d := got[i]
		if d.Severity != SeverityError || d.File != ".satelle/agents.toml" || d.Location != want.loc || !strings.Contains(d.Message, `agent "gemini"`) ||
			!strings.Contains(d.Message, want.msg) || !strings.Contains(d.Suggestion, want.fix) {
			t.Errorf("diagnostic %d: %+v", i, d)
		}
	}
	found := 0
	for _, d := range p.Diagnose(nil) {
		if strings.HasPrefix(d.Location, "agents.gemini.unavailable") {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("Diagnose reports %d unavailable errors", found)
	}
}
