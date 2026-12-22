package release

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type Line struct{ Major, Minor int }

func (l Line) String() string { return fmt.Sprintf("%d.%d", l.Major, l.Minor) }

var lineValue = regexp.MustCompile(`^([0-9]+)\.([0-9]+)$`)

func ReadLine(dotVersion []byte) (Line, error) {
	m := versionLine.FindAllSubmatch(dotVersion, -1)
	if len(m) != 1 {
		return Line{}, errors.New(".version must hold exactly one satelle-hub.version line")
	}
	v := string(m[0][1])
	parts := lineValue.FindStringSubmatch(v)
	if parts == nil {
		return Line{}, fmt.Errorf("satelle-hub.version %q in .version is not MAJOR.MINOR (for example 2.1): the patch number is counted at build time on the released branch, from the commit that began the line", v)
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	return Line{Major: major, Minor: minor}, nil
}

type Stamp struct {
	Version  string
	Commit   string
	OnBranch bool
}

const DefaultBranch = "main"

func Describe(dir string, line Line, branch string) (Stamp, error) {
	commit, err := gitOut(dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Stamp{}, fmt.Errorf("reading the commit: %w", err)
	}
	if shallow, err := gitOut(dir, "rev-parse", "--is-shallow-repository"); err != nil || shallow != "false" {
		return Stamp{}, fmt.Errorf("%s does not hold the whole history, so the commits of %s cannot be counted (git fetch --unshallow)", dir, line)
	}
	ref, err := branchRef(dir, branch)
	if err != nil {
		return Stamp{}, err
	}
	s := Stamp{Commit: commit}
	start, err := began(dir, line, ref)
	if err != nil {
		return Stamp{}, err
	}
	n := 0
	if start != "" {
		chain, err := gitOut(dir, "rev-list", "--first-parent", start+".."+ref)
		if err != nil {
			return Stamp{}, fmt.Errorf("reading the first parents of %s: %w", ref, err)
		}
		ancestors, err := gitOut(dir, "rev-list", start+".."+commit)
		if err != nil {
			return Stamp{}, fmt.Errorf("reading the history of %.12s: %w", commit, err)
		}
		built := map[string]bool{}
		for _, c := range strings.Fields(ancestors) {
			built[c] = true
		}
		s.OnBranch = commit == start
		for _, c := range strings.Fields(chain) {
			if built[c] {
				n++
			}
			s.OnBranch = s.OnBranch || c == commit
		}
	}
	s.Version = fmt.Sprintf("%d.%d.%d", line.Major, line.Minor, n)
	if !s.OnBranch {
		s.Version += "-dev"
	}
	return s, nil
}

func branchRef(dir, branch string) (string, error) {
	for _, ref := range []string{"refs/remotes/origin/" + branch, "refs/heads/" + branch} {
		if _, err := gitOut(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return ref, nil
		}
	}
	return "", fmt.Errorf("branch %s is neither on origin nor local in %s", branch, dir)
}

func began(dir string, line Line, ref string) (string, error) {
	changes, err := gitOut(dir, "log", "--first-parent", "--format=%H", ref, "--", ".version")
	if err != nil {
		return "", fmt.Errorf("reading the changes of .version on %s: %w", ref, err)
	}
	start := ""
	for _, c := range strings.Fields(changes) {
		held, err := gitOut(dir, "show", c+":.version")
		if err == nil {
			var at Line
			if at, err = ReadLine([]byte(held)); err == nil && at == line {
				start = c
				continue
			}
		}
		if start != "" {
			break
		}
	}
	return start, nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

type Version struct {
	Major, Minor, Patch int
	Dev                 bool
}

var versionValue = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-\S+)?$`)

func Parse(s string) (Version, bool) {
	m := versionValue.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, false
	}
	var v Version
	v.Major, _ = strconv.Atoi(m[1])
	v.Minor, _ = strconv.Atoi(m[2])
	v.Patch, _ = strconv.Atoi(m[3])
	v.Dev = m[4] != ""
	return v, true
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Dev {
		s += "-dev"
	}
	return s
}

func (v Version) Less(w Version) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	if v.Minor != w.Minor {
		return v.Minor < w.Minor
	}
	return v.Patch < w.Patch
}

func Behind(installed, latest Version) int {
	if !installed.Less(latest) {
		return 0
	}
	if installed.Major == latest.Major && installed.Minor == latest.Minor {
		return latest.Patch - installed.Patch
	}
	return latest.Patch + 1
}
