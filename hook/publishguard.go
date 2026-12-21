package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func PublishRefusalText(g kernel.PublishGuard) string {
	return fmt.Sprintf("Satelle refused this command (rule %s): %s. Why: %s. Instead: %s.", kernel.PublishGuardRule, g.Command, g.Reason(), g.Instead())
}

func (h *handler) guardPublish() ([]byte, bool) {
	var ti toolInput
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil {
		return nil, false
	}
	command := firstNonEmpty(ti.Command, ti.Code)
	if !strings.Contains(command, "workflow") && !strings.Contains(command, "update") {
		return nil, false
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, false
	}
	g, ok := pol.p.GuardedPublish(command)
	if !ok {
		return nil, false
	}
	subject := h.in.SessionID
	switch {
	case h.b.Item != nil:
		subject = h.b.Item.ID
	case h.b.Leased != "":
		subject = h.b.Leased
	}
	evidence := map[string]any{
		"checks": []string{kernel.PublishGuardRule}, "harness": "claude", "tool": h.in.ToolName, "command": g.Command,
		"rule": kernel.PublishGuardRule, "reason": g.Reason(), "instead": g.Instead(), "workflow": g.Workflow, "station": g.Station,
		"policy": pol.rev, "mode": "every"}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	if h.underBreakGlass(evidence) {
		if _, err := h.f.Observe(factory.OpWouldRefuse, subject, evidence, false); err != nil {
			fmt.Fprintf(os.Stderr, "satelle: the break-glass act could not be recorded: %v\n", err)
		}
		return nil, false
	}
	if _, err := h.f.Observe(factory.OpRefused, subject, evidence, false); err != nil {
		fmt.Fprintf(os.Stderr, "satelle: the refusal could not be recorded: %v\n", err)
	}
	return Deny(PublishRefusalText(g)), true
}
