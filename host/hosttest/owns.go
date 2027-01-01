package hosttest

import (
	"encoding/json"
	"testing"
)

const PressOwns = "[[owns]]\nrepositories = [\"child\"]\ncommands = [\"press\", \"tools/plates.sh go\"]\nreads = [\"press show\"]\n"

func RefusalIn(t *testing.T, out string) string {
	t.Helper()
	if out == "" {
		return ""
	}
	var said struct {
		HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
		Decision, Reason   string
	}
	Must(t, json.Unmarshal([]byte(out), &said))
	if said.Decision == "deny" && said.Reason != "" {
		return said.Reason
	}
	if s := said.HookSpecificOutput; s.HookEventName != "PreToolUse" || s.PermissionDecision != "deny" || s.PermissionDecisionReason == "" {
		t.Fatalf("this refuses nothing: %s", out)
	}
	return said.HookSpecificOutput.PermissionDecisionReason
}
