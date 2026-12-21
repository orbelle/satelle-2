package driver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) landStation(ctx context.Context, pol *policy.Policy, it *factory.Item, st kernel.Station) {
	if !d.Primary() {
		return
	}
	before, err := d.Factory.Snapshot()
	if err != nil {
		d.logf("%s: land at %s: %v", it.ID, it.Station, err)
		return
	}
	cur := before.Items[it.ID]
	if cur == nil || cur.Station != it.Station || cur.Hold != nil || cur.Lease != nil || cur.Done || cur.Cancelled {
		return
	}
	if err := before.LandReady(cur.ID); err != nil {
		d.wait(cur, "it cannot be landed yet: "+err.Error())
		return
	}
	reviewed, ok := before.ReviewPresentation(cur.ID)
	if !ok || reviewed.Revision == "" {
		d.wait(cur, "it has no reviewed revision to land")
		return
	}
	control := cmp.Or(before.Policy.Branch, factory.DefaultBranch)
	if err := FetchControl(d.Control, control); err != nil {
		d.wait(cur, fmt.Sprintf("the control branch %s cannot be fetched: %v", control, err))
		return
	}
	l := factory.StationLand{Station: cur.Station, Reviewed: reviewed.Revision}
	if on, err := OnControl(d.Control, control, reviewed.Revision); err != nil {
		d.wait(cur, err.Error())
		return
	} else if on {
		l.Landed, err = LandedTip(d.Control, control, reviewed.Revision)
		if err != nil {
			l.Refusal = err.Error()
		}
		d.recordStationLand(before, cur, l)
		return
	}
	if err := ProcessUnchangedSince(d.Control, control, reviewed.Revision); err != nil {
		l.Refusal = err.Error()
		d.recordStationLand(before, cur, l)
		return
	}
	member := cmp.Or(cur.Member, "self")
	command := strings.TrimSpace(pol.Members[member].Commands[st.Command])
	if command == "" {
		d.hold(cur, fmt.Sprintf("member %s does not declare the land command %s", member, st.Command))
		return
	}
	if ctx.Err() != nil {
		return
	}
	asked, err := d.renewLead()
	if err != nil {
		d.logf("%s: land at %s not run: the primary lease could not be renewed: %v", cur.ID, cur.Station, err)
		if !d.noteHub(err) {
			d.fencedOut(err)
		}
		return
	}
	vars := LandVarsOf(d.Control, cur.ID, reviewed.Revision, cmp.Or(pol.Members[member].Main, "main"))
	landCtx, stop := d.leadWhile(ctx, asked)
	out, runErr := RunLand(landCtx, d.Control, pol.Revision, command, vars)
	lost := stop()
	if ctx.Err() != nil {
		return
	}
	if lost != nil {
		d.logf("%s: land at %s stopped and not recorded: the primary lease was not renewed while the land command ran: %v; the primary that holds it records the landing or runs the command again", cur.ID, cur.Station, lost)
		d.fencedOut(lost)
		return
	}
	if err := FetchControl(d.Control, control); err != nil {
		d.wait(cur, fmt.Sprintf("after the land command the control branch %s cannot be fetched: %v", control, err))
		return
	}
	tip, err := LandedTip(d.Control, control, reviewed.Revision)
	switch {
	case err == nil:
		l.Landed = tip
	case runErr != nil:
		l.Refusal = runErr.Error()
	default:
		l.Refusal = err.Error()
	}
	if len(out) > 0 {
		if blob, err := d.Factory.PutBlob(out); err != nil {
			d.logf("%s: land at %s: the land command's output cannot be stored: %v", cur.ID, cur.Station, err)
		} else {
			l.Output = blob
		}
	}
	d.recordStationLand(before, cur, l)
}

func (d *Driver) recordStationLand(before *factory.State, cur *factory.Item, l factory.StationLand) {
	err := d.primaryLedger().RecordStationLand(before, cur.ID, l)
	switch {
	case err == nil && l.Refusal != "":
		d.logf("%s: land at %s refused: %s", cur.ID, cur.Station, l.Refusal)
	case err == nil:
		d.logf("%s: landed %s at %s (reviewed %s)", cur.ID, short(l.Landed), cur.Station, short(l.Reviewed))
	case d.noteHub(err), d.fencedOut(err):
	default:
		d.logf("%s: land at %s: %v", cur.ID, cur.Station, err)
	}
}

var (
	errNotLeading = errors.New("this serve does not hold the primary lease")
	errLeadLapsed = errors.New("the primary lease lapsed unrenewed")
)

func leadLapse(asked time.Time) time.Duration {
	return time.Until(asked.Add(factory.LeaseSeconds * time.Second * 9 / 10))
}

func (d *Driver) leadWhile(ctx context.Context, asked time.Time) (context.Context, func() error) {
	ctx, cancel := context.WithCancelCause(ctx)
	if d.AtEpoch == nil {
		return ctx, func() error { cancel(nil); return nil }
	}
	lapse := time.AfterFunc(leadLapse(asked), func() { cancel(errLeadLapsed) })
	every := min(d.tick(), factory.LeaseSeconds*time.Second/3)
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			asked, err := d.renewLead()
			switch {
			case err == nil:
				lapse.Reset(leadLapse(asked))
			case errors.Is(err, errNotLeading), factory.DriverFenced(err), hub.Revoked(err):
				cancel(err)
				return
			}
		}
	}()
	return ctx, func() error {
		close(done)
		<-finished
		lapse.Stop()
		lost := context.Cause(ctx)
		cancel(nil)
		return lost
	}
}

func (d *Driver) renewLead() (time.Time, error) {
	asked := time.Now()
	if d.AtEpoch == nil {
		return asked, nil
	}
	d.mu.Lock()
	held, leading := d.lease, d.leading != nil
	d.mu.Unlock()
	if held == nil {
		if leading {
			return asked, nil
		}
		return asked, errNotLeading
	}
	l, err := d.Factory.RenewDriver(driverActor, d.leaseClaim(held.Epoch))
	if err != nil {
		return asked, err
	}
	d.mu.Lock()
	if d.lease == held {
		d.lease, d.renewed = &l, asked
	}
	d.mu.Unlock()
	return asked, nil
}

func FetchControl(repo, control string) error {
	if _, err := strictGit(repo, "remote", "get-url", DefaultRemote); err != nil {
		return nil
	}
	_, err := strictGit(repo, "fetch", "--quiet", "--no-tags", DefaultRemote, "+refs/heads/"+control+":refs/remotes/"+DefaultRemote+"/"+control)
	return err
}

func OnControl(repo, control, reviewed string) (bool, error) {
	for _, t := range policy.MainTips(repo, control) {
		ancestor, err := strictAncestor(repo, reviewed, t)
		if err != nil {
			return false, err
		}
		if ancestor {
			return true, nil
		}
	}
	return false, nil
}

func ProcessUnchangedSince(repo, control, reviewed string) error {
	for _, t := range policy.MainTips(repo, control) {
		base, err := strictGit(repo, "merge-base", "--end-of-options", reviewed, t)
		if err != nil {
			return fmt.Errorf("the reviewed revision %s shares no history with %s; the land command was not run: %w", reviewed, t, err)
		}
		tipTree, _ := strictGit(repo, "rev-parse", "--verify", "--quiet", "--end-of-options", t+":.satelle")
		baseTree, _ := strictGit(repo, "rev-parse", "--verify", "--quiet", "--end-of-options", base+":.satelle")
		if tipTree != baseTree {
			return fmt.Errorf("the .satelle tree at %s differs from the reviewed revision's base %s, so the landed .satelle would not be the reviewed one; the land command was not run: bring the story up to date with %s and have it reviewed again", t, base, control)
		}
	}
	return nil
}

func LandVarsOf(repo, id, revision, main string) policy.LandVars {
	vars := policy.LandVars{SHA: revision, Main: main, Remote: DefaultRemote, Item: id, Branch: gitx.StoryBranch(id)}
	for _, ref := range []string{"refs/remotes/" + vars.Remote + "/" + main, "refs/heads/" + main} {
		if base, err := strictGit(repo, "merge-base", "--end-of-options", revision, ref); err == nil && base != "" {
			vars.Base = base
			break
		}
	}
	return vars
}

func RunLand(ctx context.Context, repo, revision, command string, vars policy.LandVars) ([]byte, error) {
	if policy.UsesScripts(command) {
		scripts, err := policy.MaterialiseScripts(repo, revision)
		if err != nil {
			return nil, fmt.Errorf("land command not run: %w", err)
		}
		defer scripts.Remove()
		vars.Scripts = scripts.Dir
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", vars.Expand(command), "satelle-land", vars.Item)
	cmd.Dir = repo
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	cmd.Env = append(landEnv(), vars.Env()...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(output.String())
		if msg == "" {
			msg = err.Error()
		}
		return output.Bytes(), fmt.Errorf("land command failed: %s", msg)
	}
	return output.Bytes(), nil
}

func landEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "SATELLE_") || gitExcluded(v) {
			continue
		}
		env = append(env, v)
	}
	return append(env, "GIT_NO_REPLACE_OBJECTS=1")
}

func gitExcluded(v string) bool {
	for _, p := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE", "GIT_COMMON", "GIT_NAMESPACE"} {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return false
}

func LandedTip(repo, control, reviewed string) (string, error) {
	tips := policy.MainTips(repo, control)
	if len(tips) == 0 {
		return "", fmt.Errorf("the control branch %s has no tip", control)
	}
	tip := ""
	for _, t := range tips {
		ancestor, err := strictAncestor(repo, reviewed, t)
		if err != nil {
			return "", err
		}
		if ancestor {
			tip = t
			break
		}
	}
	if tip == "" {
		return "", fmt.Errorf("reviewed revision %s is not an ancestor of %s; the landing was not recorded", reviewed, strings.Join(tips, " or "))
	}
	tipTree, err := strictGit(repo, "rev-parse", "--verify", "--end-of-options", tip+":.satelle")
	if err != nil {
		return "", fmt.Errorf("%s has no .satelle tree: %w", tip, err)
	}
	reviewedTree, err := strictGit(repo, "rev-parse", "--verify", "--end-of-options", reviewed+":.satelle")
	if err != nil {
		return "", fmt.Errorf("reviewed revision %s has no .satelle tree: %w", reviewed, err)
	}
	if tipTree != reviewedTree {
		return "", fmt.Errorf("the .satelle tree at %s differs from the reviewed revision %s; the landing was not recorded", tip, reviewed)
	}
	return tip, nil
}

func strictGit(repo string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") || gitx.ConfigEntry(v) {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func strictAncestor(repo, older, newer string) (bool, error) {
	_, err := strictGit(repo, "merge-base", "--is-ancestor", "--end-of-options", older, newer)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}
