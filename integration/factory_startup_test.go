package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (f *hostFixture) sessionStart(dir string) string {
	f.t.Helper()
	input, err := os.ReadFile(filepath.Join("testdata", "claude", "session_start.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.bin, "hook-v2", "claude", "SessionStart")
	cmd.Dir, cmd.Env = dir, cleanEnv(append(f.env, "CLAUDE_PROJECT_DIR="+dir)...)
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(string(input), "__CWD__", jsonEscaped(dir)))
	out, err := cmd.Output()
	if err != nil {
		f.t.Fatalf("SessionStart hook: %v %s", err, out)
	}
	var v struct {
		HookSpecificOutput struct{ AdditionalContext string }
	}
	if err := json.Unmarshal(out, &v); err != nil {
		f.t.Fatalf("SessionStart output %q: %v", out, err)
	}
	return v.HookSpecificOutput.AdditionalContext
}

func TestAC6StartUpNamesTheFailedHostCheckAndServeRefusesToDrive(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()

	text := f.sessionStart(repo)
	for _, want := range []string{
		"Host check failed: member app: no entry in .satelle/members.local.toml; repair: satelle factory setup.",
		"Host check failed: member lib: no entry in .satelle/members.local.toml; repair: satelle factory setup.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("session start context lacks %q:\n%s", want, text)
		}
	}
	got, out := f.satelle(repo, "serve", "--once")
	if got != 2 || !strings.Contains(out, "would make satelle serve dispatch into a broken host (member app: no entry in .satelle/members.local.toml; member lib: no entry") ||
		!strings.Contains(out, "repair: satelle factory setup") {
		t.Fatalf("serve on a broken host: exit %d\n%s", got, out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".satelle", "runtime", "serve.pid")); err == nil {
		t.Fatal("serve started driving")
	}

	f.expect(0, repo, "factory", "setup")
	if text := f.sessionStart(repo); strings.Contains(text, "Host check failed") {
		t.Errorf("a repaired host still fails a start-up check:\n%s", text)
	}
	if got, out := f.satelle(repo, "serve", "--once"); got != 0 || strings.Contains(out, "broken host") {
		t.Fatalf("serve on a repaired host: exit %d\n%s", got, out)
	}

	if err := os.RemoveAll(filepath.Join(filepath.Dir(repo), "lib")); err != nil {
		t.Fatal(err)
	}
	if text := f.sessionStart(repo); !strings.Contains(text, "Host check failed: member lib: checkout "+filepath.Join(filepath.Dir(repo), "lib")+" does not exist on this host; repair: satelle factory setup.") {
		t.Errorf("a removed member checkout is not named:\n%s", text)
	}
	if got, out := f.satelle(repo, "serve", "--once"); got != 2 || !strings.Contains(out, "member lib: checkout") {
		t.Fatalf("serve after a member checkout was removed: exit %d\n%s", got, out)
	}
}
