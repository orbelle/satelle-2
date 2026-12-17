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

func (l Line) Tag() string { return fmt.Sprintf("v%d.%d.0", l.Major, l.Minor) }

var lineValue = regexp.MustCompile(`^([0-9]+)\.([0-9]+)$`)

func ReadLine(dotVersion []byte) (Line, error) {
	m := versionLine.FindAllSubmatch(dotVersion, -1)
	if len(m) != 1 {
		return Line{}, errors.New(".version must hold exactly one satelle-hub.version line")
	}
	v := string(m[0][1])
	parts := lineValue.FindStringSubmatch(v)
	if parts == nil {
		return Line{}, fmt.Errorf("satelle-hub.version %q in .version is not MAJOR.MINOR (for example 2.1): the patch number is counted at build time from the landings of main since tag vMAJOR.MINOR.0", v)
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	return Line{Major: major, Minor: minor}, nil
}

type Stamp struct {
	Version string
	Commit  string
	OnMain  bool
	Main    string
}

var mainRefs = []string{"refs/remotes/origin/main", "refs/heads/main"}

func Describe(dir string, line Line, main string) (Stamp, error) {
	commit, err := gitOut(dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Stamp{}, fmt.Errorf("reading the commit: %w", err)
	}
	tag := line.Tag()
	tagged, err := gitOut(dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+tag+"^{commit}")
	if err != nil || tagged == "" {
		return Stamp{}, fmt.Errorf("tag %s is not in %s: the numbering of %s counts from it (git fetch --tags, or tag the first commit of %s on main)", tag, dir, line, line)
	}
	if _, err := gitOut(dir, "merge-base", "--is-ancestor", tagged, commit); err != nil {
		return Stamp{}, fmt.Errorf("tag %s is not an ancestor of %.12s: raise .version or build a commit of %s", tag, commit, line)
	}
	if main == "" {
		for _, ref := range mainRefs {
			if _, err := gitOut(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
				main = ref
				break
			}
		}
	}
	s := Stamp{Commit: commit, Main: main}
	n := 0
	if main == "" {
		count, err := gitOut(dir, "rev-list", "--first-parent", "--count", tagged+".."+commit)
		if n, err = strconv.Atoi(count); err != nil {
			return Stamp{}, fmt.Errorf("counting the commits since %s: %q", tag, count)
		}
	} else {
		chain, err := gitOut(dir, "rev-list", "--first-parent", tagged+".."+main)
		if err != nil {
			return Stamp{}, fmt.Errorf("reading the first-parent history of %s: %w", main, err)
		}
		ancestors, err := gitOut(dir, "rev-list", tagged+".."+commit)
		if err != nil {
			return Stamp{}, fmt.Errorf("reading the history of %.12s: %w", commit, err)
		}
		built := map[string]bool{}
		for _, c := range strings.Fields(ancestors) {
			built[c] = true
		}
		for _, c := range strings.Fields(chain) {
			if built[c] {
				n++
			}
			s.OnMain = s.OnMain || c == commit
		}
		s.OnMain = s.OnMain || commit == tagged
	}
	s.Version = fmt.Sprintf("%d.%d.%d", line.Major, line.Minor, n)
	if !s.OnMain {
		s.Version += "-dev"
	}
	return s, nil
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
