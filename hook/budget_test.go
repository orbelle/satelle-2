package hook

import (
	"regexp"
	"strconv"
	"testing"
	"time"
)

// Residual C: every hub call a hook run makes is bounded by HubBudget, which
// ends before the shim's own timeout kills the hook, with time left for the
// rest of the hook.
func TestAHooksHubCallsEndBeforeItsHarnessTimeout(t *testing.T) {
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SessionEnd"} {
		m := regexp.MustCompile(`timeout -k (\d+) (\d+) `).FindStringSubmatch(Shim(event))
		if m == nil {
			t.Fatalf("%s: the shim names no timeout: %s", event, Shim(event))
		}
		limit, _ := strconv.Atoi(m[2])
		if HubBudget > time.Duration(limit)*time.Second-time.Second {
			t.Fatalf("%s: the hook's hub budget %s leaves under 1s of its %ds timeout", event, HubBudget, limit)
		}
	}
	r := newRepo(t)
	before := time.Now()
	f, err := openLedger(r.env, "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if f.Deadline.IsZero() || f.Deadline.Before(before) || f.Deadline.After(time.Now().Add(HubBudget)) {
		t.Fatalf("the hook's ledger ends its hub calls at %v, want within %s of its start", f.Deadline, HubBudget)
	}
	if f.Timeout > HubBudget {
		t.Fatalf("one hub try of a hook waits %s, past its budget", f.Timeout)
	}
}
