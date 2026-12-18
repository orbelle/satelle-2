package migrate

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	t        *testing.T
	root     string
	home     string
	bin      string
	fake     string
	control  string
	app      string
	self     string
	sysLog   string
	ghLog    string
	host     Host
	remotes  string
	settings string
}

const userAutoLine = "My own rule: pushes to my forks are routine."

const v1AutoLine = "satelle commands are routine in every repo governed by Satelle 1.x."

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	writeFile(t, path, body)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

const claudeV1 = `{
  "permissions": {"allow": ["Bash(go test *)"]},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Edit|Write", "hooks": [{"type": "command", "command": "satelle hook gate --harness claude"}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "satelle hook stopcheck --harness claude"}]}
    ]
  }
}
`

const cursorV1 = `{
  "hooks": {
    "preToolUse": [{"command": "satelle hook gate --harness cursor", "matcher": "Write|Shell"}]
  },
  "version": 1
}
`

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	f := &fixture{t: t, root: root, home: filepath.Join(root, "home"), bin: filepath.Join(root, "home", ".local", "bin"), fake: filepath.Join(root, "fake"), remotes: filepath.Join(root, "remotes")}
	t.Setenv("HOME", f.home)
	t.Setenv("SATELLE_HOME", "")
	t.Setenv("SATELLE_ITEM", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(f.home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(f.home, ".cache"))
	writeFile(t, filepath.Join(root, "gitconfig"), "[user]\n\tname = Fixture\n\temail = fixture@example.com\n[commit]\n\tgpgsign = false\n[init]\n\tdefaultBranch = main\n")
	f.sysLog = filepath.Join(root, "systemctl.log")
	f.ghLog = filepath.Join(root, "gh.log")
	writeExec(t, filepath.Join(f.fake, "systemctl"), "#!/bin/sh\necho \"$*\" >> "+f.sysLog+"\n")
	writeExec(t, filepath.Join(f.fake, "gh"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> "+f.ghLog+"\necho https://github.com/acme/pr/1\n")
	t.Setenv("PATH", f.fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.self = filepath.Join(root, "satelle-2")
	writeExec(t, f.self, "#!/bin/sh\necho 'satelle 2.2.0 (schema 3) commit abc release'\n")
	writeExec(t, filepath.Join(f.bin, "satelle"), `#!/bin/sh
case "$1" in
version) echo "satelle 1.0.332 (commit b7dd431, built 2026-12-14T23:44:22Z)" ;;
ledger) if [ -f "`+root+`/fail-$(basename "$PWD")" ]; then cat "`+root+`/fail-$(basename "$PWD")" >&2; exit 1; fi; cat "`+root+`/status-$(basename "$PWD").json" 2>/dev/null || echo '[]' ;;
story) cat "`+root+`/stories.json" 2>/dev/null || echo '[]' ;;
init) [ "$2" = "--print" ] && [ "$3" = ".satelle/workflows/default.toml" ] && printf 'name = "default"\n' && exit 0; exit 1 ;;
*) exit 1 ;;
esac
`)
	writeExec(t, filepath.Join(f.bin, "satelled"), "#!/bin/sh\nexit 0\n")

	f.control = filepath.Join(root, "work", "acme-factory")
	f.app = filepath.Join(root, "work", "app")
	f.repo(f.control, "acme-factory", map[string]string{
		".satelle/satelle.toml":                      "[workflows]\ndefault = \"default\"\n\n[hook]\ninject = [\".satelle/principles/start-small.md\"]\n\n[board]\nphases = [\"backlog\", \"done\"]\n\n[dispatch]\ntarget_env = [\"GOPATH\"]\n\n[repo]\norigin = \"https://github.com/acme/acme-factory.git\"\n",
		".satelle/repos.toml":                        "[repos]\n[repos.app]\norigin = \"https://github.com/acme/app.git\"\nbase = \"main\"\n",
		".satelle/README.md":                         "# acme factory\n\nThe control repository of the acme factory. It holds process, never product code.\n",
		".satelle/principles/start-small.md":         "---\ntype: principle\ntitle: Start small\ndescription: Each story is the smallest change that proves one behaviour.\n---\n\nKeep each story small.\n",
		".satelle/repos/app/constitution.md":         "---\ntype: constitution\ntitle: Project constitution\ndescription: Order-zero context for app, a Go service.\n---\n\n# Project constitution\n\n- app is a Go module.\n",
		".satelle/repos/app/principles/tests.md":     "# Tests first\n\nEvery behaviour has a test.\n",
		".satelle/repos/app/workflows/delivery.toml": "name = \"delivery\"\n",
		".satelle/workflows/default.toml":            "name = \"default\"\n",
		".satelle/skills/factory-build.md":           "build\n",
		".satelle/queues/release-app.toml":           "name = \"release\"\n",
		".satelle/agents.toml":                       "[agents]\n",
		".satelle/auto-mode.md":                      v1AutoLine + "\n",
		".claude/settings.json":                      claudeV1,
		".cursor/hooks.json":                         cursorV1,
		".pi/extensions/satelle.ts":                  "// satelle-owned: pi extension\nimport { spawn } from \"node:child_process\";\n",
		"README.md":                                  "acme\n",
	})
	writeFile(t, filepath.Join(f.control, ".satelle", "repos.local.toml"), "[repos]\n[repos.app]\npath = \""+f.app+"\"\n")
	f.repo(f.app, "app", map[string]string{
		"go.mod":                "module example.com/app\n\ngo 1.25\n",
		"main.go":               "package main\n\nfunc main() {}\n",
		".satelle/satelle.toml": "[workflows]\ndefault = \"delivery\"\n",
		".claude/settings.json": claudeV1,
	})

	state := filepath.Join(f.home, ".satelle")
	writeFile(t, filepath.Join(state, "config.toml"), "[service]\nport = 8787\n\n[projects]\npaths = [\""+f.control+"\"]\n")
	writeFile(t, filepath.Join(state, "acme-factory-1234", "repo.path"), f.control)
	writeFile(t, filepath.Join(state, "acme-factory-1234", "ledger", "sto_1.jsonl"), "{}\n")
	writeFile(t, filepath.Join(state, "acme-factory-1234", "cache.db"), "cache")
	writeFile(t, filepath.Join(state, "app-5678", "repo.path"), f.app)
	writeFile(t, filepath.Join(state, "gone-9", "repo.path"), filepath.Join(root, "no-such-checkout"))
	for _, name := range []string{"satelle-tmp-sto_1", "satelle-buildtmp", "satelle-2-tmp", "satelle", "other"} {
		writeFile(t, filepath.Join(f.home, ".cache", name, "x"), "x")
	}
	for _, unit := range append(slices.Clone(v1Units), "satelle-serve-acme.service", "other.service") {
		writeFile(t, filepath.Join(f.home, ".config", "systemd", "user", unit), "[Unit]\n")
	}
	f.settings = filepath.Join(f.home, ".claude", "settings.json")
	writeFile(t, f.settings, `{
  "env": {"API_TOKEN": "secret-value"},
  "model": "opus",
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "satelle hook stopcheck --harness claude"}]},
      {"hooks": [{"type": "command", "command": "notify-send done"}]}
    ]
  },
  "autoMode": {
    "allow": ["keep me"],
    "environment": ["$defaults", "`+userAutoLine+`", "`+v1AutoLine+`"]
  }
}
`)
	h, err := HostFromEnv(f.self)
	if err != nil {
		t.Fatal(err)
	}
	h.PathDirs = []string{f.bin, f.fake}
	h.Systemctl = []string{filepath.Join(f.fake, "systemctl"), "--user"}
	h.Now = func() time.Time { return time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC) }
	f.host = h
	return f
}

func (f *fixture) repo(dir, name string, files map[string]string) {
	f.t.Helper()
	bare := filepath.Join(f.remotes, name+".git")
	runGit(f.t, f.root, "init", "-q", "--bare", "-b", "main", bare)
	runGit(f.t, f.root, "init", "-q", "-b", "main", dir)
	for rel, body := range files {
		writeFile(f.t, filepath.Join(dir, rel), body)
	}
	runGit(f.t, dir, "add", "-A")
	runGit(f.t, dir, "commit", "-q", "-m", "1.x")
	runGit(f.t, dir, "remote", "add", "origin", "https://github.com/acme/"+name+".git")
	runGit(f.t, dir, "config", "remote.origin.pushurl", bare)
	runGit(f.t, dir, "push", "-q", "origin", "main")
	runGit(f.t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
}

func (f *fixture) commit(dir string, files map[string]string, gone ...string) {
	f.t.Helper()
	for rel, body := range files {
		writeFile(f.t, filepath.Join(dir, rel), body)
	}
	for _, rel := range gone {
		runGit(f.t, dir, "rm", "-q", "--", rel)
	}
	runGit(f.t, dir, "add", "-A")
	runGit(f.t, dir, "commit", "-q", "-m", "1.x change")
	runGit(f.t, dir, "push", "-q", "origin", "main")
	runGit(f.t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
}

const packedSkill = "---\nname: factory-build\ntype: skill\n---\n\nBuild the factory.\n"

func packRecordFor(path, body string) string {
	return fmt.Sprintf("[[pack]]\n  ref = \"wsp_1/factory\"\n  name = \"factory\"\n  version = \"1.0.0\"\n  skills = [\"factory-build\"]\n\n  [[pack.file]]\n    path = %q\n    sha256 = \"%x\"\n", path, sha256.Sum256([]byte(body)))
}

func (f *fixture) packShipped() {
	f.t.Helper()
	f.commit(f.control, map[string]string{
		".satelle/skills/factory-build/SKILL.md": packedSkill,
		".satelle/packs.toml":                    packRecordFor("factory-build/SKILL.md", packedSkill),
	}, ".satelle/skills/factory-build.md", ".satelle/queues/release-app.toml", ".satelle/repos/app/workflows/delivery.toml")
}

func tree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			v := info.Mode().String()
			if info.Mode().IsRegular() {
				data, _ := os.ReadFile(p)
				v += fmt.Sprintf(" %x", sha256.Sum256(data))
			}
			out[p] = v
			return nil
		})
	}
	return out
}

func diff(before, after map[string]string) []string {
	var d []string
	for p, v := range before {
		if w, ok := after[p]; !ok {
			d = append(d, "removed "+p)
		} else if w != v {
			d = append(d, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			d = append(d, "added "+p)
		}
	}
	slices.Sort(d)
	return d
}

func contains(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}
