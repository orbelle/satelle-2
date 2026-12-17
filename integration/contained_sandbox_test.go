package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type launchSettingsFile struct {
	Env     map[string]string
	Sandbox struct {
		Filesystem struct{ AllowWrite, DenyRead []string }
	}
}

func sandboxCanStart(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"bwrap", "socat"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("skipped: %s is not installed, so a harness sandbox cannot start on this host", bin)
		}
	}
	if out, err := exec.Command("bwrap", "--die-with-parent", "--unshare-net", "--unshare-pid", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "true").CombinedOutput(); err != nil {
		t.Skipf("skipped: bubblewrap cannot start a sandbox here (%v: %s), as inside another sandbox without user namespaces", err, strings.TrimSpace(string(out)))
	}
}

func bwrapArgs(s launchSettingsFile, tmp string, placeholders []string) []string {
	args := []string{"--die-with-parent", "--unshare-net", "--unshare-pid", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--bind", tmp, tmp}
	for _, w := range s.Sandbox.Filesystem.AllowWrite {
		p := strings.TrimPrefix(w, "/")
		if _, err := os.Stat(p); err == nil {
			args = append(args, "--bind", p, p)
		}
	}
	for _, r := range s.Sandbox.Filesystem.DenyRead {
		p := strings.TrimPrefix(r, "/")
		switch fi, err := os.Stat(p); {
		case err != nil:
		case fi.IsDir():
			args = append(args, "--tmpfs", p)
		default:
			args = append(args, "--ro-bind", "/dev/null", p)
		}
	}
	for _, p := range placeholders {
		args = append(args, "--ro-bind", "/dev/null", p)
	}
	return args
}

const sandboxedSession = `set -e
cd "$WT"
printf 'module fixture\n\ngo 1.21\n' > go.mod
printf 'package fixture\n\nfunc Sum(a, b int) int { return a + b }\n' > sum.go
printf 'package fixture\n\nimport "testing"\n\nfunc TestSum(t *testing.T) {\n\tif Sum(2, 3) != 5 {\n\t\tt.Fatal("sum")\n\t}\n}\n' > sum_test.go
if git ls-remote origin > /dev/null 2>&1; then echo "the remote is reachable from the sandbox"; exit 9; fi
git add go.mod sum.go sum_test.go
"$SATELLE" commit -m "sum"
sh -c "$TESTCMD"
"$SATELLE" push
"$SATELLE" done
`

func TestAC5AC8AC9ARealSandboxedShellUnderTheGeneratedSettingsCommitsTestsPushesAndPresents(t *testing.T) {
	t.Parallel()
	sandboxCanStart(t)
	c := newCLI(t)
	xdg := filepath.Join(testutil.TempDir(t), "xdg")
	testCmd := "env XDG_CACHE_HOME=" + xdg + " GOTOOLCHAIN=local GOFLAGS= go test -count=1 ./..."
	repo, project, root, ids := worktreeRepoWith(t, c, func(project string) {
		settings := filepath.Join(project, "satelle.toml")
		b, err := os.ReadFile(settings)
		if err != nil {
			t.Fatal(err)
		}
		self, _, _ := strings.Cut(string(b), "\n[members.docs]")
		writeFile(t, settings, strings.Replace(self, `test = "go test ./..."`, "test = '"+testCmd+"'", 1)+"\n")
		writeFile(t, filepath.Join(project, "agents.toml"), "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"true\"]\n")
	})
	id := ids[0]
	c.expect(0, repo, "park", ids[1], "--why", "only one story is worked here")
	c.expect(0, repo, "install", "--harness", "claude")
	paths, _ := filepath.Glob(filepath.Join(project, "runtime", "harness", "*", "claude-settings.json"))
	if len(paths) != 1 {
		t.Fatalf("launch settings: %v", paths)
	}
	var s launchSettingsFile
	b, err := os.ReadFile(paths[0])
	if err != nil || json.Unmarshal(b, &s) != nil {
		t.Fatalf("launch settings %s: %v", paths[0], err)
	}
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	tmp := testutil.TempDir(t)
	placeholders := []string{filepath.Join(wt, ".bashrc"), filepath.Join(wt, ".mcp.json"), filepath.Join(wt, ".gitconfig")}
	origin := strings.TrimSpace(git(t, repo, "remote", "get-url", "origin"))
	cmd := exec.Command("bwrap", append(bwrapArgs(s, tmp, placeholders), "sh", "-c", sandboxedSession)...)
	cmd.Env = cleanEnv(append(c.env, "TMPDIR="+tmp, "WT="+wt, "SATELLE="+c.bin, "TESTCMD="+testCmd,
		"GIT_SSH_COMMAND=false", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url.ssh://git@unreachable.invalid/app.git.insteadOf", "GIT_CONFIG_VALUE_0="+origin)...)
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the sandboxed session failed: %v\n%s\nsettings: %s", err, out, b)
	}
	for _, want := range []string{"committed", "ok  \tfixture", "the driver will push it", "presented " + id} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("the sandboxed session's output lacks %q:\n%s", want, out)
		}
	}
	head := strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	var delivered bool
	for range 4 {
		c.expect(0, repo, "serve", "--once", "--adopt-existing")
		if snapshotOf(t, project).Items[id].Git.Pushed == head {
			delivered = true
			break
		}
	}
	remote := strings.Fields(git(t, repo, "ls-remote", "origin", "refs/heads/story/"+id))
	if !delivered || len(remote) == 0 || remote[0] != head {
		t.Fatalf("the driver did not deliver %s: origin %v, recorded %+v", head, remote, snapshotOf(t, project).Items[id].Git)
	}
	if n := len(eventsOfChain(snapshotOf(t, project), factory.OpDelivered, id)); n != 1 {
		t.Fatalf("push.deliver events: %d", n)
	}
}

func eventsOfChain(s *factory.State, op, id string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == op && e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}
