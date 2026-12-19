package judge

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

type resolution struct {
	pass     factory.CheckResult
	main     string
	merges   []string
	resolved []string
	combined string
	stat     string
	merged   string
}

func (x *suite) lastPass(r *factory.CheckResult) (factory.CheckResult, bool) {
	var pass factory.CheckResult
	for _, e := range x.state.ItemEvents(x.item.ID) {
		if e.Subject != x.item.ID {
			continue
		}
		if e.Operation == factory.OpResume && resumeResets(e, x.item.Station) {
			pass = factory.CheckResult{}
			continue
		}
		if e.Station != x.item.Station || e.Operation != factory.OpGateResult {
			continue
		}
		var past factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &past) != nil || past.Gate != r.Gate {
			continue
		}
		switch past.Result {
		case "pass":
			pass = past
		case "reject":
			pass = factory.CheckResult{}
		}
	}
	ok := pass.Revision != "" && pass.Base != "" && pass.Revision != r.Revision
	return pass, ok
}

func mergeResolution(ctx context.Context, repo, mainBranch string, pass factory.CheckResult, revision string) (resolution, bool, error) {
	res := resolution{pass: pass}
	chain, err := gitx.Run(repo, "rev-list", "--first-parent", "--parents", revision, "^"+pass.Revision)
	if err != nil || chain == "" {
		return res, false, err
	}
	mains := mainRefs(repo, mainBranch)
	if len(mains) == 0 {
		return res, false, nil
	}
	res.main = cmp.Or(mainBranch, "main")
	lines := strings.Split(chain, "\n")
	for i, line := range lines {
		ids := strings.Fields(line)
		if len(ids) < 3 {
			return res, false, nil
		}
		if i == len(lines)-1 && ids[1] != pass.Revision {
			return res, false, nil
		}
		for _, other := range ids[2:] {
			if !onMain(repo, other, mains) {
				return res, false, nil
			}
		}
		res.merges = append(res.merges, ids[0])
	}
	slices.Reverse(res.merges)
	story, err := changedFiles(repo, "diff", "--name-only", "--no-renames", "-z", pass.Base, pass.Revision, "--")
	if err != nil {
		return res, false, err
	}
	var combined strings.Builder
	for _, m := range res.merges {
		files, err := changedFiles(repo, "diff-tree", "--cc", "--name-only", "--no-commit-id", "-z", m)
		if err != nil {
			return res, false, err
		}
		for _, f := range files {
			if !slices.Contains(story, f) {
				return res, false, nil
			}
			if !slices.Contains(res.resolved, f) {
				res.resolved = append(res.resolved, f)
			}
		}
		out, err := gitx.Raw(repo, nil, "diff-tree", "-p", "--cc", "--no-commit-id", "--no-color", "--no-ext-diff", "--no-textconv", m)
		if err != nil {
			return res, false, err
		}
		fmt.Fprintf(&combined, "Merge %s:\n%s", m, out)
	}
	slices.Sort(res.resolved)
	res.combined = combined.String()
	if res.stat, err = gitx.Run(repo, "diff", "--stat", "--no-color", pass.Revision, revision, "--"); err != nil {
		return res, false, err
	}
	if len(res.resolved) > 0 {
		out, err := gitx.Raw(repo, nil, append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", pass.Revision, revision, "--"}, res.resolved...)...)
		if err != nil {
			return res, false, err
		}
		res.merged = string(out)
	}
	return res, ctx.Err() == nil, ctx.Err()
}

func mainRefs(repo, mainBranch string) []string {
	var refs []string
	for _, ref := range []string{"refs/heads/" + cmp.Or(mainBranch, "main"), "refs/remotes/origin/" + cmp.Or(mainBranch, "main")} {
		if _, err := gitx.Run(repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			refs = append(refs, ref)
		}
	}
	return refs
}

func onMain(repo, commit string, mains []string) bool {
	for _, ref := range mains {
		if _, err := gitx.Run(repo, "merge-base", "--is-ancestor", commit, ref); err == nil {
			return true
		}
	}
	return false
}

func changedFiles(repo string, args ...string) ([]string, error) {
	out, err := gitx.Raw(repo, nil, args...)
	if err != nil {
		return nil, err
	}
	var files []string
	for f := range strings.SplitSeq(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

func (res resolution) write(b *strings.Builder, revision string) {
	fmt.Fprintf(b, "Resolution review: revision %s differs from %s, which passed gate %s at round %d, only by merges of %s and their conflict resolution. "+
		"Judge only whether the resolution keeps both sides: the story's change as it passed and %s's change. "+
		"Raise no finding outside the resolution: a finding locates one of the resolved files.\n",
		revision, res.pass.Revision, res.pass.Gate, res.pass.Round, res.main, res.main)
	var by []string
	for _, a := range res.pass.Reviews {
		if a.Result == "pass" {
			by = append(by, a.Agent)
		}
	}
	fmt.Fprintf(b, "Earlier pass: gate %s passed %s (base %s, presentation %d) by %s.\n",
		res.pass.Gate, res.pass.Revision, res.pass.Base, res.pass.Presented, cmp.Or(strings.Join(by, ", "), "its reviewers"))
	fmt.Fprintf(b, "Merges since the pass: %s\n", strings.Join(res.merges, ", "))
	fmt.Fprintf(b, "Resolved files: %s\n", cmp.Or(strings.Join(res.resolved, ", "), "none: every merge was clean"))
	fmt.Fprintf(b, "Merge diff %s..%s (files):\n%s\n", res.pass.Revision, revision, res.stat)
	if res.merged != "" {
		fmt.Fprintf(b, "Merge diff %s..%s in the resolved files:\n%s\n", res.pass.Revision, revision, res.merged)
	}
	fmt.Fprintf(b, "Resolution (combined diff of each merge: the hunks that differ from every parent):\n%s\n", res.combined)
}

func (res resolution) confine(blocking, deferred []factory.Finding) (kept, outside []factory.Finding) {
	outside = deferred
	for _, f := range blocking {
		file, _, _ := strings.Cut(f.Location, ":")
		if slices.Contains(res.resolved, path.Clean(file)) {
			kept = append(kept, f)
		} else {
			outside = append(outside, f)
		}
	}
	return kept, outside
}

func (x *suite) resolution(ctx context.Context, repo string, r *review) (resolution, bool, error) {
	if r.def.Kind != "judge" {
		return resolution{}, false, nil
	}
	pass, ok := x.lastPass(&r.result)
	if !ok {
		return resolution{}, false, nil
	}
	return mergeResolution(ctx, repo, x.p.Members[x.item.Member].Main, pass, r.result.Revision)
}
