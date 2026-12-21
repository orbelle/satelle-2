package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const RuleOutsideScratch = "outside-scratch"

const scratchPrefix = "orchestrator-"

func ScratchName(session string) string {
	return scratchPrefix + unsafeName.ReplaceAllString(session, "_")
}

func ScratchDir(runtimeDir, session string) string {
	return filepath.Join(runtimeDir, SessionsDir, ScratchName(session))
}

func ParseScratchName(name string) (string, bool) {
	session, ok := strings.CutPrefix(name, scratchPrefix)
	return session, ok && session != "" && !strings.ContainsAny(session, "./")
}

func ScratchEnded(runtimeDir, name string, now time.Time) bool {
	id, ok := ParseScratchName(name)
	if !ok {
		return false
	}
	b, err := os.ReadFile(filepath.Join(runtimeDir, "hook", "sessions", id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		info, err := os.Stat(filepath.Join(runtimeDir, SessionsDir, name))
		return err == nil && now.Sub(info.ModTime()) > gapAfter
	}
	var s session
	if err != nil || json.Unmarshal(b, &s) != nil {
		return false
	}
	if s.Recorded {
		return true
	}
	last, err := time.Parse(time.RFC3339, s.LastEvent)
	return err == nil && now.Sub(last) > gapAfter
}

func (h *handler) orchestrating() bool {
	if h.Launch.Item != "" || h.Item != "" || h.Member != "" {
		return false
	}
	if h.Orchestrator.Active() {
		return true
	}
	if h.Getenv == nil || h.Getenv(HerdrTerminalEnv) == "" {
		return false
	}
	state, err := h.f.Snapshot()
	if err != nil {
		return false
	}
	_, ok := h.herdr(h.policy(), state)
	return ok
}

func (h *handler) scratch() string {
	if !h.scratchDone {
		h.scratchDone = true
		if h.in.SessionID != "" && h.orchestrating() {
			h.scratchDir = ScratchDir(h.runtime(), h.in.SessionID)
		}
	}
	return h.scratchDir
}

func (h *handler) makeScratch() (string, error) {
	dir := h.scratch()
	if dir == "" {
		return "", nil
	}
	return dir, os.MkdirAll(dir, 0o700)
}

func ScratchLine(dir string) string {
	return fmt.Sprintf("This session's scratch directory is %s: working files and scripts go there. It is the only place under .satelle/runtime this session writes (rule %s, in every mode), no other session reads it, and it is removed, with every process started from a script in it, once the session ends.", dir, RuleOutsideScratch)
}

func OutsideScratch(runtimeDir, scratch, target string) *Refusal {
	if scratch == "" || target == "" {
		return nil
	}
	runtimeDir, scratch, target = resolveExisting(runtimeDir), resolveExisting(scratch), resolveExisting(target)
	if !inside(runtimeDir, target) || inside(scratch, target) {
		return nil
	}
	return &Refusal{RuleOutsideScratch,
		"An orchestrator session writes under .satelle/runtime only in its own scratch directory; the rest of the runtime is the kernel's, and what is written there becomes context for other sessions or alters what the kernel injects.",
		target, fmt.Sprintf("write working files and scripts in the scratch directory %s; change the factory's state through satelle commands.", scratch)}
}

func OtherSession(runtimeDir, scratch, target string) *Refusal {
	if scratch == "" || target == "" {
		return nil
	}
	runtimeDir, scratch, target = resolveExisting(runtimeDir), resolveExisting(scratch), resolveExisting(target)
	sessions := filepath.Join(runtimeDir, SessionsDir)
	instead := fmt.Sprintf("read your own scratch directory %s, or ask Satelle (satelle show, satelle context) for what the kernel holds.", scratch)
	switch {
	case inside(sessions, target) && !inside(scratch, target):
		return &Refusal{RuleOutsideSession,
			"A session reads only its own directory under .satelle/runtime/sessions; other sessions' context, logs and scratch files are not its context.",
			target, instead}
	case inside(runtimeDir, target) && inside(target, sessions):
		return &Refusal{RuleOutsideSession,
			fmt.Sprintf("A search rooted at %s reaches into %s, where a session reads only its own directory; other sessions' context, logs and scratch files are not its context.", target, sessions),
			target, instead + " Search a directory that does not hold .satelle/runtime/sessions."}
	}
	return nil
}

func (h *handler) outsideScratch(target string) ([]byte, bool, error) {
	if target == "" {
		return nil, false, nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(h.in.Cwd, target)
	}
	scratch := h.scratch()
	if scratch == "" {
		return nil, false, nil
	}
	if inside(resolveExisting(scratch), resolveExisting(target)) {
		return nil, true, nil
	}
	r := OutsideScratch(h.runtime(), scratch, target)
	if r == nil {
		return nil, false, nil
	}
	evidence := map[string]any{
		"checks": []string{RuleOutsideScratch}, "harness": "claude", "tool": h.in.ToolName, "path": r.Path, "rule": r.Rule,
		"reason": r.Reason, "instead": r.Instead, "scratch": scratch, "mode": "every", "sees": "file path, not bytes"}
	if rev, err := h.Applied(); err == nil && rev != "" {
		evidence["policy"] = rev
	}
	if _, err := h.f.Observe(factory.OpRefused, h.in.SessionID, evidence, false); err != nil {
		fmt.Fprintf(os.Stderr, "satelle: the refusal could not be recorded: %v\n", err)
	}
	return Deny(r.Text()), true, nil
}

func (h *handler) readOtherSession() ([]byte, bool, error) {
	scratch := h.scratch()
	if scratch == "" {
		return nil, false, nil
	}
	target, err := h.readTarget()
	if err != nil || target == "" {
		return nil, true, err
	}
	r := OtherSession(h.runtime(), scratch, target)
	if r == nil {
		return nil, true, nil
	}
	pol := h.policy()
	if pol.p == nil {
		return nil, true, pol.err
	}
	subject := h.in.SessionID
	mode, escaped := h.mode(pol.p, subject)
	evidence := map[string]any{
		"checks": []string{RuleOutsideSession}, "harness": "claude", "tool": h.in.ToolName, "path": r.Path, "rule": r.Rule,
		"reason": r.Reason, "instead": r.Instead, "policy": pol.rev, "mode": string(mode), "scratch": scratch,
		"sees": "file path, not bytes"}
	if escaped {
		evidence["escaped"] = true
	}
	op := factory.OpWouldRefuse
	if mode == kernel.Enforce {
		op = factory.OpRefused
	}
	if _, err := h.f.Observe(op, subject, evidence, false); err != nil {
		return nil, true, err
	}
	if mode == kernel.Enforce {
		return Deny(fmt.Sprintf("Satelle refused this read (rule %s): %s. Why: %s Instead: %s", r.Rule, r.Path, r.Reason, r.Instead)), true, nil
	}
	return nil, true, nil
}

func (h *handler) runtimeListingPath() string {
	return strings.TrimSuffix(h.listingPath(), ".json") + ".runtime.json"
}

var runtimeKernelStores = []string{"blobs", "hook", "replica", "observations", "logs", "leases", "trains", "probes"}

func kernelSidecar(name string) bool {
	if strings.HasPrefix(name, ".satelle-") {
		return true
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal", ".lock", ".tmp", ".pid"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func kernelSession(name string) bool {
	if _, ok := ParseScratchName(name); ok {
		return true
	}
	_, _, ok := ParseSessionName(name)
	return ok
}

func RuntimeEntries(runtimeDir, scratch string) []string {
	runtimeDir = resolveExisting(runtimeDir)
	if scratch != "" {
		scratch = resolveExisting(scratch)
	}
	sessions := filepath.Join(runtimeDir, SessionsDir)
	var out []string
	filepath.WalkDir(runtimeDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == runtimeDir {
			return nil
		}
		rel, _ := filepath.Rel(runtimeDir, p)
		switch {
		case d.IsDir() && (p == scratch || slices.Contains(runtimeKernelStores, filepath.ToSlash(rel)) || filepath.Dir(p) == sessions && kernelSession(d.Name())):
			return filepath.SkipDir
		case !d.IsDir() && kernelSidecar(d.Name()):
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	return out
}

func (h *handler) recordRuntimeListing() error {
	scratch := h.scratch()
	if scratch == "" {
		return nil
	}
	data, err := json.Marshal(RuntimeEntries(h.runtime(), scratch))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(h.runtimeListingPath()), 0o700); err != nil {
		return err
	}
	return writeFile(h.runtimeListingPath(), data)
}

func (h *handler) takeRuntimeListing() ([]string, bool) {
	p := h.runtimeListingPath()
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	os.Remove(p)
	var before []string
	if json.Unmarshal(data, &before) != nil {
		return nil, false
	}
	return before, true
}

func (h *handler) runtimeTripwire(pol applied) error {
	before, ok := h.takeRuntimeListing()
	if !ok {
		return nil
	}
	scratch := h.scratch()
	if scratch == "" {
		return nil
	}
	var found []string
	for _, rel := range RuntimeEntries(h.runtime(), scratch) {
		if !slices.Contains(before, rel) {
			found = append(found, filepath.Join(h.runtime(), filepath.FromSlash(rel)))
		}
	}
	if len(found) == 0 {
		return nil
	}
	named := found
	if len(named) > tripwireCap {
		named = named[:tripwireCap]
	}
	_, err := h.f.Observe(factory.OpTripwire, h.in.SessionID, map[string]any{
		"harness": "claude", "tool": h.in.ToolName, "paths": named, "count": len(found), "truncated": len(found) > len(named),
		"rule": RuleOutsideScratch, "scratch": scratch, "attributed": "session", "policy": pol.rev, "mode": "every",
		"hook_mode": string(hookMode(pol.p)),
		"reason":    "new entries appeared under .satelle/runtime outside the orchestrator session's scratch directory during this tool call",
		"sees":      "entries under .satelle/runtime before and after the call, the kernel's stores and session directories aside"}, false)
	return err
}
