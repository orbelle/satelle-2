package hook

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func OwnedRefusalText(c kernel.OwnedCall, member string) string {
	return fmt.Sprintf("Satelle refused this command (rule %s): %s. Why: %s. Instead: %s.", kernel.OwnedProgramRule, c.Program, c.Reason(member), c.Instead())
}

func (h *handler) sessionMember() string {
	if h.b.Item == nil {
		return ""
	}
	return cmp.Or(h.b.Item.Member, "self")
}

func (h *handler) guardOwned() ([]byte, bool, error) {
	var ti toolInput
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil {
		return nil, false, nil
	}
	command := firstNonEmpty(ti.Command, ti.Code)
	if command == "" {
		return nil, false, nil
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, false, nil
	}
	member := h.sessionMember()
	call, ok := pol.p.OwnedCommand(command, member)
	if !ok {
		return nil, false, nil
	}
	subject := h.in.SessionID
	switch {
	case h.b.Item != nil:
		subject = h.b.Item.ID
	case h.b.Leased != "":
		subject = h.b.Leased
	}
	mode, escaped := h.mode(pol.p, subject)
	evidence := map[string]any{
		"checks": []string{kernel.OwnedProgramRule}, "harness": "claude", "tool": h.in.ToolName, "command": command,
		"rule": kernel.OwnedProgramRule, "program": call.Program, "owner": call.Owner, "member": member,
		"reason": call.Reason(member), "instead": call.Instead(), "policy": pol.rev, "mode": string(mode)}
	if escaped {
		evidence["escaped"] = true
	}
	if h.b.Item != nil {
		evidence["epoch"] = h.b.Item.Lease.Epoch
	}
	op := factory.OpWouldRefuse
	if mode == kernel.Enforce && h.underBreakGlass(evidence) {
		mode = kernel.Observe
	}
	if mode == kernel.Enforce {
		op = factory.OpRefused
	}
	if _, err := h.f.Observe(op, subject, evidence, false); err != nil {
		return nil, false, err
	}
	if mode == kernel.Enforce {
		return Deny(OwnedRefusalText(call, member)), true, nil
	}
	return nil, false, nil
}

func (h *handler) withheldDir() string {
	if h.Getenv != nil {
		if dir := h.Getenv(SessionDirEnv); dir != "" {
			return filepath.Join(dir, "withheld")
		}
	}
	return filepath.Join(h.runtime(), "hook", "withheld", unsafeName.ReplaceAllString(h.in.SessionID, "_"))
}

func WithheldExports(w kernel.Withheld, dir string) string {
	var b strings.Builder
	if len(w.Env) > 0 {
		fmt.Fprintf(&b, "unset %s\n", strings.Join(w.Env, " "))
	}
	for _, v := range w.Config {
		fmt.Fprintf(&b, "export %s=%s\n", v, shellQuote(filepath.Join(dir, v)))
	}
	return b.String()
}

func (h *handler) exportWithheld(pol applied) error {
	if pol.p == nil {
		return nil
	}
	w := pol.p.Withheld(h.sessionMember())
	if w.Empty() {
		return nil
	}
	var path string
	if h.Getenv != nil {
		path = h.Getenv(ClaudeEnvFileEnv)
	}
	if path == "" {
		return fmt.Errorf("%s is not set, so this session keeps %s unless its launch withheld them", ClaudeEnvFileEnv, strings.Join(slices.Concat(w.Env, w.Config), ", "))
	}
	dir := h.withheldDir()
	for _, v := range w.Config {
		if err := os.MkdirAll(filepath.Join(dir, v), 0o700); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(WithheldExports(w, dir))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
