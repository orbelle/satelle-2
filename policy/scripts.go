package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ScriptsPlaceholder is the placeholder a member command uses for the
// directory holding the applied policy revision's .satelle/scripts, and
// ScriptsEnv the environment variable that carries the same directory.
const (
	ScriptsPlaceholder = "{scripts}"
	ScriptsEnv         = "SATELLE_SCRIPTS"
)

// UsesScripts reports whether a member command needs the materialised
// scripts: it names {scripts} or SATELLE_SCRIPTS.
func UsesScripts(command string) bool {
	return strings.Contains(command, ScriptsPlaceholder) || strings.Contains(command, ScriptsEnv)
}

// Scripts is .satelle/scripts of one policy revision written to a private
// directory. Remove it once the command that uses it has finished.
type Scripts struct {
	Dir      string // the private directory: {scripts} and SATELLE_SCRIPTS
	Revision string // the resolved policy commit the files were read from
}

// Remove deletes the private directory.
func (s *Scripts) Remove() error {
	if s == nil || s.Dir == "" {
		return nil
	}
	return os.RemoveAll(s.Dir)
}

// Expand replaces {scripts} in command with the shell-quoted directory.
func (s *Scripts) Expand(command string) string {
	if s == nil {
		return command
	}
	return strings.ReplaceAll(command, ScriptsPlaceholder, ShellQuote(s.Dir))
}

// Env is the SATELLE_SCRIPTS entry for a command's environment.
func (s *Scripts) Env() string {
	return ScriptsEnv + "=" + s.Dir
}

// ShellQuote quotes s as one POSIX shell word.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// MaterialiseScripts writes .satelle/scripts at rev of repo into a new
// private directory, reading every file from Git's object database and
// never from the working tree, so the command runs exactly the applied
// revision's scripts wherever the control checkout is and whatever it has
// checked out. Only regular files are written: a symlink, a submodule or a
// path that would leave the directory refuses the whole revision, and
// nothing is left behind. A revision without .satelle/scripts gives an
// empty directory.
func MaterialiseScripts(repo, rev string) (*Scripts, error) {
	id, err := git(repo, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("resolve policy revision %q: %w", rev, err)
	}
	sha := strings.TrimSpace(string(id))
	// .satelle/scripts itself must be a directory (or absent): a symlink in
	// its place would otherwise be skipped silently by the recursive listing.
	for _, p := range []string{".satelle", ".satelle/scripts"} {
		top, err := git(repo, "ls-tree", "--full-tree", "-z", sha, "--", ":(literal)"+p)
		if err != nil {
			return nil, err
		}
		meta, _, _ := strings.Cut(string(top), "\t")
		if meta != "" && !strings.HasPrefix(meta, "040000 tree ") {
			return nil, fmt.Errorf("policy %s: %s is not a directory; refusing to materialise scripts", short(sha), p)
		}
	}
	tree, err := git(repo, "ls-tree", "--full-tree", "-rz", sha, "--", ":(literal).satelle/scripts/")
	if err != nil {
		return nil, err
	}
	type entry struct {
		name, object string
		exec         bool
	}
	var entries []entry
	for e := range strings.SplitSeq(string(tree), "\x00") {
		if e == "" {
			continue
		}
		meta, file, ok := strings.Cut(e, "\t")
		fields := strings.Fields(meta)
		name, under := strings.CutPrefix(file, ".satelle/scripts/")
		if !ok || len(fields) != 3 || !under {
			return nil, fmt.Errorf("policy %s: unexpected tree entry %q", short(sha), e)
		}
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:`) {
			return nil, fmt.Errorf("policy %s: script path %q leaves .satelle/scripts; refusing to materialise scripts", short(sha), name)
		}
		mode, kind := fields[0], fields[1]
		if kind != "blob" || (mode != "100644" && mode != "100755" && mode != "100664") {
			return nil, fmt.Errorf("policy %s: .satelle/scripts/%s is not a regular file (mode %s); refusing to materialise scripts", short(sha), name, mode)
		}
		entries = append(entries, entry{name: name, object: fields[2], exec: mode == "100755"})
	}
	dir, err := os.MkdirTemp("", "satelle-scripts-")
	if err != nil {
		return nil, err
	}
	s := &Scripts{Dir: dir, Revision: sha}
	for _, e := range entries {
		data, err := git(repo, "cat-file", "blob", e.object)
		if err == nil {
			err = writeScript(dir, e.name, data, e.exec)
		}
		if err != nil {
			return nil, errors.Join(err, s.Remove())
		}
	}
	return s, nil
}

// writeScript creates name under dir, which must not exist yet: two tree
// entries can never write the same path, nor through a directory of
// another.
func writeScript(dir, name string, data []byte, exec bool) error {
	path := filepath.Join(dir, filepath.FromSlash(name))
	if rel, err := filepath.Rel(dir, path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("script path %q leaves the scripts directory", name)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if exec {
		mode = 0o700
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
