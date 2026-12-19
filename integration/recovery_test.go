package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const recoveryWorkflow = `name = "recovery"
kind = "story"
prefix = "sto"
version = 1
recovery = true
start = "code"

[stations]
verify = { gates = ["unit"], next = "review" }
review = { gates = ["review"], next = "present" }
present = { terminal = true }

[stations.code]
role = "developer"
task = "code"
risk = "medium"
skill = "coder"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**"]
commands = ["unit"]
gates = ["scope"]
return = "code"
rounds = 2
next = "verify"
`

const recoveryPR = `#!/bin/sh
env | grep '^SATELLE_' | sort > %s/pr-$SATELLE_ITEM
echo "opened a pull request for $SATELLE_BRANCH at $SATELLE_SHA"
`

func recoveryRepo(t *testing.T) (*driverFixture, string) {
	t.Helper()
	prDir := testutil.TempDir(t)
	pr := filepath.Join(prDir, "pr.sh")
	writeFile(t, pr, fmt.Sprintf(recoveryPR, prDir))
	if err := os.Chmod(pr, 0o755); err != nil {
		t.Fatal(err)
	}
	x := driverRepoTuned(t, false, func(project string) {
		writeFile(t, filepath.Join(project, "workflows", "recovery.toml"), recoveryWorkflow)
		toml := filepath.Join(project, "satelle.toml")
		b, err := os.ReadFile(toml)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.Replace(string(b), `origin = "git@example.com:app.git"`, "origin = \"git@example.com:app.git\"\ndefault_workflow = \"delivery\"", 1)
		s = strings.Replace(s, "[driver]", fmt.Sprintf("pr = %q\n\n[driver]", pr), 1)
		writeFile(t, toml, s)
	})
	return x, prDir
}

type recoveryRun struct {
	cmd  *exec.Cmd
	out  *syncBuffer
	done chan struct{}
	err  error
}

func (o *outageMachine) recover(t *testing.T, id string) *recoveryRun {
	t.Helper()
	cmd := exec.Command(o.bin, "serve", "--recovery", id, "--recovery-poll", "200ms")
	cmd.Dir, cmd.Env = o.dir, commandEnv(t, o.env...)
	r := &recoveryRun{cmd: cmd, out: &syncBuffer{}, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = r.out, r.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { r.err = cmd.Wait(); close(r.done) }()
	t.Cleanup(func() {
		if !ended(r.done) {
			_ = cmd.Process.Kill()
			<-r.done
		}
	})
	return r
}

func (o *outageMachine) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(o.bin, args...)
	cmd.Dir, cmd.Env = o.dir, commandEnv(t, o.env...)
	out, err := cmd.CombinedOutput()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func (o *outageMachine) stopFactory(t *testing.T) *factory.StoppedSpell {
	t.Helper()
	o.front.down.Store(true)
	runtime := filepath.Join(o.dir, ".satelle", "runtime")
	for range 10 {
		o.offlineSweep(t)
		if sp := driver.StoppedSpellIn(runtime); sp != nil {
			return sp
		}
		o.clock.pass(time.Minute)
	}
	t.Fatalf("the alarm never published the stopped factory\n%s", o.log.String())
	return nil
}

var recoveryRequestID = regexp.MustCompile(`REQUEST (rcv_[0-9a-z]+)`)

func TestAC4RecoveryIsRefusedWhileTheFactoryIsNotStoppedNamingTheAlarmsCondition(t *testing.T) {
	t.Parallel()
	x, _ := recoveryRepo(t)
	j := joinedHubOver(t, x)
	m := j.outageMachine(t, "machine-a")
	id := j.x.story(t, "recover the hub", "work")
	if err := m.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	code, out := m.run(t, "serve", "--recovery", id)
	if code != 2 || !strings.Contains(out, "the factory is not stopped") || !strings.Contains(out, "no hub command has succeeded for 2m0s") ||
		!strings.Contains(out, "runtime/"+driver.StoppedFile) {
		t.Fatalf("AC4: satelle serve --recovery on a moving factory exited %d:\n%s", code, out)
	}
	if _, ok, _ := driver.LoadRecovery(filepath.Join(m.dir, ".satelle", "runtime"), id); ok {
		t.Fatal("AC4: a refused recovery raised a request")
	}
}

func TestAC5RecoveryRunsAStoryWithoutTheHubToAPullRequestTheOwnerMergesAndIsRecordedDoneWhenTheHubAnswers(t *testing.T) {
	t.Parallel()
	x, prDir := recoveryRepo(t)
	j := joinedHubOver(t, x)
	m := j.outageMachine(t, "machine-a")
	id := j.x.story(t, "recover the hub", "work")
	writeFile(t, filepath.Join(j.x.agentDir, "review-"+id), "approve")
	if err := m.store.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(m.dir, ".satelle", "runtime")
	before := len(j.state(t).Events)

	sp := m.stopFactory(t)
	code, out := m.run(t, "serve", "--recovery", id)
	match := recoveryRequestID.FindStringSubmatch(out)
	if code != 0 || match == nil || !strings.Contains(out, "satelle answer "+match[1]+" approve") || !strings.Contains(out, sp.Since) {
		t.Fatalf("AC1: the first satelle serve --recovery did not raise the recovery request for the owner (exit %d):\n%s", code, out)
	}
	req := match[1]
	if code, out := m.run(t, "serve", "--recovery", id); code != 2 || !strings.Contains(out, "satelle answer "+req+" approve") {
		t.Fatalf("AC1: an unapproved recovery ran (exit %d):\n%s", code, out)
	}
	owner := *j.x.c
	owner.env = m.env
	owner.expectTTY(0, m.dir, "answer", req, "approve")

	run := m.recover(t, id)
	within(t, 90*time.Second, "the recovery's merge request", run.out.String, func() bool {
		rec, _, _ := driver.LoadRecovery(runtime, id)
		return rec.Merge != nil
	})
	rec, _, err := driver.LoadRecovery(runtime, id)
	if err != nil {
		t.Fatal(err)
	}
	stations := []string{}
	for _, c := range append(append([]factory.CheckResult{}, rec.Checks...), rec.Reviews...) {
		stations = append(stations, c.Gate+"="+c.Result)
	}
	if len(rec.Sessions) != 1 || rec.Sessions[0].Agent != "claude" || rec.Sessions[0].Revision != rec.Revision ||
		strings.Join(stations, " ") != "scope=pass unit=pass review=pass" || rec.Reviews[0].Reviews[0].Family != "xai" {
		t.Fatalf("AC1: the recovery did not run code, verify and review by another family: sessions %+v, gates %v\n%s", rec.Sessions, stations, run.out.String())
	}
	prompt, err := os.ReadFile(filepath.Join(j.x.agentDir, "recovery-prompt-"+id+"-recovery-1.txt"))
	if err != nil || !strings.Contains(string(prompt), "local recovery lease") || !strings.Contains(string(prompt), "approved by "+j.owner) {
		t.Fatalf("AC1: the recovery session was not told it runs under a local lease approved by the owner: %v\n%s", err, prompt)
	}
	session := id + "-recovery-1"
	agentEnv, err := os.ReadFile(filepath.Join(j.x.agentDir, "recovery-env-"+session))
	if err != nil || !strings.Contains(string(agentEnv), "SATELLE_ITEM="+id+"\n") || !strings.Contains(string(agentEnv), "SATELLE_AGENT=claude\n") {
		t.Fatalf("AC1: the recovery session does not run as its agent under the item: %v\n%s", err, agentEnv)
	}
	if served, err := os.ReadFile(filepath.Join(j.x.agentDir, "recovery-serve-"+session)); err != nil || !strings.Contains(string(served), "exit ") || !strings.Contains(string(served), "not an agent's act") {
		t.Fatalf("AC1: the recovery agent ran satelle serve --recovery with the host person's authority: %v\n%s", err, served)
	}
	pr, err := os.ReadFile(filepath.Join(prDir, "pr-"+id))
	if err != nil || !strings.Contains(string(pr), "SATELLE_BRANCH="+driver.RecoveryBranch(id)) || !strings.Contains(string(pr), "SATELLE_PR_ACTION=open") ||
		!strings.Contains(string(pr), "SATELLE_SHA="+rec.Revision) {
		t.Fatalf("AC1: the present station did not open the pull request for %s: %v\n%s", driver.RecoveryBranch(id), err, pr)
	}
	origin := filepath.Join(filepath.Dir(j.x.repo), "origin.git")
	if got := strings.TrimSpace(git(t, origin, "rev-parse", "refs/heads/"+driver.RecoveryBranch(id))); got != rec.Revision {
		t.Fatalf("AC1: the recovery branch on the remote is %q, want the reviewed %s", got, rec.Revision)
	}

	logged := run.out.String()
	if n := strings.Count(logged, "REQUEST "+rec.Merge.ID); n != 1 || !strings.Contains(logged, "Merge the recovery pull request of "+id) ||
		!strings.Contains(logged, "evidence: check unit: pass") || !strings.Contains(logged, "evidence: review review: pass by grok (xai)") {
		t.Fatalf("AC2: the owner was not asked once to merge, with the review and check evidence (%d requests):\n%s", n, logged)
	}
	if ok := gitAncestor(t, origin, rec.Revision, "main"); ok {
		t.Fatal("AC2: the recovery was merged before the owner merged it")
	}
	if ended(run.done) {
		t.Fatalf("AC2: the recovery ended before the owner merged:\n%s", run.out.String())
	}

	merger := filepath.Join(testutil.TempDir(t), "owner")
	git(t, filepath.Dir(merger), "clone", "-q", origin, merger)
	git(t, merger, "fetch", "-q", "origin", driver.RecoveryBranch(id))
	git(t, merger, "-c", "user.name=Owner", "-c", "user.email=owner@example.com", "-c", "commit.gpgsign=false", "merge", "-q", "--no-ff", "-m", "merge recovery", "FETCH_HEAD")
	git(t, merger, "push", "-q", "origin", "main")
	merged := strings.TrimSpace(git(t, merger, "rev-parse", "HEAD"))
	within(t, 30*time.Second, "the merge seen by the recovery", run.out.String, func() bool {
		rec, _, _ := driver.LoadRecovery(runtime, id)
		return rec.Merged != ""
	})
	within(t, 30*time.Second, "the recovery waiting for the hub", run.out.String, func() bool {
		return strings.Count(run.out.String(), "waiting for the hub to record the recovery") >= 2
	})
	if s := j.state(t); s.Items[id].Done || len(s.Events) != before {
		t.Fatalf("AC5: the hub recorded %d events while it was down", len(s.Events)-before)
	}

	m.front.down.Store(false)
	select {
	case <-run.done:
	case <-time.After(60 * time.Second):
		t.Fatalf("AC3: the recovery did not end once the hub answered:\n%s", run.out.String())
	}
	if run.err != nil {
		t.Fatalf("AC3: satelle serve --recovery: %v\n%s", run.err, run.out.String())
	}
	s := j.state(t)
	it := s.Items[id]
	if !it.Done || it.Revision != merged {
		t.Fatalf("AC3: %s is not done at the merge %s: done %v at %s\n%s", id, merged, it.Done, it.Revision, run.out.String())
	}
	recovered := hubEvents(s, id, factory.OpStoryRecovered)
	done := hubEvents(s, id, factory.OpStoryDone)
	if len(recovered) != 1 || len(done) != 1 || recovered[0].Actor != m.principal {
		t.Fatalf("AC3: want one %s by %s and one %s, got %+v and %+v", factory.OpStoryRecovered, m.principal, factory.OpStoryDone, recovered, done)
	}
	var at factory.Recovery
	if err := json.Unmarshal([]byte(recovered[0].Evidence), &at); err != nil {
		t.Fatal(err)
	}
	if at.Merged != merged || len(at.Sessions) != 1 || len(at.Checks) != 2 || len(at.Reviews) != 1 || at.Request.Approver != j.owner ||
		at.PullRequest == nil || at.Merge == nil || at.Revision != rec.Revision {
		t.Fatalf("AC3: the recorded recovery lacks its sessions, gate results, review or merge: %+v", at)
	}
	for _, sum := range at.Blobs() {
		if _, err := j.f.Blob(sum); err != nil {
			t.Fatalf("AC3: the hub does not hold the recovery's evidence %s: %v", sum, err)
		}
	}
	attempt := at.Reviews[0].Reviews[0]
	reviewerPrompt, _ := j.f.Blob(attempt.Prompt)
	reviewed, _ := j.f.Blob(attempt.Context)
	for _, check := range []string{"Check scope: pass", "Check unit: pass"} {
		if !strings.Contains(string(reviewerPrompt)+string(reviewed), check) {
			t.Fatalf("AC1: the reviewer was not given %q from the stations before review:\n%s\n%s", check, reviewerPrompt, reviewed)
		}
	}
	var evidence map[string]string
	if err := json.Unmarshal([]byte(done[0].Evidence), &evidence); err != nil || evidence["origin"] != factory.OriginRecovery || evidence["revision"] != merged {
		t.Fatalf("AC3: the done event does not name the recovery at the merge: %s", done[0].Evidence)
	}
	for _, e := range s.Events[before:] {
		if e.Subject == id && e.ActorKind == "person" {
			t.Fatalf("AC3: the owner typed %s for the recovery", e.Operation)
		}
	}
}

func gitAncestor(t *testing.T, repo, a, b string) bool {
	t.Helper()
	return fixtureCommand(t, "git", "-C", repo, "merge-base", "--is-ancestor", a, b).Run() == nil
}
