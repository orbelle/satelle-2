package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func opts(r *repo) InstallOptions {
	return InstallOptions{Root: r.root, Home: testutil.TempDir(r.t)}
}

func readCfg(t *testing.T, root string) map[string]any {
	t.Helper()
	cfg := map[string]any{}
	b, err := os.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestBlankInstallRegistersShimsOnly(t *testing.T) {
	r := newRepo(t)
	res, err := Install(opts(r))
	if err != nil {
		t.Fatal(err)
	}
	cfg := readCfg(t, r.root)
	if _, ok := cfg["permissions"]; ok || res.AutoSettings != "" {
		t.Fatalf("a blank install generates no permissions or auto-mode: %v", cfg)
	}
	hooks := cfg["hooks"].(map[string]any)
	for _, ev := range Events {
		g := hooks[ev].([]any)[0].(map[string]any)
		h := g["hooks"].([]any)[0].(map[string]any)
		cmd := h["command"].(string)
		if _, has := g["matcher"]; has || h["type"] != "command" || !strings.Contains(cmd, "hook-v2 claude "+ev) || !strings.HasSuffix(cmd, "exit 0") {
			t.Errorf("%s registration: %v", ev, g)
		}
		if strings.Contains(cmd, "exit 2") {
			t.Errorf("a shim must never exit 2: %s", cmd)
		}
	}
	if _, ok := hooks["PostToolUse"]; ok {
		t.Error("a blank install registers no PostToolUse: without an applied policy it does nothing")
	}
	var m Manifest
	if err := json.Unmarshal([]byte(mustRead(t, res.Manifest)), &m); err != nil || m.Harness != "claude" || len(m.Hooks) != len(Events) || m.Entries != len(Events) || !m.Created {
		t.Fatalf("manifest: %+v %v", m, err)
	}
}

func TestInstallMergesIdempotentlyAndUninstallRemovesOnlyOurs(t *testing.T) {
	r := newRepo(t)
	user := `{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls *)"], "deny": ["Read(./.env)"]},
  "hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "./mine.sh"}]}],
            "Notification": [{"hooks": [{"type": "command", "command": "notify"}]}]}
}`
	write(t, filepath.Join(r.root, ".claude", "settings.json"), user)
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	o := opts(r)
	o.Policy = p
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	first := mustRead(t, res.Settings)
	if _, err := Install(o); err != nil {
		t.Fatal(err)
	}
	if mustRead(t, res.Settings) != first {
		t.Fatal("install is not idempotent")
	}
	cfg := readCfg(t, r.root)
	perms := cfg["permissions"].(map[string]any)
	allow, deny := strs(perms["allow"]), strs(perms["deny"])
	if allow[0] != "Bash(ls *)" || allow[1] != "Bash(go test ./...)" || len(allow) != 2 {
		t.Fatalf("allow = %v", allow)
	}
	if deny[0] != "Read(./.env)" || !contains(deny, "Bash(git push --force*)") || len(deny) != len(NeverDeny)+len(committedReadDeny) {
		t.Fatalf("deny = %v (the user's own Read(./.env) overlaps and is left alone)", deny)
	}
	if cfg["model"] != "opus" || len(cfg["hooks"].(map[string]any)["PreToolUse"].([]any)) != 2 {
		t.Fatalf("unrelated keys lost: %v", cfg)
	}
	if !strings.Contains(strings.Join(res.Skipped, ","), "Read(./.env)") {
		t.Fatalf("overlapping hand entry must be reported: %v", res.Skipped)
	}
	// Under an applied policy the after-action hook is registered (rework
	// item 3), and the launch settings carry every applied hook as well as
	// the autoMode block, so a launched session is wired whatever its branch
	// tracks.
	if post := cfg["hooks"].(map[string]any)["PostToolUse"]; post == nil || !strings.Contains(fmt.Sprint(post), "hook-v2 claude PostToolUse") {
		t.Fatalf("PostToolUse not registered under an applied policy: %v", cfg["hooks"])
	}
	auto := mustRead(t, res.AutoSettings)
	if !strings.Contains(auto, `"autoMode"`) || !strings.Contains(auto, `"$defaults"`) || !strings.HasSuffix(filepath.ToSlash(res.AutoSettings), p.Revision+"/claude-settings.json") {
		t.Fatalf("auto-mode settings: %s at %s", auto, res.AutoSettings)
	}
	for _, ev := range AppliedEvents {
		if !strings.Contains(auto, "hook-v2 claude "+ev) {
			t.Fatalf("launch settings lack the %s hook: %s", ev, auto)
		}
	}
	if err := Uninstall(o); err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	json.Unmarshal([]byte(user), &want)
	got = readCfg(t, r.root)
	wj, gj := mustJSON(want), mustJSON(got)
	if wj != gj {
		t.Fatalf("uninstall must restore the user's file exactly:\nwant %s\ngot  %s", wj, gj)
	}
	if _, err := os.Stat(manifestPath(r.root)); !os.IsNotExist(err) {
		t.Fatal("manifest not removed")
	}
	if err := Uninstall(o); err == nil {
		t.Fatal("a second uninstall has nothing to remove")
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func contains(s []string, x string) bool {
	for _, y := range s {
		if y == x {
			return true
		}
	}
	return false
}

func TestUninstallRemovesFileItCreated(t *testing.T) {
	r := newRepo(t)
	if _, err := Install(opts(r)); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(opts(r)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.root, ".claude", "settings.json")); !os.IsNotExist(err) {
		t.Fatal("a settings file Satelle created and emptied must go")
	}
}

func TestInstallRefusals(t *testing.T) {
	t.Run("home directory is user-level", func(t *testing.T) {
		r := newRepo(t)
		o := InstallOptions{Root: r.root, Home: r.root}
		if _, err := Install(o); err == nil || !strings.Contains(err.Error(), "home directory") {
			t.Fatalf("got %v", err)
		}
		if _, err := os.Stat(filepath.Join(r.root, ".claude")); !os.IsNotExist(err) {
			t.Fatal("wrote anyway")
		}
	})
	t.Run("repository inside the user's claude configuration", func(t *testing.T) {
		home := testutil.TempDir(t)
		root := filepath.Join(home, ".claude", "repo")
		if err := os.MkdirAll(filepath.Join(root, ".satelle"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(InstallOptions{Root: root, Home: home}); err == nil || !strings.Contains(err.Error(), "user's configuration") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("link escaping the repository", func(t *testing.T) {
		r := newRepo(t)
		other := testutil.TempDir(t)
		if err := os.Symlink(other, filepath.Join(r.root, ".claude")); err != nil {
			t.Skip("no symlinks")
		}
		if _, err := Install(opts(r)); err == nil || !strings.Contains(err.Error(), "link") {
			t.Fatalf("got %v", err)
		}
		if entries, _ := os.ReadDir(other); len(entries) != 0 {
			t.Fatal("wrote through the link")
		}
	})
	t.Run("registration it did not write", func(t *testing.T) {
		r := newRepo(t)
		foreign := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook claude Stop"}]}]}}`
		write(t, filepath.Join(r.root, ".claude", "settings.json"), foreign)
		if _, err := Install(opts(r)); err == nil || !strings.Contains(err.Error(), "did not write") {
			t.Fatalf("got %v", err)
		}
		if mustRead(t, filepath.Join(r.root, ".claude", "settings.json")) != foreign {
			t.Fatal("file changed")
		}
	})
	t.Run("malformed settings", func(t *testing.T) {
		r := newRepo(t)
		write(t, filepath.Join(r.root, ".claude", "settings.json"), "{oops")
		if _, err := Install(opts(r)); err == nil {
			t.Fatal("must not overwrite")
		}
		write(t, filepath.Join(r.root, ".claude", "settings.json"), `{"hooks": []}`)
		if _, err := Install(opts(r)); err == nil {
			t.Fatal("must not rewrite a hooks value of the wrong type")
		}
	})
	t.Run("not a satelle repository", func(t *testing.T) {
		if _, err := Install(InstallOptions{Root: testutil.TempDir(t)}); err == nil {
			t.Fatal("needs .satelle")
		}
	})
	t.Run("generation failure writes nothing", func(t *testing.T) {
		r := newRepo(t)
		o := opts(r)
		o.Policy = testPolicyWith("git push origin main")
		if _, err := Install(o); err == nil || !strings.Contains(err.Error(), "station land") {
			t.Fatalf("got %v", err)
		}
		if _, err := os.Stat(filepath.Join(r.root, ".claude", "settings.json")); !os.IsNotExist(err) {
			t.Fatal("partial write")
		}
	})
}

func testPolicyWith(cmd string) *policy.Policy {
	return testPolicy(map[string]string{"x": cmd}, map[string]kernel.Station{"land": {Commands: []string{"x"}}})
}
