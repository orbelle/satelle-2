package driver

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const (
	RecoveryDirName   = "recovery"
	RecoveryFile      = "recovery.json"
	RecoveryPoll      = 30 * time.Second
	RecoveryBranchRef = "recovery/"
)

var (
	ErrNotStopped         = errors.New("the factory is not stopped")
	ErrRecoveryUnapproved = errors.New("the recovery request is not approved")
)

type RecoveryLedger interface {
	Snapshot() (*factory.State, error)
	Reach() error
	RecordRecovery(actor, id string, r factory.Recovery, blob func(string) ([]byte, error)) (*factory.Item, error)
}

type Recovery struct {
	Ledger  RecoveryLedger
	Control string
	Item    string
	Actor   string
	Bin     string
	Origin  string
	Log     io.Writer
	Poll    time.Duration
	Judge   judge.Runner
}

func RecoveryRuntime(control string) string { return filepath.Join(control, ".satelle", "runtime") }

func RecoveryDir(runtime, id string) string { return filepath.Join(runtime, RecoveryDirName, id) }

func RecoveryBranch(id string) string { return RecoveryBranchRef + id }

func StoppedCondition() string {
	return fmt.Sprintf("the factory is stopped when no hub command has succeeded for %s, the driver lost and re-claimed its lease %d times in %s, "+
		"or a session stopped at its cached lease expiry (satelle serve publishes it in runtime/%s)",
		StoppedHubSilence, StoppedChurnCount, StoppedChurnWindow, StoppedFile)
}

func LoadRecovery(runtime, id string) (factory.Recovery, bool, error) {
	var rec factory.Recovery
	b, err := os.ReadFile(filepath.Join(RecoveryDir(runtime, id), RecoveryFile))
	if errors.Is(err, os.ErrNotExist) {
		return rec, false, nil
	}
	if err != nil {
		return rec, false, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, false, fmt.Errorf("%s: %w", filepath.Join(RecoveryDir(runtime, id), RecoveryFile), err)
	}
	return rec, true, nil
}

func saveRecovery(runtime string, rec factory.Recovery) error {
	dir := RecoveryDir(runtime, rec.Story)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+RecoveryFile+"."+rand.Text())
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, RecoveryFile))
}

func RecoveryRequests(runtime string) ([]factory.Recovery, error) {
	dirs, err := os.ReadDir(filepath.Join(runtime, RecoveryDirName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []factory.Recovery
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		rec, ok, err := LoadRecovery(runtime, d.Name())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

func recoveryWorkflow(p *policy.Policy) (string, kernel.Flow, error) {
	var names []string
	for name, f := range p.Workflows {
		if f.Recovery {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	switch len(names) {
	case 0:
		return "", kernel.Flow{}, fmt.Errorf("the applied policy %s declares no recovery workflow (recovery = true); satelle help workflows shows the recovery pack", short(p.Revision))
	case 1:
		return names[0], p.Workflows[names[0]], nil
	}
	return "", kernel.Flow{}, fmt.Errorf("the applied policy declares %d recovery workflows (%s); a factory declares one", len(names), strings.Join(names, ", "))
}

func RaiseRecovery(control string, s *factory.State, id string, now time.Time) (factory.Recovery, bool, error) {
	runtime := RecoveryRuntime(control)
	if rec, ok, err := LoadRecovery(runtime, id); err != nil || ok {
		return rec, false, err
	}
	sp := StoppedSpellIn(runtime)
	if sp == nil {
		return factory.Recovery{}, false, fmt.Errorf("%w: %s", ErrNotStopped, StoppedCondition())
	}
	it := s.Items[id]
	switch {
	case it == nil || it.Kind != factory.StoryKind:
		return factory.Recovery{}, false, fmt.Errorf("no story %s", id)
	case it.Done || it.Cancelled:
		return factory.Recovery{}, false, fmt.Errorf("%s is closed; a recovery builds open work", id)
	case s.Policy == nil:
		return factory.Recovery{}, false, errors.New("no policy is applied")
	}
	p, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return factory.Recovery{}, false, err
	}
	name, flow, err := recoveryWorkflow(p)
	if err != nil {
		return factory.Recovery{}, false, err
	}
	reqID := factory.RecoveryPrefix + strings.ToLower(rand.Text()[:8])
	question := fmt.Sprintf("The factory has been stopped since %s (%s). Run %s (%s) as a recovery story on this host, without the hub, through workflow %s, ending in a pull request the owner merges?",
		sp.Since, sp.Reason, id, it.Fields["title"], name)
	rec := factory.Recovery{Story: id, Member: it.Member, Workflow: name, Policy: p.Revision, Step: flow.Start, Spell: sp,
		Request: factory.RecoveryRequest{ID: reqID, Kind: "approval", Question: question, Raised: rfc3339(now),
			Evidence: []string{sp.Line(), "stopped work: " + sp.Stopped.String(), sp.Evidence.String()}}}
	return rec, true, saveRecovery(runtime, rec)
}

func ApproveRecovery(control, reqID, actor, answer string, auth kernel.Authority, now time.Time) (factory.Recovery, error) {
	runtime := RecoveryRuntime(control)
	recs, err := RecoveryRequests(runtime)
	if err != nil {
		return factory.Recovery{}, err
	}
	for _, rec := range recs {
		var req *factory.RecoveryRequest
		switch {
		case rec.Request.ID == reqID:
			req = &rec.Request
		case rec.Merge != nil && rec.Merge.ID == reqID:
			return rec, fmt.Errorf("%s asks the owner to merge the pull request of %s; merging it answers it, and nothing else does", reqID, rec.Story)
		default:
			continue
		}
		p, ok := auth[actor]
		switch {
		case !ok || !p.Person || !slices.Contains(p.Roles, factory.OwnerRole):
			return rec, fmt.Errorf("principal %q may not approve recovery request %s: it is the owner's act (a person with role %s)", actor, reqID, factory.OwnerRole)
		case answer != "approve":
			return rec, fmt.Errorf("recovery request %s is answered approve; remove %s to decline it", reqID, RecoveryDir(runtime, rec.Story))
		case req.Approver != "":
			return rec, fmt.Errorf("recovery request %s was approved by %s at %s", reqID, req.Approver, req.ApprovedAt)
		}
		req.Approver, req.ApprovedAt, req.Answer = actor, rfc3339(now), answer
		return rec, saveRecovery(runtime, rec)
	}
	return factory.Recovery{}, fmt.Errorf("no recovery request %s on this host", reqID)
}

type recoveryJournal struct {
	runtime string
	rec     factory.Recovery
	blobs   blobstore.FS
	lock    *os.File
}

func openJournal(runtime, id string) (*recoveryJournal, error) {
	rec, ok, err := LoadRecovery(runtime, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no recovery request for %s on this host", id)
	}
	dir := RecoveryDir(runtime, id)
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another satelle serve --recovery %s runs on this host", id)
	}
	return &recoveryJournal{runtime: runtime, rec: rec, blobs: blobstore.FS{Dir: filepath.Join(dir, "blobs")}, lock: lock}, nil
}

func (j *recoveryJournal) close() { j.lock.Close() }

func (j *recoveryJournal) save() error { return saveRecovery(j.runtime, j.rec) }

func (j *recoveryJournal) PutBlob(data []byte) (string, error) {
	sum := factory.BlobDigest(data)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := j.blobs.Put(ctx, bytes.NewReader(data), sum)
	return sum, err
}

func (j *recoveryJournal) Blob(sum string) ([]byte, error) {
	if !factory.ValidBlobDigest(sum) {
		return nil, fmt.Errorf("invalid blob digest %q", sum)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, err := j.blobs.Open(ctx, sum)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err == nil && factory.BlobDigest(data) != sum {
		err = fmt.Errorf("blob %s: digest mismatch", sum)
	}
	return data, err
}

func (j *recoveryJournal) RecordPullRequest(_ string, pr factory.PullRequest) error {
	j.rec.PullRequest = &pr
	return j.save()
}

func (r *Recovery) logf(format string, a ...any) {
	if r.Log != nil {
		fmt.Fprintf(r.Log, "satelle serve --recovery %s: %s\n", r.Item, fmt.Sprintf(format, a...))
	}
}

func (r *Recovery) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(cmp.Or(r.Poll, RecoveryPoll)):
		return nil
	}
}

func (r *Recovery) Run(ctx context.Context) error {
	runtime := RecoveryRuntime(r.Control)
	j, err := openJournal(runtime, r.Item)
	if err != nil {
		return err
	}
	defer j.close()
	if j.rec.Request.Approver == "" {
		return fmt.Errorf("%w: %s waits for the owner: satelle answer %s approve", ErrRecoveryUnapproved, j.rec.Request.ID, j.rec.Request.ID)
	}
	if len(j.rec.Sessions) == 0 && StoppedSpellIn(runtime) == nil {
		return fmt.Errorf("%w: %s", ErrNotStopped, StoppedCondition())
	}
	if j.rec.Recorded != "" {
		r.logf("recorded done at %s on %s", j.rec.Merged, j.rec.Recorded)
		return nil
	}
	s, err := r.Ledger.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[r.Item]
	if it == nil {
		return fmt.Errorf("no story %s in this host's replica", r.Item)
	}
	p, err := policy.Load(r.Control, j.rec.Policy)
	if err != nil {
		return err
	}
	flow, ok := p.Workflows[j.rec.Workflow]
	if !ok || !flow.Recovery {
		return fmt.Errorf("policy %s declares no recovery workflow %s", short(p.Revision), j.rec.Workflow)
	}
	if j.rec.Merge == nil {
		if err := r.build(ctx, j, s, p, flow, it); err != nil {
			return err
		}
		if err := r.present(ctx, j, p, flow, it); err != nil {
			return err
		}
	}
	if err := r.awaitMerge(ctx, j, p); err != nil {
		return err
	}
	return r.record(ctx, j)
}

func atStation(it *factory.Item, workflow, station string) *factory.Item {
	c := *it
	c.Workflow, c.Station = workflow, station
	c.Lease, c.Hold, c.CheckWait, c.Rejections = nil, nil, nil, nil
	return &c
}

func blocks(c factory.CheckResult) bool {
	return c.Result == "reject" && c.Mode != kernel.Observe
}

func (r *Recovery) build(ctx context.Context, j *recoveryJournal, s *factory.State, p *policy.Policy, flow kernel.Flow, it *factory.Item) error {
	start := flow.Stations[flow.Start]
	rounds := max(1, start.Rounds)
	for {
		if j.rec.Revision == "" {
			if err := r.code(ctx, j, s, p, flow, it); err != nil {
				return err
			}
		}
		station, err := r.gates(ctx, j, s, p, flow, it)
		if err != nil || station == "" {
			return err
		}
		rejections := 0
		for _, c := range slices.Concat(j.rec.Checks, j.rec.Reviews) {
			if blocks(c) {
				rejections++
			}
		}
		if len(j.rec.Sessions) > rounds {
			return fmt.Errorf("%s rejected the recovery at %s after %d sessions; the journal %s keeps the evidence", strings.Join(rejectedGates(j.rec), ", "),
				station, len(j.rec.Sessions), RecoveryDir(j.runtime, j.rec.Story))
		}
		r.logf("%s rejected revision %s at %s (%d findings); a new session reworks it", strings.Join(rejectedGates(j.rec), ", "), short(j.rec.Revision), station, rejections)
		j.rec.Step, j.rec.Revision = flow.Start, ""
		if err := j.save(); err != nil {
			return err
		}
	}
}

func rejectedGates(rec factory.Recovery) []string {
	var out []string
	for _, c := range slices.Concat(rec.Checks, rec.Reviews) {
		if blocks(c) && !slices.Contains(out, c.Gate) {
			out = append(out, c.Gate)
		}
	}
	return out
}

func (r *Recovery) worktree(p *policy.Policy, member string) (string, string, error) {
	checkout, root, err := trainPlace(r.Control, member)
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(root, r.Item+"-recovery")
	branch := RecoveryBranch(r.Item)
	if _, err := os.Stat(path); err == nil {
		if got := gitx.Branch(path); got != branch {
			return "", "", fmt.Errorf("%s exists on %q, not %s; move it aside", path, got, branch)
		}
		return checkout, path, nil
	}
	main := cmp.Or(p.Members[member].Main, "main")
	_, _ = gitx.Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":refs/remotes/origin/"+main)
	base := "refs/remotes/origin/" + main
	if !gitx.HasCommit(checkout, base) {
		base = main
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", "", err
	}
	if _, err := gitx.Run(checkout, "worktree", "add", "--quiet", "-b", branch, path, base); err != nil {
		return "", "", fmt.Errorf("the recovery worktree cannot be prepared: %w", err)
	}
	return checkout, path, nil
}

func (r *Recovery) code(ctx context.Context, j *recoveryJournal, s *factory.State, p *policy.Policy, flow kernel.Flow, it *factory.Item) error {
	st := flow.Stations[flow.Start]
	at := atStation(it, j.rec.Workflow, flow.Start)
	sel, _ := SelectItem(&p.Process, s, at, st, nil, Installed, nil)
	if sel.Chosen == "" {
		return fmt.Errorf("no agent can perform %s: %s", flow.Start, sel.Why)
	}
	_, path, err := r.worktree(p, it.Member)
	if err != nil {
		return err
	}
	if j.rec.Base == "" {
		if j.rec.Base, err = gitx.Run(path, "rev-parse", "HEAD"); err != nil {
			return err
		}
		j.rec.Branch = RecoveryBranch(r.Item)
	}
	before, err := gitx.Run(path, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	agent := memberAgent(p.Agents[sel.Chosen], it.Member)
	epoch := uint64(len(j.rec.Sessions) + 1)
	prompt := r.prompt(p, flow, at, j.rec, path)
	dir := RecoveryDir(j.runtime, r.Item)
	name := fmt.Sprintf("%s-recovery-%d", r.Item, epoch)
	contextPath, logPath := filepath.Join(dir, name+".md"), filepath.Join(dir, name+".log")
	if err := os.WriteFile(contextPath, []byte(prompt), 0o600); err != nil {
		return err
	}
	session := factory.RecoverySession{Agent: sel.Chosen, Family: agent.Family, Epoch: epoch, Started: rfc3339(time.Now()), Exit: -1}
	if session.Prompt, err = j.PutBlob([]byte(prompt)); err != nil {
		return err
	}
	vars := Vars{Session: name, Dir: path, Context: contextPath, Log: logPath, Model: agent.Model, Item: r.Item, Epoch: epoch}
	if slices.ContainsFunc(agent.Launch, func(a string) bool { return strings.Contains(a, "{settings}") }) {
		if vars.Settings, err = hook.LaunchSettings(r.Control, p, r.Origin); err != nil {
			return err
		}
	}
	env, err := r.sessionEnv(p, it, sel.Chosen, name, filepath.Join(dir, name), vars.Settings)
	if err != nil {
		return err
	}
	headless, _ := kernel.LauncherSet{}.Get(kernel.Headless)
	fit := FitLaunch(headless, agent, vars, prompt, contextPath, env, os.Environ())
	if fit.Refused != "" {
		return fmt.Errorf("%s cannot be launched: %s", sel.Chosen, fit.Refused)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	r.logf("session %d: %s (%s) builds %s in %s", epoch, sel.Chosen, agent.Family, j.rec.Branch, path)
	proc, _, err := start(ctx, fit.Plan, path, env, logFile, func(int) error { return nil })
	if err == nil {
		select {
		case <-proc.exited:
		case <-ctx.Done():
			_ = syscall.Kill(-proc.group, syscall.SIGTERM)
			<-proc.exited
		}
		_ = syscall.Kill(-proc.group, syscall.SIGKILL)
		session.Exit = 0
		var exit interface{ ExitCode() int }
		if errors.As(proc.err, &exit) {
			session.Exit = exit.ExitCode()
		} else if proc.err != nil {
			session.Exit = -1
		}
	}
	session.Ended = rfc3339(time.Now())
	logBytes, _ := os.ReadFile(logPath)
	if session.Log, err = j.PutBlob(logBytes); err != nil {
		return err
	}
	head, headErr := gitx.Run(path, "rev-parse", "HEAD")
	if headErr == nil && head != before {
		session.Revision = head
	}
	j.rec.Sessions = append(j.rec.Sessions, session)
	cancelled := ctx.Err()
	if sessionCommitted(session, err, cancelled, clean(path)) {
		j.rec.Revision, j.rec.Checks, j.rec.Reviews, j.rec.Step = session.Revision, nil, nil, flow.Start
	}
	if saveErr := j.save(); saveErr != nil {
		return saveErr
	}
	switch {
	case err != nil:
		return fmt.Errorf("session %d could not start: %w", epoch, err)
	case cancelled != nil:
		return fmt.Errorf("session %d (%s) was stopped: %w; its log is %s", epoch, sel.Chosen, cancelled, logPath)
	case session.Exit != 0:
		return fmt.Errorf("session %d (%s) failed with exit %d; its work is not checked; its log is %s", epoch, sel.Chosen, session.Exit, logPath)
	case session.Revision == "":
		return fmt.Errorf("session %d (%s) ended with exit %d and no commit on %s; its log is %s", epoch, sel.Chosen, session.Exit, j.rec.Branch, logPath)
	case j.rec.Revision != session.Revision:
		return fmt.Errorf("session %d (%s) left uncommitted changes in %s; its log is %s", epoch, sel.Chosen, path, logPath)
	}
	r.logf("session %d committed %s (exit %d)", epoch, short(session.Revision), session.Exit)
	return nil
}

func RecoveryEnv(item, agent, session string) []string {
	return []string{"SATELLE_RECOVERY=" + item, "SATELLE_ITEM=" + item, "SATELLE_AGENT=" + agent, "SATELLE_SESSION=" + session}
}

func sessionCommitted(s factory.RecoverySession, startErr, stopped error, clean bool) bool {
	return startErr == nil && stopped == nil && s.Exit == 0 && s.Revision != "" && clean
}

func clean(path string) bool {
	out, err := gitx.Run(path, "status", "--porcelain", "--untracked-files=normal")
	return err == nil && strings.TrimSpace(out) == ""
}

func (r *Recovery) sessionEnv(p *policy.Policy, it *factory.Item, agent, name, sessionDir, settings string) ([]string, error) {
	withheld, err := Withhold(p.Withheld(cmp.Or(it.Member, "self")), sessionDir)
	if err != nil {
		return nil, fmt.Errorf("the session's withheld credential directories cannot be prepared: %w", err)
	}
	env := append(RecoveryEnv(r.Item, agent, name), withheld...)
	if settings != "" {
		env = append(env, hook.SettingsEnv+"="+settings)
	}
	if r.Bin != "" {
		env = append(env, "SATELLE_BIN="+r.Bin, "PATH="+SessionPATH(r.Control, r.Bin, os.Getenv("PATH")))
	}
	return env, nil
}

func (r *Recovery) prompt(p *policy.Policy, flow kernel.Flow, it *factory.Item, rec factory.Recovery, path string) string {
	var b strings.Builder
	if c := p.ConstitutionPrompt(it.Member); c != "" {
		b.WriteString(c)
		b.WriteString("\n")
	}
	b.WriteString(kernel.KernelPrinciplesPrompt())
	b.WriteString("\n")
	st := flow.Stations[flow.Start]
	if st.Skill != "" {
		if skill, err := p.Skill(r.Control, st.Skill); err == nil {
			fmt.Fprintf(&b, "## Skill: %s\n\n%s\n\n", st.Skill, skill)
		}
	}
	fmt.Fprintf(&b, "## Recovery story %s: %s\n\n", it.ID, it.Fields["title"])
	if body := it.Fields["body"]; body != "" {
		fmt.Fprintf(&b, "%s\n\n", body)
	}
	if len(it.Criteria) > 0 {
		b.WriteString("### Acceptance criteria\n\n")
		for _, c := range it.Criteria {
			fmt.Fprintf(&b, "- %s: %s\n", c.ID, c.Text)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## Station %s (recovery workflow %s)\n\n", flow.Start, rec.Workflow)
	fmt.Fprintf(&b, "- The factory is stopped and the hub does not answer: this session runs under a local recovery lease on this host, approved by %s in request %s.\n",
		rec.Request.Approver, rec.Request.ID)
	fmt.Fprintf(&b, "- Worktree: %s on branch %s, from %s.\n", path, RecoveryBranch(it.ID), short(rec.Base))
	if len(st.Scope.Write) > 0 {
		fmt.Fprintf(&b, "- Scope: you may write %s; never %s.\n", strings.Join(quote(st.Scope.Write), ", "), strings.Join(quote(st.Scope.Deny), ", "))
	}
	for _, c := range st.Commands {
		if cmd := p.Members[it.Member].Commands[c]; cmd != "" {
			fmt.Fprintf(&b, "- %s: %s\n", c, cmd)
		}
	}
	b.WriteString("- satelle commit, push and done need the hub and are refused in a recovery; the work is the commits on the branch, made with git commit, and a clean tree when the session ends.\n")
	b.WriteString("- When the session ends the driver runs the workflow's checks and review on the branch head, then pushes the branch and opens a pull request for the owner to merge.\n")
	if findings := rejectedFindings(rec); len(findings) > 0 {
		fmt.Fprintf(&b, "\n## Findings on %s to address\n\n", short(rec.Sessions[len(rec.Sessions)-1].Revision))
		for _, f := range findings {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	return b.String()
}

func rejectedFindings(rec factory.Recovery) []string {
	var out []string
	for _, c := range slices.Concat(rec.Checks, rec.Reviews) {
		if !blocks(c) {
			continue
		}
		for _, f := range c.Findings {
			out = append(out, fmt.Sprintf("%s: %s %s %s", c.Gate, f.ID, f.Location, f.Text))
		}
		if len(c.Findings) == 0 {
			out = append(out, fmt.Sprintf("%s: rejected (exit %d)", c.Gate, c.Exit))
		}
	}
	return out
}

func (r *Recovery) gates(ctx context.Context, j *recoveryJournal, s *factory.State, p *policy.Policy, flow kernel.Flow, it *factory.Item) (string, error) {
	for j.rec.Step != "" {
		name := j.rec.Step
		st := flow.Stations[name]
		if st.Terminal {
			return "", nil
		}
		at := atStation(it, j.rec.Workflow, name)
		var checks, judges []string
		for _, g := range st.Gates {
			if p.Gates[g].Kind == "judge" {
				judges = append(judges, g)
			} else {
				checks = append(checks, g)
			}
		}
		dropResults(&j.rec, st.Gates)
		results, err := gate.Evaluate(ctx, j, r.Control, at, p, checks, j.rec.Base, j.rec.Revision, false)
		if err != nil {
			return "", fmt.Errorf("checks at %s: %w", name, err)
		}
		performers := map[string]bool{}
		for _, sess := range j.rec.Sessions {
			performers[sess.Family] = true
		}
		var reviews []factory.CheckResult
		for _, g := range judges {
			res, err := r.Judge.Recover(ctx, j, judge.RecoveryReview{Control: r.Control, Policy: p, Item: at, Authority: s.Authority, Gate: g,
				Performers: performers, Base: j.rec.Base, Revision: j.rec.Revision, Checks: slices.Concat(j.rec.Checks, results)})
			if err != nil {
				return "", fmt.Errorf("review %s at %s: %w", g, name, err)
			}
			reviews = append(reviews, res)
		}
		j.rec.Checks = append(j.rec.Checks, results...)
		j.rec.Reviews = append(j.rec.Reviews, reviews...)
		r.logf("gates at %s on %s:%s", name, short(j.rec.Revision), gatesSummary(slices.Concat(results, reviews)))
		for _, c := range slices.Concat(results, reviews) {
			if c.Result == "wait" {
				dropResults(&j.rec, st.Gates)
				_ = j.save()
				return "", fmt.Errorf("%s at %s waits (%s); run satelle serve --recovery %s again once it can run", c.Gate, name, cmp.Or(c.Cause, "unavailable"), r.Item)
			}
		}
		if slices.ContainsFunc(slices.Concat(results, reviews), blocks) {
			return name, j.save()
		}
		j.rec.Step = st.Next
		if err := j.save(); err != nil {
			return "", err
		}
	}
	return "", nil
}

func dropResults(rec *factory.Recovery, gates []string) {
	of := func(c factory.CheckResult) bool { return slices.Contains(gates, c.Gate) }
	rec.Checks = slices.DeleteFunc(rec.Checks, of)
	rec.Reviews = slices.DeleteFunc(rec.Reviews, of)
}

func (r *Recovery) present(ctx context.Context, j *recoveryJournal, p *policy.Policy, flow kernel.Flow, it *factory.Item) error {
	if strings.TrimSpace(p.Members[it.Member].Commands[PRCommand]) == "" {
		return fmt.Errorf("member %s declares no %s command; a recovery lands only by a pull request the owner merges", it.Member, PRCommand)
	}
	_, path, err := r.worktree(p, it.Member)
	if err != nil {
		return err
	}
	if _, err := gitx.Run(path, "push", "--quiet", "origin", j.rec.Revision+":refs/heads/"+j.rec.Branch); err != nil {
		return fmt.Errorf("the recovery branch %s cannot be pushed: %w", j.rec.Branch, err)
	}
	r.logf("pushed %s at %s", j.rec.Branch, short(j.rec.Revision))
	if j.rec.PullRequest == nil || j.rec.PullRequest.Exit != 0 || j.rec.PullRequest.Revision != j.rec.Revision {
		story := atStation(it, j.rec.Workflow, j.rec.Step)
		body := recoveryBody(j.rec)
		run := prRun{control: r.Control, remote: "origin", pol: p, ledger: j, logf: r.logf}
		run.run(ctx, story, factory.PullRequest{Action: "open", Revision: j.rec.Revision, Branch: j.rec.Branch}, body,
			[]string{"SATELLE_STATUS_CONTEXT=" + ApprovalContext, "SATELLE_STATUS_STATE=success",
				"SATELLE_STATUS_DESCRIPTION=recovery reviewed by " + strings.Join(reviewers(j.rec), ", ")})
		if j.rec.PullRequest == nil || j.rec.PullRequest.Exit != 0 {
			out := ""
			if j.rec.PullRequest != nil {
				b, _ := j.Blob(j.rec.PullRequest.Output)
				out = strings.TrimSpace(string(b))
			}
			return fmt.Errorf("the pull request for %s was not opened: %s", j.rec.Branch, out)
		}
	}
	main := cmp.Or(p.Members[it.Member].Main, "main")
	evidence := []string{fmt.Sprintf("branch %s at %s, from %s", j.rec.Branch, j.rec.Revision, j.rec.Base)}
	for _, c := range j.rec.Checks {
		evidence = append(evidence, fmt.Sprintf("check %s: %s (exit %d)", c.Gate, c.Result, c.Exit))
	}
	for _, c := range j.rec.Reviews {
		evidence = append(evidence, fmt.Sprintf("review %s: %s by %s", c.Gate, c.Result, strings.Join(reviewers(factory.Recovery{Reviews: []factory.CheckResult{c}}), ", ")))
	}
	j.rec.Merge = &factory.RecoveryRequest{ID: factory.RecoveryPrefix + strings.ToLower(rand.Text()[:8]), Kind: "action", Raised: rfc3339(time.Now()),
		Question: fmt.Sprintf("Merge the recovery pull request of %s (branch %s at %s) into %s. Nothing is merged by an agent; the recovery is recorded once the merge is on %s and the hub answers.",
			j.rec.Story, j.rec.Branch, short(j.rec.Revision), main, main),
		Evidence: evidence}
	j.rec.Main = main
	if err := j.save(); err != nil {
		return err
	}
	r.logf("REQUEST %s for the owner: %s", j.rec.Merge.ID, j.rec.Merge.Question)
	for _, e := range evidence {
		r.logf("  evidence: %s", e)
	}
	return nil
}

func reviewers(rec factory.Recovery) []string {
	var out []string
	for _, c := range rec.Reviews {
		for _, a := range c.Reviews {
			if a.Result == "pass" || a.Result == "reject" {
				out = append(out, fmt.Sprintf("%s (%s)", a.Agent, a.Family))
			}
		}
	}
	return out
}

func recoveryBody(rec factory.Recovery) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Recovery of %s, built while the factory was stopped", rec.Story)
	if rec.Spell != nil {
		fmt.Fprintf(&b, " (since %s: %s)", rec.Spell.Since, rec.Spell.Reason)
	}
	fmt.Fprintf(&b, ".\n\nApproved by %s in request %s at %s.\n\n", rec.Request.Approver, rec.Request.ID, rec.Request.ApprovedAt)
	for _, s := range rec.Sessions {
		fmt.Fprintf(&b, "- session %d: %s (%s), exit %d, revision %s\n", s.Epoch, s.Agent, s.Family, s.Exit, cmp.Or(s.Revision, "none"))
	}
	for _, c := range slices.Concat(rec.Checks, rec.Reviews) {
		fmt.Fprintf(&b, "- %s %s: %s\n", c.Kind, c.Gate, c.Result)
	}
	b.WriteString("\nThe owner merges this pull request; Satelle records the story done at the merge once the hub answers.\n")
	return b.String()
}

func (r *Recovery) awaitMerge(ctx context.Context, j *recoveryJournal, p *policy.Policy) error {
	if j.rec.Merged != "" {
		return nil
	}
	checkout, _, err := trainPlace(r.Control, j.rec.Member)
	if err != nil {
		return err
	}
	main := cmp.Or(j.rec.Main, "main")
	ref := "refs/remotes/origin/" + main
	for {
		if _, err := gitx.Run(checkout, "fetch", "--quiet", "--no-tags", "origin", "+refs/heads/"+main+":"+ref); err != nil {
			r.logf("main is not fetched: %v", err)
		} else if merged, ok := mergedAt(checkout, j.rec.Base, j.rec.Revision, ref); ok {
			j.rec.Merged = merged
			if err := j.save(); err != nil {
				return err
			}
			r.logf("%s is merged into %s at %s", short(j.rec.Revision), main, merged)
			return nil
		}
		if err := r.wait(ctx); err != nil {
			return err
		}
	}
}

func mergedAt(checkout, base, revision, ref string) (string, bool) {
	if ok, err := gitx.IsAncestor(checkout, revision, ref); err != nil || !ok {
		return "", false
	}
	out, err := gitx.Run(checkout, "rev-list", "--first-parent", "--reverse", base+".."+ref)
	if err != nil {
		return "", false
	}
	for c := range strings.FieldsSeq(out) {
		if ok, err := gitx.IsAncestor(checkout, revision, c); err == nil && ok {
			return c, true
		}
	}
	return "", false
}

func (r *Recovery) record(ctx context.Context, j *recoveryJournal) error {
	for {
		err := r.Ledger.Reach()
		if err == nil {
			_, err = r.Ledger.RecordRecovery(r.Actor, r.Item, j.rec, j.Blob)
			if err == nil {
				j.rec.Recorded = rfc3339(time.Now())
				if err := j.save(); err != nil {
					return err
				}
				r.logf("the hub answers: %s recorded done at %s", r.Item, j.rec.Merged)
				return nil
			}
		}
		if !hub.Unreachable(err) && !hub.Busy(err) {
			return fmt.Errorf("the recovery of %s is not recorded: %w", r.Item, err)
		}
		r.logf("waiting for the hub to record the recovery: %v", err)
		if err := r.wait(ctx); err != nil {
			return err
		}
	}
}
