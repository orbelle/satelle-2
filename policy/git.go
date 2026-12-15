package policy

import (
	"fmt"
	"os/exec"
	"strings"
)

func git(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	// Applied files must come from this repository and this commit, even
	// when invoked by a Git hook or when local replacement refs exist.
	for _, v := range cmd.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1")
	data, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(exit.Stderr)))
	}
	return data, err
}

// Show reads a file under .satelle/ at a commit of repo (a skill, the
// constitution, a principle): the applied revision's copy, never the
// working tree's.
func Show(repo, rev, name string) ([]byte, error) {
	return git(repo, "show", "--no-textconv", rev+":.satelle/"+name)
}

func loadRevision(repo, rev string) (*Policy, error) {
	id, err := git(repo, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve policy revision %q: %w", rev, err)
	}
	sha := strings.TrimSpace(string(id))
	// Enumerate the same immutable tree as the blobs. A file absent at this
	// revision must never be borrowed from the working tree (or vice versa).
	tree, err := git(repo, "ls-tree", "--full-tree", "-rz", sha, "--", ".satelle/")
	if err != nil {
		return nil, err
	}
	var files []string
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		meta, file, ok := strings.Cut(entry, "\t")
		name := strings.TrimPrefix(file, ".satelle/")
		if !ok || (!processFile(name) && name != "workflows" && name != "kinds") {
			continue
		}
		if !strings.HasPrefix(meta, "100") || name == "workflows" || name == "kinds" {
			return nil, invalid(name, "file", "expected a regular file under .satelle/")
		}
		files = append(files, name)
	}
	p, err := load(files, func(name string) ([]byte, error) {
		return git(repo, "show", "--no-textconv", sha+":.satelle/"+name)
	})
	if err != nil {
		return nil, err
	}
	p.Revision = sha
	return p, nil
}
