package policy

import (
	"fmt"
	"io/fs"
	"os/exec"
	"path"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// Skill reads a regular skill blob from the already resolved policy, never
// from the branch under review. Both A.0 skill layouts are supported.
func (p *Policy) Skill(repo, name string) (string, error) {
	skill, found, err := p.findSkill(repo, name)
	if err == nil && !found {
		err = fmt.Errorf("missing review skill %q at %s", name, p.Revision)
	}
	return skill, err
}

func (p *Policy) findSkill(repo, name string) (string, bool, error) {
	if p.Revision == "" || !fs.ValidPath(name) || name == "." {
		return "", false, fmt.Errorf("invalid revision or skill %q", name)
	}
	for _, file := range []string{".satelle/skills/" + name + ".md", ".satelle/skills/" + name + "/SKILL.md"} {
		entry, err := git(repo, "ls-tree", "--full-tree", p.Revision, "--", ":(literal)"+file)
		if err != nil {
			return "", false, err
		}
		if len(entry) == 0 {
			continue
		}
		if !strings.HasPrefix(string(entry), "100") {
			return "", false, invalid(strings.TrimPrefix(file, ".satelle/"), "skill", "expected a regular skill file")
		}
		data, err := git(repo, "show", "--no-textconv", p.Revision+":"+file)
		return string(data), err == nil, err
	}
	return "", false, nil
}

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
	files, sha, err := RevisionFiles(repo, rev)
	if err != nil {
		return nil, err
	}
	return LoadFiles(files, sha)
}

// RevisionFiles enumerates only the declarations consumed by Load (the TOML
// declarations and the constitution files). Never send
// runtime, machine settings, worktree contents or unrelated tracked files.
func RevisionFiles(repo, rev string) (map[string][]byte, string, error) {
	id, err := git(repo, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return nil, "", fmt.Errorf("resolve policy revision %q: %w", rev, err)
	}
	sha := strings.TrimSpace(string(id))
	// Enumerate the same immutable tree as the blobs. A file absent at this
	// revision must never be borrowed from the working tree (or vice versa).
	tree, err := git(repo, "ls-tree", "--full-tree", "-rz", sha, "--", ".satelle/")
	if err != nil {
		return nil, "", err
	}
	files := map[string][]byte{}
	for entry := range strings.SplitSeq(string(tree), "\x00") {
		meta, file, ok := strings.Cut(entry, "\t")
		name := strings.TrimPrefix(file, ".satelle/")
		if c, under := underConstitution(name); ok && under {
			return nil, "", notRegular(c, "a directory")
		}
		if ok && strings.HasPrefix(meta, "120000") && (name == "members" || path.Dir(name) == "members") {
			return nil, "", notRegular(path.Join(name, kernel.FactoryConstitution), "under a symlinked member directory")
		}
		if ok && constitutionFile(name) && !strings.HasPrefix(meta, "100") {
			if strings.HasPrefix(meta, "120000") {
				return nil, "", notRegular(name, "a symlink")
			}
			return nil, "", notRegular(name, "not a regular file")
		}
		if !ok || (!policyFile(name) && name != "workflows" && name != "kinds") {
			continue
		}
		if !strings.HasPrefix(meta, "100") || name == "workflows" || name == "kinds" {
			return nil, "", invalid(name, "file", "expected a regular file under .satelle/")
		}
		data, err := git(repo, "show", "--no-textconv", sha+":.satelle/"+name)
		if err != nil {
			return nil, "", err
		}
		files[name] = data
	}
	return files, sha, nil
}
