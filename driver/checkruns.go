package driver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const (
	DefaultCheckEvery = 5 * time.Minute
	ghCallTimeout     = 2 * time.Minute
	maxFailingTests   = 20
)

type checkWatch struct {
	running bool
	at      time.Time
	ghDown  string
}

type ghRun struct {
	DatabaseID int64  `json:"databaseId"`
	Attempt    int    `json:"attempt"`
	Conclusion string `json:"conclusion"`
	HeadSha    string `json:"headSha"`
	URL        string `json:"url"`
}

type ghPull struct {
	Number      int    `json:"number"`
	HeadRefName string `json:"headRefName"`
}

type checkTarget struct {
	branch string
	pull   int
}

var failLine = regexp.MustCompile(`--- FAIL: (\S+)`)

func (d *Driver) watchChecks(ctx context.Context, pol *policy.Policy) {
	if len(checkedMembers(pol)) == 0 || !d.Primary() {
		return
	}
	now := time.Now()
	d.mu.Lock()
	if d.checkRuns.running || d.draining || ctx.Err() != nil || !d.checkRuns.at.IsZero() && now.Sub(d.checkRuns.at) < cmp.Or(d.CheckEvery, DefaultCheckEvery) {
		d.mu.Unlock()
		return
	}
	d.checkRuns.running, d.checkRuns.at = true, now
	d.mu.Unlock()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			d.mu.Lock()
			d.checkRuns.running = false
			d.mu.Unlock()
		}()
		d.recordCheckRuns(ctx, pol)
	}()
}

func checkedMembers(pol *policy.Policy) []string {
	var out []string
	for _, name := range sortedKeys(pol.Members) {
		if _, ok := pol.Members[name].GitHubRepo(); ok && len(pol.Members[name].Checks) > 0 {
			out = append(out, name)
		}
	}
	return out
}

func sortedKeys(m map[string]kernel.Member) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (d *Driver) recordCheckRuns(ctx context.Context, pol *policy.Policy) {
	members := checkedMembers(pol)
	if len(members) == 0 {
		return
	}
	if _, err := d.gh(ctx, "auth", "status"); err != nil {
		d.ghUnavailable(fmt.Sprintf("gh is not signed in on this host (%s): the GitHub check runs of %s are not read until it is",
			err, strings.Join(members, ", ")))
		return
	}
	d.ghAvailable()
	for _, name := range members {
		if ctx.Err() != nil || !d.Primary() {
			return
		}
		if !d.recordMemberChecks(ctx, name, pol.Members[name]) {
			return
		}
	}
}

func (d *Driver) recordMemberChecks(ctx context.Context, name string, m kernel.Member) bool {
	repo, _ := m.GitHubRepo()
	targets := []checkTarget{{branch: cmp.Or(m.Main, "main")}}
	var pulls []ghPull
	out, err := d.gh(ctx, "pr", "list", "--repo", repo, "--state", "open", "--limit", "100", "--json", "number,headRefName")
	pullsRead := err == nil && json.Unmarshal(out, &pulls) == nil
	if !pullsRead {
		d.logf("check: %s: open pull requests of %s not read: %v", name, repo, cmp.Or(err, errors.New("unreadable gh output")))
	}
	for _, p := range pulls {
		if p.HeadRefName != "" {
			targets = append(targets, checkTarget{branch: p.HeadRefName, pull: p.Number})
		}
	}
	for _, workflow := range m.Checks {
		for _, t := range targets {
			if ctx.Err() != nil {
				return false
			}
			rec, ok := d.latestCheckRun(ctx, name, repo, workflow, t)
			if !ok {
				continue
			}
			if !d.recordCheckRun(ctx, rec) {
				return false
			}
		}
	}
	if !pullsRead {
		return true
	}
	s, err := d.Factory.Snapshot()
	if err != nil {
		return true
	}
	for _, f := range s.CheckFailures() {
		if f.Member != name || f.Pull == 0 || slices.ContainsFunc(pulls, func(p ghPull) bool { return p.HeadRefName == f.Branch }) {
			continue
		}
		closed := f
		closed.Conclusion, closed.Failing, closed.At = factory.CheckClosed, nil, ""
		if !d.recordCheckRun(ctx, closed) {
			return false
		}
	}
	return true
}

func (d *Driver) latestCheckRun(ctx context.Context, member, repo, workflow string, t checkTarget) (factory.CheckRun, bool) {
	out, err := d.gh(ctx, "run", "list", "--repo", repo, "--workflow", workflow, "--branch", t.branch, "--status", "completed",
		"--limit", "1", "--json", "databaseId,attempt,conclusion,headSha,url")
	var runs []ghRun
	if err != nil || json.Unmarshal(out, &runs) != nil {
		d.logf("check: %s: runs of %s on %s not read: %v", member, workflow, t.branch, cmp.Or(err, errors.New("unreadable gh output")))
		return factory.CheckRun{}, false
	}
	if len(runs) == 0 || runs[0].DatabaseID <= 0 {
		return factory.CheckRun{}, false
	}
	r := runs[0]
	rec := factory.CheckRun{Member: member, Workflow: workflow, Branch: t.branch, Pull: t.pull, Repo: repo, Run: r.DatabaseID,
		Attempt: r.Attempt, URL: r.URL, Commit: r.HeadSha, Conclusion: r.Conclusion}
	return rec, rec.Failed() || rec.Passed()
}

func (d *Driver) recordCheckRun(ctx context.Context, rec factory.CheckRun) bool {
	s, err := d.Factory.Snapshot()
	if err != nil {
		return true
	}
	latest, known := s.LatestCheckRun(rec.Member, rec.Workflow, rec.Branch)
	if known && latest.Same(rec) || !rec.Failed() && (!known || !latest.Failed()) {
		return true
	}
	if rec.Failed() {
		rec.Failing = d.failingTests(ctx, rec.Repo, rec.Run)
	}
	wrote, err := d.primaryLedger().RecordCheckRun(rec)
	switch {
	case d.noteHub(err):
		return false
	case d.fencedOut(err):
		return false
	case err != nil:
		d.logf("check: %s: %s run %d not recorded: %v", rec.Member, rec.Workflow, rec.Run, err)
	case wrote && rec.Failed():
		d.logf("andon: check: %s", rec.Line())
	case wrote:
		d.logf("check: %s on %s is no longer failing (%s, run %d)", rec.Workflow, rec.Where(), rec.Conclusion, rec.Run)
	}
	return true
}

func (d *Driver) failingTests(ctx context.Context, repo string, run int64) []string {
	out, err := d.gh(ctx, "run", "view", fmt.Sprint(run), "--repo", repo, "--log-failed")
	if err != nil {
		return nil
	}
	var tests []string
	for _, m := range failLine.FindAllSubmatch(out, -1) {
		if name := string(m[1]); !slices.Contains(tests, name) {
			tests = append(tests, name)
		}
		if len(tests) == maxFailingTests {
			break
		}
	}
	return tests
}

func (d *Driver) gh(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ghCallTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmp.Or(d.GH, "gh"), args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(errOut.String()), "\n"); line != "" {
			return nil, fmt.Errorf("%w: %s", err, line)
		}
		return nil, err
	}
	return out.Bytes(), nil
}

func (d *Driver) ghUnavailable(why string) {
	d.mu.Lock()
	said := d.checkRuns.ghDown != ""
	d.checkRuns.ghDown = why
	d.mu.Unlock()
	if !said {
		d.logf("check: %s", why)
	}
}

func (d *Driver) ghAvailable() {
	d.mu.Lock()
	was := d.checkRuns.ghDown != ""
	d.checkRuns.ghDown = ""
	d.mu.Unlock()
	if was {
		d.logf("check: gh is signed in again: the GitHub check runs are read")
	}
}
