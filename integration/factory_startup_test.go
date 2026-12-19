package integration

import (
	"bytes"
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
	cmd.Dir, cmd.Env = dir, commandEnv(f.t, append(f.env, "CLAUDE_PROJECT_DIR="+dir)...)
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(string(input), "__CWD__", jsonEscaped(dir)))
	out, err := cmd.Output()
	if err != nil {
		f.t.Fatalf("SessionStart hook: %v %s", err, out)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return ""
	}
	var v struct {
		HookSpecificOutput struct{ AdditionalContext string }
	}
	if err := json.Unmarshal(out, &v); err != nil {
		f.t.Fatalf("SessionStart output %q: %v", out, err)
	}
	return v.HookSpecificOutput.AdditionalContext
}

func (f *hostFixture) hostChecks(dir string, commands ...string) map[string]string {
	f.t.Helper()
	out := map[string]string{"session start": f.sessionStart(dir)}
	for _, c := range commands {
		_, out["satelle "+c] = f.satelle(dir, c)
	}
	return out
}

func (f *hostFixture) failedIn(dir, want string, commands ...string) {
	f.t.Helper()
	for where, text := range f.hostChecks(dir, commands...) {
		switch {
		case where == "session start" && strings.Contains(text, "Host check failed"):
			f.t.Errorf("AC3: the session start context carries a host check:\n%s", text)
		case where != "session start" && want != "" && !strings.Contains(text, want):
			f.t.Errorf("AC3: %s lacks %q:\n%s", where, want, text)
		case where != "session start" && want == "" && strings.Contains(text, "Host check failed"):
			f.t.Errorf("a repaired host still fails a start-up check in %s:\n%s", where, text)
		}
	}
}

func TestAC3HostCheckFailuresAppearInDoctorAndStatusNeverInTheStartContext(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()

	for _, want := range []string{
		"Host check failed: member app: no entry in .satelle/members.local.toml; repair: satelle factory setup.",
		"Host check failed: member lib: no entry in .satelle/members.local.toml; repair: satelle factory setup.",
	} {
		f.failedIn(repo, want, "doctor", "status")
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
	f.failedIn(repo, "", "doctor", "status")
	if got, out := f.satelle(repo, "serve", "--once"); got != 0 || strings.Contains(out, "broken host") {
		t.Fatalf("serve on a repaired host: exit %d\n%s", got, out)
	}

	if err := os.RemoveAll(filepath.Join(filepath.Dir(repo), "lib")); err != nil {
		t.Fatal(err)
	}
	f.failedIn(repo, "Host check failed: member lib: checkout "+filepath.Join(filepath.Dir(repo), "lib")+" does not exist on this host; repair: satelle factory setup.", "doctor", "status")
	if got, out := f.satelle(repo, "serve", "--once"); got != 2 || !strings.Contains(out, "member lib: checkout") {
		t.Fatalf("serve after a member checkout was removed: exit %d\n%s", got, out)
	}

	repaired := f.expect(0, repo, "factory", "setup")
	if !strings.Contains(repaired, "member lib: done: cloned "+f.libOrigin+" at main into "+filepath.Join(filepath.Dir(repo), "lib")) {
		t.Errorf("setup did not re-clone the removed member checkout:\n%s", repaired)
	}
	f.failedIn(repo, "", "doctor", "status")
	if got, out := f.satelle(repo, "serve", "--once"); got != 0 || strings.Contains(out, "broken host") {
		t.Fatalf("serve after setup re-cloned the member: exit %d\n%s", got, out)
	}
}

func TestAC3OnACloneWithNoLedgerDoctorAndStatusNameSetupAsTheRepair(t *testing.T) {
	f := newHostFixture(t)
	f.substrateHost()
	checkout := f.freshHost("nuc")
	runtime := filepath.Join(checkout, ".satelle", "runtime")

	want := "Host check failed: ledger " + runtime + ": this checkout has no ledger and has joined no hub; repair: satelle factory setup."
	f.failedIn(checkout, want, "doctor", "status")
	got, out := f.satelle(checkout, "serve", "--once")
	if got != 2 || !strings.Contains(out, "(ledger "+runtime+": this checkout has no ledger and has joined no hub)") || !strings.Contains(out, "repair: satelle factory setup") {
		t.Fatalf("serve in a clone with no ledger: exit %d\n%s", got, out)
	}
	if _, err := os.Stat(runtime); err == nil {
		t.Fatal("serve created a ledger")
	}
}

func TestAC1AC4SetupGrantsOnlyTheAppliedPolicysPrincipals(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()
	f.expect(0, repo, "factory", "setup")

	settings := filepath.Join(repo, ".satelle", "satelle.toml")
	writeFile(t, settings, f.settings()+`
[principals.rogue]
kind = "agent"
roles = ["owner"]

[principals.gemini]
kind = "agent"
roles = ["reviewer"]
`)
	f.git(repo, "add", "--", settings)
	f.git(repo, "commit", "-q", "-m", "grant an agent owner, unreviewed")

	_, out := f.satelle(repo, "factory", "setup")
	if !strings.Contains(out, "principals: already done: claude, grok hold their declared roles") {
		t.Errorf("setup acted on an unapplied [principals] table:\n%s", out)
	}
	var state struct {
		Authority map[string]struct {
			Roles  []string
			Person bool
		}
	}
	if err := json.Unmarshal([]byte(f.expect(0, repo, "status", "--raw")), &state); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rogue", "gemini"} {
		if p, ok := state.Authority[name]; ok {
			t.Errorf("%s was granted from an unapplied revision: %+v", name, p)
		}
	}
}
