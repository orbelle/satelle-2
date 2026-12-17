package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC3InstallConfinesShellWritesAndDeniesCredentialReads(t *testing.T) {
	r := newRepo(t)
	scratch := filepath.Join(filepath.Dir(r.root), "scratch")
	member, worktrees := r.declareMembers(scratch)
	write(t, filepath.Join(r.root, ".satelle", "hub.local.toml"), "hub = \"https://hub.example.net\"\ntoken_file = \"/secrets/hub.token\"\n")
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	o := opts(r)
	o.Policy = p
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	sb := readCfg(t, r.root)["sandbox"].(map[string]any)
	if sb["enabled"] != true || sb["allowUnsandboxedCommands"] != false {
		t.Fatalf("committed sandbox: %v", sb)
	}
	fs := sb["filesystem"].(map[string]any)
	if got := strs(fs["denyRead"]); !slices.Equal(got, committedDenyRead) || fs["allowWrite"] != nil {
		t.Fatalf("committed filesystem (portable, no host paths): %v", fs)
	}
	for _, p := range committedDenyRead {
		if !strings.HasPrefix(p, "/.satelle/runtime/") {
			t.Errorf("committed denyRead %s is not relative to the project root, so a session started in a subdirectory could read it", p)
		}
	}
	if sb["network"] != nil {
		t.Fatalf("network egress is out of scope; Satelle sets no network rule: %v", sb["network"])
	}
	deny := strs(readCfg(t, r.root)["permissions"].(map[string]any)["deny"])
	for _, rule := range committedReadDeny {
		if !slices.Contains(deny, rule) {
			t.Errorf("the Read tool may read a runtime credential: %s not in %v", rule, deny)
		}
	}

	var launch struct {
		Sandbox struct {
			Enabled, AllowUnsandboxedCommands bool
			Filesystem                        struct{ AllowWrite, DenyRead []string }
			Network                           any
		}
		Permissions struct{ Deny []string }
	}
	if err := json.Unmarshal([]byte(mustRead(t, res.AutoSettings)), &launch); err != nil {
		t.Fatal(err)
	}
	ls := launch.Sandbox
	b, _ := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if !ls.Enabled || ls.AllowUnsandboxedCommands || ls.Network != nil || !slices.Equal(ls.Filesystem.AllowWrite, append(sandboxPaths(b.Roots()), sandboxPaths(BuildCaches(os.Getenv, memberCommands(p)))...)) {
		t.Fatalf("launch sandbox: %+v want writes %v", ls, b.Roots())
	}
	for _, p := range []string{resolveExisting(member), resolveExisting(worktrees), resolveExisting(scratch), physicalPath(r.root)} {
		if !slices.Contains(ls.Filesystem.AllowWrite, "/"+p) {
			t.Errorf("allowWrite lacks %s: %v", p, ls.Filesystem.AllowWrite)
		}
	}
	runtime := filepath.Join(physicalPath(r.root), ".satelle", "runtime")
	for _, p := range []string{filepath.Join(runtime, "hub.token"), filepath.Join(runtime, "tokens"), "/secrets/hub.token"} {
		if !slices.Contains(ls.Filesystem.DenyRead, "/"+p) || !slices.Contains(launch.Permissions.Deny, "Read(/"+p+")") {
			t.Errorf("credential %s is readable: %v %v", p, ls.Filesystem.DenyRead, launch.Permissions.Deny)
		}
	}
	for _, p := range append(slices.Clone(ls.Filesystem.AllowWrite), ls.Filesystem.DenyRead...) {
		if !strings.HasPrefix(p, "//") {
			t.Errorf("an absolute sandbox path must start with // so no settings file re-anchors it: %s", p)
		}
	}

	settings, manifest := []byte(mustRead(t, res.Settings)), []byte(mustRead(t, res.Manifest))
	if drift, checked, err := Drift(settings, manifest, p); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("fresh install drifts: %v %t %v", drift, checked, err)
	}
	cfg := readCfg(t, r.root)
	delete(cfg, "sandbox")
	edited, _ := marshal(cfg)
	if drift, _, _ := Drift(edited, manifest, p); !slices.Contains(drift, SettingsFile) {
		t.Fatalf("removing the sandbox by hand is drift: %v", drift)
	}
	if err := Uninstall(o); err != nil {
		t.Fatal(err)
	}
}

func TestAC3SandboxMergesWithHandSettingsAndUninstallRestoresThem(t *testing.T) {
	r := newRepo(t)
	user := `{"sandbox": {"excludedCommands": ["docker"], "filesystem": {"denyRead": ["~/.aws"]}}}`
	write(t, filepath.Join(r.root, ".claude", "settings.json"), user)
	o := opts(r)
	o.Policy = testPolicyWith("go test ./...")
	if _, err := Install(o); err != nil {
		t.Fatal(err)
	}
	sb := readCfg(t, r.root)["sandbox"].(map[string]any)
	if got := strs(sb["filesystem"].(map[string]any)["denyRead"]); got[0] != "~/.aws" || len(got) != 1+len(committedDenyRead) {
		t.Fatalf("denyRead: %v", got)
	}
	if err := Uninstall(o); err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	json.Unmarshal([]byte(user), &want)
	if g, w := mustJSON(readCfg(t, r.root)), mustJSON(want); g != w {
		t.Fatalf("uninstall must restore the hand sandbox:\nwant %s\ngot  %s", w, g)
	}

	write(t, filepath.Join(r.root, ".claude", "settings.json"), `{"sandbox": {"allowUnsandboxedCommands": true}}`)
	if _, err := Install(o); err == nil || !strings.Contains(err.Error(), "sandbox.allowUnsandboxedCommands") {
		t.Fatalf("a hand escape hatch is refused, not overwritten: %v", err)
	}
}

func TestAC5ShellWritesOutsideAreConfinedByTheSandboxAndReadsAreNotRefused(t *testing.T) {
	r := newRepo(t)
	r.apply()
	member, worktrees := r.declareMembers("")
	outside := filepath.Join(filepath.Dir(filepath.Dir(r.root)), "other-factory")
	commands := []string{
		"git clone git@github.com:orbelle/satelle-2-factory.git " + outside,
		"git -C " + outside + " commit -am x",
		"go build -o " + filepath.Join(outside, "bin") + " ./...",
		"echo x > " + filepath.Join(outside, "f"),
		"ls " + outside,
		"git -C " + outside + " log -1",
		"git -C " + outside + " show HEAD",
	}
	for i, cmd := range commands {
		in := map[string]any{"tool_name": "Bash", "tool_use_id": fmt.Sprintf("t%d", i), "tool_input": map[string]any{"command": cmd}}
		if out := r.run("PreToolUse", "s1", in); len(out) != 0 {
			t.Errorf("%q: the hook decides nothing from shell text: %s", cmd, out)
		}
	}
	if out := r.run("PreToolUse", "s1", map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(outside, "README.md")}}); len(out) != 0 {
		t.Errorf("a read outside the boundary is not refused: %s", out)
	}
	if n := len(r.events(factory.OpRefused)) + len(r.events(factory.OpWouldRefuse)); n != 0 {
		t.Fatalf("shell text and reads record nothing: %d", n)
	}
	b, err := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	host := HostSandbox(b, policy.HubSettings{})
	for _, target := range []string{outside, filepath.Join(outside, "bin"), filepath.Join(outside, "f")} {
		for _, w := range host.AllowWrite {
			if inside(strings.TrimPrefix(w, "/"), resolveExisting(target)) {
				t.Errorf("%s is writable to a sandboxed shell through %s", target, w)
			}
		}
	}
	for _, target := range []string{filepath.Join(member, "x"), filepath.Join(worktrees, "sto_1", "x")} {
		if !slices.ContainsFunc(host.AllowWrite, func(w string) bool { return inside(strings.TrimPrefix(w, "/"), resolveExisting(target)) }) {
			t.Errorf("%s inside the boundary is not writable: %v", target, host.AllowWrite)
		}
	}
}

func TestAC4HarnessCommittedBeforeContainmentIsNotDriftAndReportsShellContainmentNotEnforced(t *testing.T) {
	r := newRepo(t)
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	before, err := render(nil, nil, p, SettingsFile, ManifestFile, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(before.Settings), "sandbox") || strings.Contains(string(before.Manifest), "sandbox") {
		t.Fatalf("the pre-containment render carries a sandbox: %s", before.Settings)
	}
	if drift, checked, err := Drift(before.Settings, before.Manifest, p); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("a harness committed before containment, at its own policy, is drift: %v %t %v", drift, checked, err)
	}
	changed := testPolicy(map[string]string{"test": "go test -race ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	if drift, _, _ := Drift(before.Settings, before.Manifest, changed); len(drift) == 0 {
		t.Fatal("a pre-containment harness under a changed policy is not drift")
	}
	write(t, filepath.Join(r.root, SettingsFile), string(before.Settings))
	t.Setenv(SettingsEnv, "")
	c := Containment("claude", ClaudeSettings(r.root)...)
	if c.Enforced || !slices.Contains(c.Missing, "sandbox settings") || !strings.Contains(c.Remedy, "satelle install --harness claude") {
		t.Fatalf("a pre-containment harness reports shell containment enforced: %+v", c)
	}
	upgraded, err := Render(before.Settings, before.Manifest, p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upgraded.Settings), "allowUnsandboxedCommands") {
		t.Fatalf("install does not add the sandbox to a pre-containment harness: %s", upgraded.Settings)
	}
	if drift, _, err := Drift(upgraded.Settings, upgraded.Manifest, p); err != nil || len(drift) != 0 {
		t.Fatalf("the upgraded harness drifts: %v %v", drift, err)
	}
}
