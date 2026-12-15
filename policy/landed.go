package policy

import (
	"strings"
)

// MainTips returns the commits at the tip of branch in repo: the local branch
// and its origin remote-tracking branch, where they exist. Until landing is
// automated (SPEC 4.4, 13), satelle policy apply accepts only such a commit,
// so an unmerged branch never becomes the applied policy.
func MainTips(repo, branch string) []string {
	var tips []string
	for _, ref := range []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch} {
		out, err := git(repo, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
		if sha := strings.TrimSpace(string(out)); err == nil && sha != "" && !contains(tips, sha) {
			tips = append(tips, sha)
		}
	}
	return tips
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
