package hook

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const RuleOutsideSession = "outside-session"

const SessionDirEnv = "SATELLE_SESSION_DIR"

const (
	SessionsDir        = "sessions"
	SessionContextFile = "context.md"
	SessionLogFile     = "session.log"
)

func SessionName(item string, epoch uint64) string { return fmt.Sprintf("%s-%d", item, epoch) }

func SessionDir(runtimeDir, item string, epoch uint64) string {
	return filepath.Join(runtimeDir, SessionsDir, SessionName(item, epoch))
}

func ParseSessionName(name string) (string, uint64, bool) {
	i := strings.LastIndexByte(name, '-')
	if i <= 0 {
		return "", 0, false
	}
	epoch, err := strconv.ParseUint(name[i+1:], 10, 64)
	if err != nil || epoch == 0 {
		return "", 0, false
	}
	return name[:i], epoch, true
}

var readTools = map[string]bool{"Read": true, "Grep": true, "Glob": true, "NotebookRead": true, "LS": true}

var searchTools = map[string]bool{"Grep": true, "Glob": true, "LS": true}

func (h *handler) readTarget() (string, error) {
	var ti struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Path         string `json:"path"`
		Pattern      string `json:"pattern"`
	}
	if err := json.Unmarshal(h.in.ToolInput, &ti); err != nil {
		return "", err
	}
	if !searchTools[h.in.ToolName] {
		return absUnder(h.in.Cwd, firstNonEmpty(ti.FilePath, ti.NotebookPath, ti.Path)), nil
	}
	root := absUnder(h.in.Cwd, ti.Path)
	if h.in.ToolName == "Glob" {
		root = absUnder(root, globRoot(ti.Pattern))
	}
	return root, nil
}

func absUnder(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return firstNonEmpty(p, dir)
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, p)
}

func globRoot(pattern string) string {
	parts := strings.Split(filepath.ToSlash(pattern), "/")
	fixed := []string{}
	for _, p := range parts {
		if strings.ContainsAny(p, "*?[{\\") {
			break
		}
		fixed = append(fixed, p)
	}
	if len(fixed) == 0 {
		return ""
	}
	root := strings.Join(fixed, "/")
	if root == "" {
		root = "/"
	}
	return filepath.FromSlash(root)
}

func OutsideSession(runtimeDir, item string, epoch uint64, target string) *Refusal {
	if item == "" || epoch == 0 || target == "" {
		return nil
	}
	runtimeDir = resolveExisting(runtimeDir)
	target = resolveExisting(target)
	own := resolveExisting(SessionDir(runtimeDir, item, epoch))
	instead := fmt.Sprintf("read your own session directory %s, or ask Satelle (satelle show, satelle context) for what the kernel holds.", own)
	switch {
	case inside(runtimeDir, target):
		if inside(own, target) {
			return nil
		}
		return &Refusal{RuleOutsideSession,
			"A session reads only its own session directory under .satelle/runtime; other sessions' context, logs, drafts and the factory's state are not its context.",
			target, instead}
	case inside(target, runtimeDir):
		return &Refusal{RuleOutsideSession,
			fmt.Sprintf("A search rooted at %s reaches into .satelle/runtime (%s), where a session reads only its own session directory; other sessions' context, logs, drafts and the factory's state are not its context.", target, runtimeDir),
			target, instead + " Search a directory that does not hold .satelle/runtime."}
	}
	return nil
}

func (h *handler) readOutsideSession() ([]byte, error) {
	target, err := h.readTarget()
	if err != nil || target == "" {
		return nil, err
	}
	r := OutsideSession(h.runtime(), h.Launch.Item, h.Launch.Epoch, target)
	if r == nil {
		return nil, nil
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, pol.err
	}
	subject := h.Launch.Item
	mode, escaped := h.mode(pol.p, subject)
	evidence := map[string]any{
		"checks": []string{RuleOutsideSession}, "harness": "claude", "tool": h.in.ToolName, "path": r.Path, "rule": r.Rule,
		"reason": r.Reason, "instead": r.Instead, "policy": pol.rev, "mode": string(mode), "epoch": h.Launch.Epoch,
		"sees": "file path, not bytes"}
	if escaped {
		evidence["escaped"] = true
	}
	op := factory.OpWouldRefuse
	if mode == kernel.Enforce {
		op = factory.OpRefused
	}
	if _, err := h.f.Observe(op, subject, evidence, false); err != nil {
		return nil, err
	}
	if mode == kernel.Enforce {
		return Deny(fmt.Sprintf("Satelle refused this read (rule %s): %s. Why: %s Instead: %s", r.Rule, r.Path, r.Reason, r.Instead)), nil
	}
	return nil, nil
}
