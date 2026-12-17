package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

// Events registered for Claude Code on a blank install. SessionEnd is
// registered because a session's end state (SPEC 4.1 session.seen) is known
// only there; Stop fires at the end of every turn. PostToolUse is the
// after-action point (tripwire and interactive renewal, SPEC 9.4): it does
// nothing without an applied policy, so it is registered only with one
// (AppliedEvents).
var Events = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "Stop", "SessionEnd"}

// AppliedEvents are the events registered under an applied policy.
var AppliedEvents = append(slices.Clone(Events), "PostToolUse")

// handlers is the hooks block registering the shim for each event.
func handlers(events []string) map[string]any {
	return handlersWith(events, Shim)
}

func handlersWith(events []string, command func(string) string) map[string]any {
	out := map[string]any{}
	for _, ev := range events {
		out[ev] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command(ev), "timeout": 10}}}}
	}
	return out
}

// ReviewSettings goes directly to Claude's --settings. Unlike installed
// shims these hooks never consult the checkout, environment or PATH to
// select Satelle, or write a gap log in the read-only review tree.
func ReviewSettings(p *policy.Policy, origin string) (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(bin) {
		return "", errors.New("review hooks require an absolute Satelle binary")
	}
	rules, err := Generate(p, origin)
	if err != nil {
		return "", err
	}
	head := `d=; bin='` + strings.ReplaceAll(bin, "'", `'\''`) + `'; `
	hooks := handlersWith(AppliedEvents, func(event string) string { return shim(event, head) })
	data, err := json.Marshal(map[string]any{"autoMode": rules.AutoMode, "hooks": hooks})
	return string(data), err
}

// launchSettingsBytes is the content of the launch settings file for rules
// (what LaunchSettings writes and doctor expects).
func launchSettingsBytes(rules Rules, host SandboxRules) ([]byte, error) {
	return marshal(map[string]any{
		"autoMode":    rules.AutoMode,
		"hooks":       handlers(AppliedEvents),
		"permissions": map[string]any{"deny": toAny(slices.Concat(rules.Deny, host.readDeny()))},
		"sandbox":     host.block(),
		"env":         launchEnv(),
	})
}

func hostSandbox(root string, p *policy.Policy) (SandboxRules, error) {
	b, err := LoadBoundary(root, filepath.Join(root, ".satelle", "runtime"))
	if err != nil {
		return SandboxRules{}, err
	}
	hub, err := policy.LoadHubSettings(root)
	if err != nil {
		return SandboxRules{}, err
	}
	return withBuildCaches(HostSandbox(b, hub), p), nil
}

// LaunchSettings writes the inline --settings file of the applied revision
// (runtime/harness/<rev>/claude-settings.json under root's .satelle): the
// autoMode block and the hooks of every applied event. satelle open passes
// it to the harness it launches, so a story branch whose tracked
// .claude/settings.json lacks the hooks (or predates them) is still wired;
// Claude Code runs an identical handler once when both register it.
func LaunchSettings(root string, p *policy.Policy, origin string) (string, error) {
	rules, err := Generate(p, origin)
	if err != nil {
		return "", fmt.Errorf("auto-mode generation failed: %w", err)
	}
	dir := filepath.Join(root, ".satelle", "runtime", "harness", rules.Revision)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	host, err := hostSandbox(root, p)
	if err != nil {
		return "", fmt.Errorf("factory boundary: %w", err)
	}
	ensureBuildCaches(p)
	b, err := launchSettingsBytes(rules, host)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "claude-settings.json")
	return path, writeFile(path, b)
}

// marker identifies a handler as Satelle's. Ownership is decided by the
// manifest, never by this text alone (SPEC 9.1: never replace a registration
// Satelle did not write).
const marker = " hook claude "

// markerV2 is the same for the shim's own entry command.
const markerV2 = " hook-v2 claude "

// Shim is the command a settings file runs for one event. Every path ends in
// exit 0 (SPEC 9.3: Claude Code refuses only by permissionDecision deny, never
// by exit 2, and a failing hook must not block). The binary is the machine-local
// pin (runtime/hook-binary), else $SATELLE_BIN, else satelle on PATH. One process
// both identifies and runs the hook: "hook-v2 claude EVENT" is a top-level
// command only Satelle 2 has (Satelle 1.x exits nonzero on an unknown command),
// so a 1.x binary is never asked to run a hook. Its output goes to a file, not
// a pipe the shim waits on, so no descendant that outlives it can hold the shim
// past the budget (its stderr is discarded for the same reason). The output is
// forwarded only when it exits 0; otherwise it is discarded and a line is appended to
// runtime/hook-gaps.log (recorded as hook.gap by the next satelle hook run).
// With the timeout utility the run is bounded inside the harness's 10 seconds
// ("timeout -k 1 8"); without it the run is unbounded.
func Shim(event string) string {
	const head = `d="$CLAUDE_PROJECT_DIR/.satelle/runtime"; bin=; [ -r "$d/hook-binary" ] && read -r bin < "$d/hook-binary"; [ -z "$bin" ] && bin="$SATELLE_BIN"; bin="${bin:-satelle}"; `
	return shim(event, head)
}

func shim(event, head string) string {
	gap := `gap() { [ -d "$d" ] && printf '%s\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "` + event + `: $1" >> "$d/hook-gaps.log"; return 0; }; `
	find := `p=$(command -v "$bin" 2>/dev/null) || { gap "satelle binary not found"; exit 0; }; `
	run := `t="${TMPDIR:-/tmp}/satelle-hook.$$"; if command -v timeout >/dev/null 2>&1; then timeout -k 1 8 "$p" hook-v2 claude ` + event + ` >"$t" 2>/dev/null; else "$p" hook-v2 claude ` + event + ` >"$t" 2>/dev/null; fi; rc=$?; ` +
		`if [ "$rc" -eq 0 ]; then while IFS= read -r l || [ -n "$l" ]; do printf '%s\n' "$l"; done < "$t"; else gap "$p hook-v2 failed (exit $rc), so it is not Satelle 2 or the hook did not finish; its output was discarded; run satelle install --harness claude --binary PATH_OF_SATELLE_2"; fi; rm -f "$t"; exit 0`
	return head + gap + find + run
}

// Manifest records exactly what Install wrote (appendix A.9), so uninstall
// removes by exact match only.
type Manifest struct {
	Harness string `json:"harness"`
	// Policy is the digest of the rules generated from the policy
	// (Rules.Digest), empty for a blank install. It is not the revision: the
	// manifest is committed with the policy it was generated from, and a
	// commit cannot name itself.
	Policy  string           `json:"policy"`
	Hooks   []ManifestHook   `json:"hooks"`
	Allow   []Entry          `json:"allow"`
	Deny    []string         `json:"deny"`
	Sandbox *ManifestSandbox `json:"sandbox,omitempty"`
	Entries int              `json:"entries"`
	Bytes   int              `json:"bytes"`
	Created bool             `json:"created"`
}

type ManifestHook struct {
	Event   string `json:"event"`
	Command string `json:"command"`
}

// InstallOptions describes one repository. Policy is nil for a blank install
// (no applied revision): then only hooks are registered, no permissions.
type InstallOptions struct {
	Root   string // the repository's top level
	Home   string // the user's home directory; never written to
	Policy *policy.Policy
	Origin string
}

type InstallResult struct {
	Settings string
	Manifest string
	// AutoSettings is the inline --settings file carrying the autoMode block
	// and the applied hooks (LaunchSettings), empty on a blank install.
	AutoSettings string
	Orchestrator string
	Skipped      []string // generated rules already present by hand (never deleted)
}

func manifestPath(root string) string {
	return filepath.Join(root, ".satelle", "harness", "claude.manifest")
}
func settingsPath(root string) string { return filepath.Join(root, ".claude", "settings.json") }

// checkRoot enforces that everything written stays inside the repository and
// out of the user's home configuration.
func checkRoot(o InstallOptions) error {
	if o.Root == "" || !filepath.IsAbs(o.Root) {
		return errors.New("repository root must be an absolute path")
	}
	phys, err := filepath.EvalSymlinks(o.Root)
	if err != nil || phys != filepath.Clean(o.Root) {
		return fmt.Errorf("repository root %s must be a real directory, not a link", o.Root)
	}
	if o.Home != "" {
		if home, err := filepath.EvalSymlinks(o.Home); err == nil {
			o.Home = home
		}
		if phys == o.Home {
			return fmt.Errorf("refusing to write %s: the repository root is the home directory, so its .claude/settings.json is user-level configuration", settingsPath(phys))
		}
		for _, userCfg := range []string{".claude", ".config/claude"} {
			if inside(filepath.Join(o.Home, userCfg), phys) {
				return fmt.Errorf("refusing to write under the user's configuration %s", filepath.Join(o.Home, userCfg))
			}
		}
	}
	if info, err := os.Lstat(filepath.Join(phys, ".satelle")); err != nil || !info.IsDir() {
		return errors.New("no .satelle directory in this repository; run satelle init first")
	}
	// .claude and the settings file must be real, so a link cannot redirect a write.
	for _, p := range []string{filepath.Join(phys, ".claude"), settingsPath(phys), filepath.Join(phys, ".satelle", "harness"), manifestPath(phys)} {
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write through the link %s", p)
		}
	}
	return nil
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// Install merges Satelle's registration into the repository's
// .claude/settings.json and writes the manifest. It keeps unrelated keys,
// replaces only entries the previous manifest lists, and refuses a handler of
// ours that the manifest does not own. Rules are generated from the policy
// given (Render), so call it again when the policy changes: in a process
// story's worktree, whose commit then carries the two files with the policy.
// The launch settings (runtime, never tracked) are written only for an
// applied revision.
func Install(o InstallOptions) (InstallResult, error) {
	if err := checkRoot(o); err != nil {
		return InstallResult{}, err
	}
	res := InstallResult{Settings: settingsPath(o.Root), Manifest: manifestPath(o.Root)}
	settings, err := readOptional(res.Settings)
	if err != nil {
		return res, err
	}
	manifest, err := readOptional(res.Manifest)
	if err != nil {
		return res, err
	}
	g, err := render(settings, manifest, o.Policy, res.Settings, res.Manifest, true)
	if err != nil {
		return res, err
	}
	res.Skipped = g.Skipped
	if o.Policy != nil && o.Policy.Revision != "" {
		if res.AutoSettings, err = LaunchSettings(o.Root, o.Policy, o.Origin); err != nil {
			return res, err
		}
		if res.Orchestrator, err = OrchestratorSettings(o.Root, o.Policy); err != nil {
			return res, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(res.Settings), 0o755); err != nil {
		return res, err
	}
	if err := os.MkdirAll(filepath.Dir(res.Manifest), 0o755); err != nil {
		return res, err
	}
	if err := writeFile(res.Settings, g.Settings); err != nil {
		return res, err
	}
	return res, writeFile(res.Manifest, g.Manifest)
}

// SettingsFile and ManifestFile are the files Install generates, relative to
// the repository root (slash-separated, as Git names them).
const (
	SettingsFile = ".claude/settings.json"
	ManifestFile = ".satelle/harness/claude.manifest"
)

// Generated is the content Install writes to the two generated files.
type Generated struct {
	Settings []byte
	Manifest []byte
	Skipped  []string // generated rules already present by hand (never deleted)
}

// Render computes, reading and writing no file, what Install writes given the
// current content of the settings file and the manifest (nil: absent) and the
// policy (nil: a blank install). The result depends only on these, never on
// the commit holding them, so it is a fixed point: rendering its own output
// again gives the same bytes. That is what lets a process story commit the
// files with the policy they were generated from, and validate and policy
// apply check them (Drift).
func Render(settings, manifest []byte, p *policy.Policy) (Generated, error) {
	return render(settings, manifest, p, SettingsFile, ManifestFile, true)
}

func render(settings, manifest []byte, p *policy.Policy, settingsName, manifestName string, contain bool) (Generated, error) {
	var g Generated
	cfg, err := parseSettings(settings, settingsName)
	if err != nil {
		return g, err
	}
	old, err := parseManifest(manifest, manifestName)
	if err != nil {
		return g, err
	}
	if old != nil {
		removeEntries(cfg, *old)
	}
	if conflict := ownedElsewhere(cfg); conflict != "" {
		return g, fmt.Errorf("%s already registers %q, which Satelle did not write; remove it or run satelle uninstall first", settingsName, conflict)
	}
	m := Manifest{Harness: "claude", Created: settings == nil || old != nil && old.Created}
	hooks := object(cfg, "hooks")
	events := Events
	if p != nil {
		events = AppliedEvents
	}
	for _, ev := range events {
		cmd := Shim(ev)
		handler := map[string]any{"type": "command", "command": cmd, "timeout": 10}
		hooks[ev] = append(array(hooks[ev]), map[string]any{"hooks": []any{handler}})
		m.Hooks = append(m.Hooks, ManifestHook{Event: ev, Command: cmd})
	}
	if p != nil {
		rules, err := Generate(p, PolicyOrigin(p))
		if err != nil {
			return g, fmt.Errorf("auto-mode generation failed: %w", err)
		}
		m.Policy = rules.Digest()
		perms := object(cfg, "permissions")
		have := func(key, rule string) bool { return slices.Contains(strs(perms[key]), rule) }
		for _, e := range rules.Allow {
			if have("allow", e.Rule) {
				g.Skipped = append(g.Skipped, e.Rule)
				continue
			}
			perms["allow"] = append(array(perms["allow"]), e.Rule)
			m.Allow = append(m.Allow, e)
		}
		deny := slices.Clone(rules.Deny)
		if contain {
			deny = append(deny, committedReadDeny...)
		}
		for _, d := range deny {
			if have("deny", d) {
				g.Skipped = append(g.Skipped, d)
				continue
			}
			perms["deny"] = append(array(perms["deny"]), d)
			m.Deny = append(m.Deny, d)
		}
		if contain {
			sb, skipped, err := mergeSandbox(cfg, CommittedSandbox(), settingsName)
			if err != nil {
				return g, err
			}
			m.Sandbox = sb
			g.Skipped = append(g.Skipped, skipped...)
		}
	}
	m.Entries = len(m.Hooks) + len(m.Allow) + len(m.Deny)
	for _, h := range m.Hooks {
		m.Bytes += len(h.Command)
	}
	for _, e := range m.Allow {
		m.Bytes += len(e.Rule)
	}
	for _, d := range m.Deny {
		m.Bytes += len(d)
	}
	if g.Settings, err = marshal(cfg); err != nil {
		return g, err
	}
	g.Manifest, err = marshal(m)
	return g, err
}

// Drift names the generated files (SettingsFile, ManifestFile) whose content
// differs from what Render makes of it under p: the files a process story
// must regenerate (satelle install --harness claude in its worktree) and
// commit with the policy. checked is false when there is nothing to hold to
// the policy: no manifest, or a blank install's (no policy has been generated
// into it yet; the first apply generates it and the owner commits it).
func Drift(settings, manifest []byte, p *policy.Policy) (drift []string, checked bool, err error) {
	m, err := parseManifest(manifest, ManifestFile)
	if err != nil {
		return []string{ManifestFile}, true, err
	}
	if m == nil || m.Policy == "" {
		return nil, false, nil
	}
	drift, err = driftFrom(settings, manifest, p, true)
	if (err != nil || len(drift) > 0) && m.Sandbox == nil {
		if before, berr := driftFrom(settings, manifest, p, false); berr == nil && len(before) == 0 {
			return nil, true, nil
		}
	}
	if err != nil {
		return nil, true, err
	}
	return drift, true, nil
}

func driftFrom(settings, manifest []byte, p *policy.Policy, contain bool) ([]string, error) {
	g, err := render(settings, manifest, p, SettingsFile, ManifestFile, contain)
	if err != nil {
		return nil, err
	}
	var drift []string
	if !bytes.Equal(g.Settings, settings) {
		drift = append(drift, SettingsFile)
	}
	if !bytes.Equal(g.Manifest, manifest) {
		drift = append(drift, ManifestFile)
	}
	return drift, nil
}

func Uninstall(o InstallOptions) error {
	_, err := UninstallReport(o)
	return err
}

func UninstallReport(o InstallOptions) ([]string, error) {
	if err := checkRoot(o); err != nil {
		return nil, err
	}
	m, err := readManifest(o.Root)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("no Satelle claude registration to remove (no .satelle/harness/claude.manifest)")
	}
	removed := []string{fmt.Sprintf("%d hooks, %d allow and %d deny rules from %s", len(m.Hooks), len(m.Allow), len(m.Deny), SettingsFile)}
	cfg, existed, err := readSettings(settingsPath(o.Root))
	if err != nil {
		return nil, err
	}
	if existed {
		removeEntries(cfg, *m)
		if len(cfg) == 0 && m.Created {
			if err := os.Remove(settingsPath(o.Root)); err != nil {
				return nil, err
			}
			removed = append(removed, SettingsFile+" (Satelle created it and it is now empty)")
		} else {
			out, err := marshal(cfg)
			if err != nil {
				return nil, err
			}
			if err := writeFile(settingsPath(o.Root), out); err != nil {
				return nil, err
			}
		}
	}
	if err := os.Remove(manifestPath(o.Root)); err != nil {
		return nil, err
	}
	return append(removed, ManifestFile), nil
}

// Installed reports whether Satelle's claude registration is installed in
// the repository at root (its manifest exists).
func Installed(root string) (bool, error) {
	m, err := readManifest(root)
	return m != nil, err
}

func readManifest(root string) (*Manifest, error) {
	b, err := readOptional(manifestPath(root))
	if err != nil {
		return nil, err
	}
	return parseManifest(b, manifestPath(root))
}

// readOptional reads a file, nil when it does not exist.
func readOptional(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func parseManifest(b []byte, name string) (*Manifest, error) {
	if b == nil {
		return nil, nil
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &m, nil
}

func readSettings(path string) (map[string]any, bool, error) {
	b, err := readOptional(path)
	if err != nil {
		return nil, false, err
	}
	cfg, err := parseSettings(b, path)
	return cfg, b != nil, err
}

func parseSettings(b []byte, name string) (map[string]any, error) {
	cfg := map[string]any{}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("%s is not a JSON object: %w; fix it by hand, Satelle will not overwrite it", name, err)
		}
	}
	for _, k := range []string{"hooks", "permissions", "sandbox"} {
		if v, ok := cfg[k]; ok {
			if _, ok := v.(map[string]any); !ok {
				return nil, fmt.Errorf("%s: %q is not an object; refusing to rewrite it", name, k)
			}
		}
	}
	return cfg, nil
}

func marshal(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return append(b, '\n'), err
}

func writeFile(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".satelle-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func object(parent map[string]any, key string) map[string]any {
	if m, ok := parent[key].(map[string]any); ok {
		return m
	}
	m := map[string]any{}
	parent[key] = m
	return m
}

func array(v any) []any {
	a, _ := v.([]any)
	return a
}

func strs(v any) []string {
	var out []string
	for _, x := range array(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// removeEntries deletes the manifest's entries by exact match and prunes the
// containers that become empty.
func removeEntries(cfg map[string]any, m Manifest) {
	removeSandbox(cfg, m.Sandbox)
	if hooks, ok := cfg["hooks"].(map[string]any); ok {
		for _, h := range m.Hooks {
			var groups []any
			for _, g := range array(hooks[h.Event]) {
				gm, _ := g.(map[string]any)
				var keep []any
				for _, x := range array(gm["hooks"]) {
					if xm, _ := x.(map[string]any); xm == nil || xm["command"] != h.Command {
						keep = append(keep, x)
					}
				}
				if len(keep) > 0 {
					gm["hooks"] = keep
					groups = append(groups, gm)
				} else if gm == nil {
					groups = append(groups, g)
				}
			}
			if len(groups) == 0 {
				delete(hooks, h.Event)
			} else {
				hooks[h.Event] = groups
			}
		}
		if len(hooks) == 0 {
			delete(cfg, "hooks")
		}
	}
	if perms, ok := cfg["permissions"].(map[string]any); ok {
		drop := func(key string, rules []string) {
			var keep []any
			for _, r := range array(perms[key]) {
				if s, _ := r.(string); !slices.Contains(rules, s) {
					keep = append(keep, r)
				}
			}
			if len(keep) == 0 {
				delete(perms, key)
			} else {
				perms[key] = keep
			}
		}
		var allow []string
		for _, e := range m.Allow {
			allow = append(allow, e.Rule)
		}
		drop("allow", allow)
		drop("deny", m.Deny)
		if len(perms) == 0 {
			delete(cfg, "permissions")
		}
	}
}

// ownedElsewhere returns a handler command that looks like ours but is in no
// manifest (removeEntries has already taken the manifest's out).
func ownedElsewhere(cfg map[string]any) string {
	hooks, _ := cfg["hooks"].(map[string]any)
	for _, ev := range AppliedEvents {
		for _, g := range array(hooks[ev]) {
			gm, _ := g.(map[string]any)
			for _, x := range array(gm["hooks"]) {
				xm, _ := x.(map[string]any)
				if c, _ := xm["command"].(string); strings.Contains(c, marker) || strings.Contains(c, markerV2) {
					return c
				}
			}
		}
	}
	return ""
}
