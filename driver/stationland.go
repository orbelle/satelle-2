package driver

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) landStation(ctx context.Context, pol *policy.Policy, it *factory.Item, st kernel.Station) {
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
	member := cmp.Or(cur.Member, "self")
	command := strings.TrimSpace(pol.Members[member].Commands[st.Command])
	if command == "" {
		d.hold(cur, fmt.Sprintf("member %s does not declare the land command %s", member, st.Command))
		return
	}
	vars := LandVarsOf(d.Control, cur.ID, reviewed.Revision, cmp.Or(pol.Members[member].Main, "main"))
	out, err := RunLand(ctx, d.Control, pol.Revision, command, vars)
	if ctx.Err() != nil {
		return
	}
	l := factory.StationLand{Station: cur.Station, Reviewed: reviewed.Revision}
	if err == nil {
		l.Landed, err = LandedTip(d.Control, cmp.Or(before.Policy.Branch, factory.DefaultBranch), reviewed.Revision)
	}
	if err != nil {
		l.Refusal = err.Error()
	}
	if len(out) > 0 {
		blob, err := d.Factory.PutBlob(out)
		if err != nil {
			d.wait(cur, "the land command's output cannot be stored: "+err.Error())
			return
		}
		l.Output = blob
	}
	if err := d.primaryLedger().RecordStationLand(before, cur.ID, l); err != nil {
		d.logf("%s: land at %s: %v", cur.ID, cur.Station, err)
		return
	}
	if l.Refusal != "" {
		d.logf("%s: land at %s refused: %s", cur.ID, cur.Station, l.Refusal)
		return
	}
	d.logf("%s: landed %s at %s (reviewed %s)", cur.ID, short(l.Landed), cur.Station, short(l.Reviewed))
}

func LandVarsOf(repo, id, revision, main string) policy.LandVars {
	vars := policy.LandVars{SHA: revision, Main: main, Remote: DefaultRemote, Item: id, Branch: gitx.StoryBranch(id)}
	for _, ref := range []string{"refs/remotes/" + vars.Remote + "/" + main, "refs/heads/" + main} {
		if base, err := gitx.Run(repo, "merge-base", "--end-of-options", revision, ref); err == nil && base != "" {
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
		ancestor, err := gitx.IsAncestor(repo, reviewed, t)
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
	tipTree, err := gitx.Run(repo, "rev-parse", "--verify", "--end-of-options", tip+":.satelle")
	if err != nil {
		return "", fmt.Errorf("%s has no .satelle tree: %w", tip, err)
	}
	reviewedTree, err := gitx.Run(repo, "rev-parse", "--verify", "--end-of-options", reviewed+":.satelle")
	if err != nil {
		return "", fmt.Errorf("reviewed revision %s has no .satelle tree: %w", reviewed, err)
	}
	if tipTree != reviewedTree {
		return "", fmt.Errorf("the .satelle tree at %s differs from the reviewed revision %s; the landing was not recorded", tip, reviewed)
	}
	return tip, nil
}
