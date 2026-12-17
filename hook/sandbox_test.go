package hook

import (
	"encoding/json"
	"fmt"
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
	p.Members["other"] = kernel.Member{Origin: "https://github.com/me/other.git"}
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
	if got := strs(sb["network"].(map[string]any)["allowedDomains"]); !slices.Equal(got, []string{"example.com", "github.com"}) {
		t.Fatalf("allowed domains are the members' origin hosts: %v", got)
	}

	var launch struct {
		Sandbox struct {
			Enabled, AllowUnsandboxedCommands bool
			Filesystem                        struct{ AllowWrite, DenyRead []string }
			Network                           struct{ AllowedDomains []string }
		}
		Permissions struct{ Deny []string }
	}
	if err := json.Unmarshal([]byte(mustRead(t, res.AutoSettings)), &launch); err != nil {
		t.Fatal(err)
	}
	ls := launch.Sandbox
	b, _ := LoadBoundary(r.root, filepath.Join(r.project, "runtime"))
	if !ls.Enabled || ls.AllowUnsandboxedCommands || !slices.Equal(ls.Filesystem.AllowWrite, b.Roots()) {
		t.Fatalf("launch sandbox: %+v want writes %v", ls, b.Roots())
	}
	for _, p := range []string{resolveExisting(member), resolveExisting(worktrees), resolveExisting(scratch), physicalPath(r.root)} {
		if !slices.Contains(ls.Filesystem.AllowWrite, p) {
			t.Errorf("allowWrite lacks %s: %v", p, ls.Filesystem.AllowWrite)
		}
	}
	runtime := filepath.Join(physicalPath(r.root), ".satelle", "runtime")
	for _, p := range []string{filepath.Join(runtime, "hub.token"), filepath.Join(runtime, "tokens"), "/secrets/hub.token"} {
		if !slices.Contains(ls.Filesystem.DenyRead, p) || !slices.Contains(launch.Permissions.Deny, "Read(/"+p+")") {
			t.Errorf("credential %s is readable: %v %v", p, ls.Filesystem.DenyRead, launch.Permissions.Deny)
		}
	}
	if !slices.Contains(ls.Network.AllowedDomains, "hub.example.net") {
		t.Errorf("the hub's host is reachable: %v", ls.Network.AllowedDomains)
	}

	settings, manifest := []byte(mustRead(t, res.Settings)), []byte(mustRead(t, res.Manifest))
	if drift, checked, err := Drift(settings, manifest, p, ""); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("fresh install drifts: %v %t %v", drift, checked, err)
	}
	cfg := readCfg(t, r.root)
	delete(cfg, "sandbox")
	edited, _ := marshal(cfg)
	if drift, _, _ := Drift(edited, manifest, p, ""); !slices.Contains(drift, SettingsFile) {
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

func TestAC3OriginHost(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:orbelle/satelle-2.git":     "github.com",
		"https://github.com/orbelle/satelle-2.git": "github.com",
		"ssh://git@git.example.org:2222/x.git":     "git.example.org",
		"/srv/git/local.git":                       "",
		"":                                         "",
	} {
		if got := originHost(in); got != want {
			t.Errorf("originHost(%q) = %q, want %q", in, got, want)
		}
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
	host := HostSandbox(r.policyAt(), b, policy.HubSettings{})
	for _, target := range []string{outside, filepath.Join(outside, "bin"), filepath.Join(outside, "f")} {
		for _, w := range host.AllowWrite {
			if inside(w, resolveExisting(target)) {
				t.Errorf("%s is writable to a sandboxed shell through %s", target, w)
			}
		}
	}
	for _, target := range []string{filepath.Join(member, "x"), filepath.Join(worktrees, "sto_1", "x")} {
		if !slices.ContainsFunc(host.AllowWrite, func(w string) bool { return inside(w, resolveExisting(target)) }) {
			t.Errorf("%s inside the boundary is not writable: %v", target, host.AllowWrite)
		}
	}
}
