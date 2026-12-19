package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// liveFixture is a control checkout with an applied revision's settings
// file and fake claude (performer), agy (reviewer) and cursor-agent (a
// grok binary under cursor's name) CLIs first on PATH. FAKE_PERFORMER and
// FAKE_REVIEWER pick how the fakes answer.
type liveFixture struct {
	repo, bin, pids string
	pol             *policy.Policy
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	f := &liveFixture{repo: testutil.TempDir(t), bin: testutil.TempDir(t), pids: testutil.TempDir(t)}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", f.repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(f.repo, "README.md"), []byte("control\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "init")
	runtime := filepath.Join(f.repo, ".satelle", "runtime")
	settings := filepath.Join(runtime, "harness", "rev1", "claude-settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	// claude -p {prompt} ...: the prompt is $2. "answer" stands in for the
	// claude hook too: it records the session for SATELLE_PROBE as the
	// hook does (hook/probe_test.go covers the hook itself).
	claude := `#!/bin/sh
case "$1" in --version) echo "2.1.348 (Claude Code)"; exit 0;; esac
line="${2##*: }"
[ -z "$SATELLE_ITEM$SATELLE_EPOCH" ] || { echo "inherited a lease: $SATELLE_ITEM"; exit 7; }
case "$FAKE_PERFORMER" in
answer)
  mkdir -p '` + runtime + `/probes'
  printf '{"Nonce":"%s","Harness":"claude","Session":"fake-session","Cwd":"%s"}' "$SATELLE_PROBE" "$(pwd)" > '` + runtime + `/probes/'"$SATELLE_PROBE.json"
  printf '{"type":"result","result":"%s"}\n' "$line";;
nohook) printf '%s\n' "$line";;
fail) i=0; while [ $i -lt 30 ]; do echo "noise $i"; i=$((i+1)); done; echo "please run /login"; exit 3;;
sleep) sleep 300 & echo $! > '` + f.pids + `/performer'; wait;;
esac
`
	agy := `#!/bin/sh
case "$1" in --version) echo 1.5.32; exit 0;; --help) echo "Usage of agy:"; exit 0;; esac
for a; do last="$a"; done
[ -d .git ] || { echo "not in a git repository"; exit 9; }
[ -z "$SATELLE_PROBE$CLAUDECODE" ] || { echo "environment not filtered"; exit 8; }
case "$FAKE_REVIEWER" in
answer) printf '%s\n' "${last##*: }";;
quota) echo "SATELLE-WAIT quota 2026-12-18T01:00:00Z"; exit 75;;
wrong) echo "hello there";;
sleep) sleep 300 & echo $! > '` + f.pids + `/reviewer'; wait;;
esac
`
	cursor := "#!/bin/sh\ncase \"$1\" in --version) echo 'grok 2.0.21'; exit 0;; --help) echo 'Grok Build TUI'; exit 0;; esac\nexit 1\n"
	for name, text := range map[string]string{"claude": claude, "agy": agy, "cursor-agent": cursor} {
		if err := os.WriteFile(filepath.Join(f.bin, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SATELLE_ITEM", "sto_inherited")
	t.Setenv("SATELLE_EPOCH", "4")
	t.Setenv("CLAUDECODE", "1")
	var p kernel.Process
	p.Agents = map[string]kernel.Agent{
		"claude": {Harness: "claude", Family: "anthropic", Model: "opus",
			Launch: []string{"claude", "-p", "{prompt}", "--model", "{model}", "--settings", "{settings}"}},
		"gemini": {Harness: "agy", Family: "google", ReadOnly: true, Launch: []string{"agy", "--model", "g", "-p", "{prompt}"}},
	}
	p.Rosters = map[string][]string{"code-review": {"gemini"}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Start: "code", Stations: map[string]kernel.Station{
		"code": {Agent: "claude", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}
	f.pol = &policy.Policy{Process: p, Revision: "rev1"}
	return f
}

func (f *liveFixture) run(t *testing.T, performer, reviewer string, timeout time.Duration) (string, error) {
	t.Helper()
	t.Setenv("FAKE_PERFORMER", performer)
	t.Setenv("FAKE_REVIEWER", reviewer)
	var w bytes.Buffer
	err := doctorAgents(&w, f.repo, "", f.pol, nil, true, timeout)
	return w.String(), err
}

// gone waits until the process pid recorded in file has exited.
func gone(t *testing.T, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("AC6: the sleeper recorded no child: %v", err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if stat, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat")); strings.Contains(string(stat), ") Z ") {
			return // exited, awaiting its reaper
		}
		if time.Now().After(deadline) {
			t.Fatalf("AC6: the probe's child %d is still running", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// AC4, AC5, AC7: both live launches answer. The performer runs through the
// driver's start path in a throwaway worktree (removed afterwards) with
// SATELLE_PROBE and no inherited lease, its hook's record decides the
// binding; the reviewer runs as the judge runner launches one, in an empty
// git repository with a filtered environment.
func TestDoctorAgentsLivePass(t *testing.T) {
	f := newLiveFixture(t)
	out, err := f.run(t, "answer", "answer", 20*time.Second)
	if err != nil {
		t.Fatalf("AC7: want exit 0: %v\n%s", err, out)
	}
	for _, want := range []string{"live performer: pass: hook recorded session fake-session", "live reviewer: pass", "summary: 2 pass, 0 fail"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC4/AC5: missing %q in\n%s", want, out)
		}
	}
	list, _ := exec.Command("git", "-C", f.repo, "worktree", "list").Output()
	if strings.Count(strings.TrimSpace(string(list)), "\n") != 0 {
		t.Errorf("AC5: the throwaway worktree was left behind:\n%s", list)
	}
	logs, _ := filepath.Glob(filepath.Join(f.repo, ".satelle", "runtime", "logs", "probe-*.log"))
	if len(logs) != 1 {
		t.Fatalf("AC5: want one probe log, got %v", logs)
	}
	if b, _ := os.ReadFile(logs[0]); !strings.Contains(string(b), `"result":"SATELLE-PROBE `) {
		t.Errorf("AC5: the log lacks the nonce line: %s", b)
	}
	if records, _ := filepath.Glob(filepath.Join(f.repo, ".satelle", "runtime", "probes", "*.json")); len(records) != 0 {
		t.Errorf("AC5: probe records left behind: %v", records)
	}
}

// AC4, AC5, AC6: a performer whose hook recorded no session fails; a
// reviewer that exits 75 with SATELLE-WAIT is unavailable, not a fail.
func TestDoctorAgentsLiveNoHookAndQuota(t *testing.T) {
	f := newLiveFixture(t)
	out, err := f.run(t, "nohook", "quota", 20*time.Second)
	t.Log(out)
	if !errors.Is(err, agentcheck.ErrFailed) {
		t.Fatalf("AC7: want a failure: %v\n%s", err, out)
	}
	if !strings.Contains(out, "live performer: fail: the claude hook recorded no session for the probe") {
		t.Errorf("AC5: %s", out)
	}
	if !strings.Contains(out, "live reviewer: unavailable (quota) until 2026-12-18T01:00:00Z") ||
		!strings.HasSuffix(agentLine(out, "gemini"), " unavailable (quota) until 2026-12-18T01:00:00Z") {
		t.Errorf("AC4: quota:\n%s", out)
	}
	if !strings.Contains(out, "summary: 0 pass, 1 fail, 1 unavailable, 0 unused") || !strings.Contains(out, "fail: claude leaves without an agent: delivery/code") {
		t.Errorf("AC7: %s", out)
	}
}

func agentLine(out, agent string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "agent "+agent+" ") {
			return l
		}
	}
	return ""
}

// AC6: a launch that outlives its timeout is reported "timeout after D"
// and its whole process group is killed; a wrong answer and a non-zero
// exit say which, show the last 20 lines and give the fix; a program that
// prints another CLI's identity fails before any launch.
func TestDoctorAgentsLiveFailures(t *testing.T) {
	f := newLiveFixture(t)
	f.pol.Agents["cursor"] = kernel.Agent{Harness: "cursor", Family: "x", Launch: []string{"cursor-agent", "-p", "{prompt}"}}
	f.pol.Rosters["screener"] = []string{"cursor"}
	start := time.Now()
	out, err := f.run(t, "sleep", "wrong", 2*time.Second)
	t.Log(out)
	if !errors.Is(err, agentcheck.ErrFailed) {
		t.Fatalf("AC7: %v\n%s", err, out)
	}
	if testutil.Overran(time.Since(start), 15*time.Second) {
		t.Errorf("AC6: the timeout did not bound the probe (%s)", time.Since(start))
	}
	gone(t, filepath.Join(f.pids, "performer"))
	for _, want := range []string{
		"live performer: fail: timeout after 2s; fix: sign in with claude auth login, or check the model and flags in agents.claude.launch",
		"live reviewer: fail: wrong answer; fix: sign in with agy login, or check the model and flags in agents.gemini.launch",
		"| hello there",
		"found cursor-agent at " + filepath.Join(f.bin, "cursor-agent") + ", which is not cursor",
		"fail: cursor leaves without an agent: roster:screener",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC6: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "live reviewer: fail: could not start") || strings.Count(out, "live ") != 2 {
		t.Errorf("AC6: cursor must not be launched:\n%s", out)
	}

	out, _ = f.run(t, "fail", "sleep", 2*time.Second)
	gone(t, filepath.Join(f.pids, "reviewer"))
	for _, want := range []string{"live performer: fail: exit 3", "last 20 lines of output:", "| please run /login", "live reviewer: fail: timeout after 2s"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC6: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "| noise 10\n") {
		t.Errorf("AC6: more than the last 20 lines:\n%s", out)
	}
}

// AC5: two performer probes run at once (Check runs agents concurrently):
// each gets its own throwaway worktree, both are removed afterwards, and a
// worktree of the control checkout that is not the probes' (here one whose
// directory is gone) is left alone, so no blanket prune runs. A performer
// whose harness has no hook in this build (grok) is reported "unverified:
// no hook for grok" and the nonce alone decides.
func TestDoctorAgentsLiveConcurrentPerformers(t *testing.T) {
	f := newLiveFixture(t)
	grok := "#!/bin/sh\ncase \"$1\" in --version) echo 'grok 2.0.21 (x) [unified]'; exit 0;; esac\n[ -f .git ] || { echo 'not in a worktree'; exit 9; }\nprintf '%s\\n' \"${2##*: }\"\n"
	if err := os.WriteFile(filepath.Join(f.bin, "grok"), []byte(grok), 0o755); err != nil {
		t.Fatal(err)
	}
	f.pol.Agents["grokperf"] = kernel.Agent{Harness: "grok", Family: "xai", Launch: []string{"grok", "-p", "{prompt}"}}
	f.pol.Workflows["side"] = kernel.Flow{Start: "code", Stations: map[string]kernel.Station{
		"code": {Agent: "grokperf", Worktree: true, Next: "done"}, "done": {Terminal: true}}}
	other := filepath.Join(testutil.TempDir(t), "other")
	if out, err := exec.Command("git", "-C", f.repo, "worktree", "add", "-q", "--detach", other, "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v %s", err, out)
	}
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	out, err := f.run(t, "answer", "answer", 20*time.Second)
	if err != nil {
		t.Fatalf("AC7: want exit 0: %v\n%s", err, out)
	}
	for _, want := range []string{"live performer: pass: hook recorded session fake-session", "live performer: pass: unverified: no hook for grok", "summary: 3 pass, 0 fail"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC5: missing %q in\n%s", want, out)
		}
	}
	list, _ := exec.Command("git", "-C", f.repo, "worktree", "list", "--porcelain").Output()
	if strings.Contains(string(list), "probe-") {
		t.Errorf("AC5: a probe worktree was left behind:\n%s", list)
	}
	if !strings.Contains(string(list), other) {
		t.Errorf("AC5: an unrelated worktree was pruned:\n%s", list)
	}
}
