package driver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

const (
	PRCommand       = "pr"
	ApprovalContext = "satelle/approval"
)

type prRun struct {
	control, remote string
	pol             *policy.Policy
	ledger          interface {
		PutBlob([]byte) (string, error)
		RecordPullRequest(id string, pr factory.PullRequest) error
	}
	logf   func(string, ...any)
	fenced func(error) bool
}

func (r prRun) run(ctx context.Context, story *factory.Item, pr factory.PullRequest, body string, env []string) bool {
	command := strings.TrimSpace(r.pol.Members[story.Member].Commands[PRCommand])
	if command == "" {
		return true
	}
	checkout, _, err := trainPlace(r.control, story.Member)
	if err != nil {
		r.logf("%s: pr command not run: %v", story.ID, err)
		return true
	}
	dir, err := os.MkdirTemp("", "satelle-pr-")
	if err != nil {
		r.logf("%s: pr command not run: %v", story.ID, err)
		return true
	}
	defer os.RemoveAll(dir)
	bodyFile := filepath.Join(dir, "body.md")
	if err := os.WriteFile(bodyFile, []byte(body), 0o600); err != nil {
		r.logf("%s: pr command not run: %v", story.ID, err)
		return true
	}
	if pr.Body, err = r.ledger.PutBlob([]byte(body)); err != nil {
		r.logf("%s: pr body not stored: %v", story.ID, err)
		return !r.refused(err)
	}
	main := cmp.Or(r.pol.Members[story.Member].Main, "main")
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	if policy.UsesScripts(command) {
		scripts, err := policy.MaterialiseScripts(r.control, r.pol.Revision)
		if err != nil {
			r.logf("%s: pr command not run: %v", story.ID, err)
			return true
		}
		defer scripts.Remove()
		cmd = exec.CommandContext(ctx, "sh", "-c", strings.ReplaceAll(command, policy.ScriptsPlaceholder, shellQuote(scripts.Dir)))
		env = append(env, scripts.Env())
	}
	cmd.Dir = checkout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var base []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SATELLE_") && !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			base = append(base, kv)
		}
	}
	cmd.Env = append(base, "SATELLE_PR_ACTION="+pr.Action, "SATELLE_ITEM="+story.ID, "SATELLE_SHA="+pr.Revision,
		"SATELLE_BRANCH="+pr.Branch, "SATELLE_MAIN="+main, "SATELLE_REMOTE="+cmp.Or(r.remote, "origin"),
		"SATELLE_PR_TITLE="+story.ID+": "+story.Fields["title"], "SATELLE_PR_BODY="+bodyFile)
	cmd.Env = append(cmd.Env, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(runErr, &exit):
		pr.Exit = exit.ExitCode()
	case runErr != nil:
		pr.Exit = -1
	}
	pr.Output, _ = r.ledger.PutBlob(out.Bytes())
	r.logf("%s: pr command %s on %s: %s", story.ID, pr.Action, short(pr.Revision), landOutcome(runErr))
	if err := r.ledger.RecordPullRequest(story.ID, pr); err != nil {
		r.logf("%s: pr record: %v", story.ID, err)
		return !r.refused(err)
	}
	return true
}

func (r prRun) refused(err error) bool {
	return r.fenced != nil && r.fenced(err)
}

func (d *Driver) prRunner(pol *policy.Policy) prRun {
	return prRun{control: d.Control, pol: pol, ledger: d.primaryLedger(), logf: d.logf, fenced: d.fencedOut}
}

func (d *Driver) openPullRequests(ctx context.Context, s *factory.State, pol *policy.Policy) {
	for _, id := range s.PullRequestsDue() {
		if ctx.Err() != nil || !d.Primary() {
			return
		}
		it := s.Items[id]
		if strings.TrimSpace(pol.Members[it.Member].Commands[PRCommand]) == "" {
			continue
		}
		if !d.startPullRequest(id) {
			continue
		}
		recorded := true
		if cur, err := d.Factory.Snapshot(); err == nil {
			if rec, due := cur.PullRequestDue(id); due {
				recorded = d.openPullRequest(ctx, pol, cur.Items[id], rec)
			}
		}
		d.finishPullRequest(id)
		if !recorded {
			return
		}
	}
}

func (d *Driver) startPullRequest(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.opening[id] {
		return false
	}
	if d.opening == nil {
		d.opening = map[string]bool{}
	}
	d.opening[id] = true
	return true
}

func (d *Driver) finishPullRequest(id string) {
	d.mu.Lock()
	delete(d.opening, id)
	d.mu.Unlock()
}

func (d *Driver) openPullRequest(ctx context.Context, pol *policy.Policy, it *factory.Item, rec factory.ApprovalRecord) bool {
	desc := fmt.Sprintf("approved by %s (%s) at level %s", rec.Approver, rec.Family, cmp.Or(rec.Level, "none"))
	if rec.Action == factory.ActionAndon {
		desc = fmt.Sprintf("approved by a person's answer at level %s after %s (%s)", cmp.Or(rec.Level, "none"), rec.Approver, rec.Family)
	}
	return d.prRunner(pol).run(ctx, it, factory.PullRequest{Action: "open", Revision: rec.Revision, Branch: it.Git.Branch, Approval: rec.Sequence},
		factory.ApprovalBody(it, rec), []string{"SATELLE_STATUS_CONTEXT=" + ApprovalContext, "SATELLE_STATUS_STATE=success",
			"SATELLE_STATUS_DESCRIPTION=" + desc})
}

func (x *step) closePullRequests(landed string) {
	s, err := x.t.snapshot()
	if err != nil {
		return
	}
	r := prRun{control: x.t.Control, remote: x.t.remote(), pol: x.pol, ledger: x.t.ledger(), logf: x.t.logf, fenced: factory.DriverFenced}
	for _, id := range x.it.Train.Stories {
		story := s.Items[id]
		if story == nil || story.Git == nil {
			continue
		}
		opened := false
		for _, pr := range s.PullRequests(id) {
			if pr.Action == "open" && pr.Exit == 0 {
				opened = true
			}
		}
		if !opened {
			continue
		}
		body := fmt.Sprintf("Landed through candidate %s: main %s holds the approved revision %s.\n", x.it.ID, landed, x.it.Train.Revisions[id])
		if !r.run(x.ctx, story, factory.PullRequest{Action: "close", Revision: x.it.Train.Revisions[id], Branch: story.Git.Branch,
			Candidate: x.it.ID, Landed: landed}, body, []string{"SATELLE_CANDIDATE=" + x.it.ID, "SATELLE_LANDED=" + landed}) {
			return
		}
	}
}
