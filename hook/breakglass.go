package hook

import (
	"errors"
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

const RulePolicyUnreadable = "policy-unreadable"

func (h *handler) subject() string {
	switch {
	case h.b.Item != nil:
		return h.b.Item.ID
	case h.b.Leased != "":
		return h.b.Leased
	}
	return h.in.SessionID
}

func (h *handler) breakGlass() *factory.BreakGlass {
	state, err := h.f.Snapshot()
	if err != nil {
		return nil
	}
	return state.BreakGlassAt(h.Now())
}

func (h *handler) underBreakGlass(evidence map[string]any) bool {
	b := h.breakGlass()
	if b == nil {
		return false
	}
	evidence["mode"], evidence["breakglass"], evidence["breakglass_person"] = "breakglass", b.ID, b.Person
	return true
}

func declaredMode(control, rev, harness string) kernel.Mode {
	b, err := policy.Show(control, rev, "satelle.toml")
	if err != nil {
		return ""
	}
	var cfg struct {
		Mode  string `toml:"mode"`
		Hooks map[string]struct {
			Mode string `toml:"mode"`
		} `toml:"hooks"`
	}
	if toml.Unmarshal(b, &cfg) != nil {
		return ""
	}
	return kernel.EffectiveMode(kernel.Mode(cfg.Mode), kernel.Mode(cfg.Hooks[harness].Mode))
}

func (h *handler) enforcedAt(rev string) bool {
	if m := declaredMode(h.control(), rev, h.Harness); m != "" {
		return m == kernel.Enforce
	}
	state, err := h.f.Snapshot()
	return err == nil && state.Policy != nil && state.Policy.Revision == rev && kernel.EffectiveMode(kernel.Mode(state.Policy.Mode), state.Policy.Hooks[h.Harness].Mode) == kernel.Enforce
}

func PolicyUnreadableText(rev string, cause error) string {
	return fmt.Sprintf("Satelle refused this call (rule %s): the hook cannot load the applied policy %s: %s. Why: the factory runs in enforce mode, so a hook that cannot read its policy fails closed. Instead: a person installs a satelle that reads the applied policy (satelle update, then satelle install), or opens a break-glass with satelle breakglass open --why REASON --for DURATION.", RulePolicyUnreadable, short(rev), oneLine(cause))
}

func (h *handler) failClosed() ([]byte, bool, error) {
	if !shellTools[h.in.ToolName] && !fileWriteTools[h.in.ToolName] {
		return nil, false, nil
	}
	pol := h.policy()
	var unreadable *PolicyUnreadable
	if !errors.As(pol.err, &unreadable) || !h.enforcedAt(unreadable.Revision) {
		return nil, false, nil
	}
	evidence := map[string]any{
		"checks": []string{RulePolicyUnreadable}, "harness": h.Harness, "tool": h.in.ToolName, "rule": RulePolicyUnreadable,
		"reason": "the hook cannot load the applied policy: " + oneLine(unreadable.Err), "policy": unreadable.Revision, "mode": string(kernel.Enforce)}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	if h.underBreakGlass(evidence) {
		_, err := h.f.Observe(factory.OpWouldRefuse, h.subject(), evidence, false)
		return nil, true, err
	}
	if _, err := h.f.Observe(factory.OpRefused, h.subject(), evidence, false); err != nil {
		fmt.Fprintf(os.Stderr, "satelle: the refusal could not be recorded: %v\n", err)
	}
	return Deny(PolicyUnreadableText(unreadable.Revision, unreadable.Err)), true, nil
}
