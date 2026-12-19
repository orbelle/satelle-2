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

type mergeCommit struct{ commit, ours, theirs string }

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
	var merges []mergeCommit
	for i, line := range lines {
		ids := strings.Fields(line)
		if len(ids) != 3 {
			return res, false, nil
		}
		if i == len(lines)-1 && ids[1] != pass.Revision {
			return res, false, nil
		}
		if !onMain(repo, ids[2], mains) {
			return res, false, nil
		}
		merges = append(merges, mergeCommit{commit: ids[0], ours: ids[1], theirs: ids[2]})
	}
	slices.Reverse(merges)
	story, ok, err := storyFiles(repo, pass, mains)
	if !ok || err != nil {
		return res, false, err
	}
	var combined strings.Builder
	for _, m := range merges {
		res.merges = append(res.merges, m.commit)
		auto, conflicted, err := gitx.MergeTree(repo, m.ours, m.theirs)
		if err != nil {
			return res, false, err
		}
		altered, err := changedFiles(repo, "diff", "--name-only", "--no-renames", "-z", auto, m.commit, "--")
		if err != nil {
			return res, false, err
		}
		files := slices.Clone(conflicted)
		for _, f := range altered {
			if !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
		slices.Sort(files)
		for _, f := range files {
			if !slices.Contains(story, f) {
				return res, false, nil
			}
			if !slices.Contains(res.resolved, f) {
				res.resolved = append(res.resolved, f)
			}
		}
		if len(files) == 0 {
			fmt.Fprintf(&combined, "Merge %s of %s into %s: clean, identical to git's automatic merge.\n", m.commit, m.theirs, m.ours)
			continue
		}
		out, err := gitx.Raw(repo, nil, append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", auto, m.commit, "--"}, files...)...)
		if err != nil {
			return res, false, err
		}
		fmt.Fprintf(&combined, "Merge %s of %s into %s: conflicted %s; changed from git's automatic merge %s.\n"+
			"Diff from git's automatic merge (conflict markers included) to the committed resolution:\n%s",
			m.commit, m.theirs, m.ours, cmp.Or(strings.Join(conflicted, ", "), "none"), cmp.Or(strings.Join(altered, ", "), "none"), out)
	}
	slices.Sort(res.resolved)
	res.combined = combined.String()
	if res.stat, err = gitx.Run(repo, "diff", "--stat", "--no-color", pass.Revision, revision, "--"); err != nil {
		return res, false, err
	}
	if len(res.resolved) > 0 {
		out, err := gitx.Raw(repo, nil, append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", pass.Revision, revision, "--"}, res.resolved...)...)
		if err != nil {
			return res, false, err
		}
		res.merged = string(out)
	}
	return res, ctx.Err() == nil, ctx.Err()
}

func storyFiles(repo string, pass factory.CheckResult, mains []string) ([]string, bool, error) {
	story, err := changedFiles(repo, "diff", "--name-only", "--no-renames", "-z", pass.Base, pass.Revision, "--")
	if err != nil {
		return nil, false, err
	}
	for _, ref := range mains {
		base, err := gitx.Run(repo, "merge-base", pass.Revision, ref)
		if err != nil {
			return nil, false, nil
		}
		own, err := changedFiles(repo, "diff", "--name-only", "--no-renames", "-z", base, pass.Revision, "--")
		if err != nil {
			return nil, false, err
		}
		story = slices.DeleteFunc(story, func(f string) bool { return !slices.Contains(own, f) })
	}
	return story, true, nil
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
	fmt.Fprintf(b, "Resolution of each merge, against git's own automatic merge of the same parents:\n%s\n", res.combined)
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
