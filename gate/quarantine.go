package gate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

type quarantineKey struct{}

func WithQuarantine(ctx context.Context, q []factory.Quarantine) context.Context {
	return context.WithValue(ctx, quarantineKey{}, slices.Clone(q))
}

func QuarantineOf(ctx context.Context) []factory.Quarantine {
	q, _ := ctx.Value(quarantineKey{}).([]factory.Quarantine)
	return q
}

func (c check) quarantinedAs(t failedTest) (string, bool) {
	for _, q := range c.quarantined {
		if q.Package == t.Package && (q.Test == t.Name || strings.HasPrefix(t.Name, q.Test+"/") || strings.HasPrefix(q.Test, t.Name+"/")) {
			return q.Fix, true
		}
	}
	return "", false
}

func (c check) skipFlag() string {
	var names []string
	for _, q := range c.quarantined {
		top, _, _ := strings.Cut(q.Test, "/")
		if top != "" && !slices.Contains(names, top) {
			names = append(names, top)
		}
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	for i, n := range names {
		names[i] = regexp.QuoteMeta(n)
	}
	return "-skip=^(" + strings.Join(names, "|") + ")$"
}

func (c check) skipEnv() []string {
	skip := c.skipFlag()
	if skip == "" {
		return nil
	}
	return []string{"GOFLAGS=" + strings.TrimSpace(os.Getenv("GOFLAGS")+" "+skip)}
}

func (c check) onBase(parent context.Context, dir string, scripts *policy.Scripts, r *factory.CheckResult, t failedTest, output *capture) ([]string, bool) {
	if c.repo == "" || !commitID.MatchString(r.Base) || r.Base == r.Revision || !outsideChange(parent, dir, r.Base, r.Revision, t.Package) {
		return nil, false
	}
	fmt.Fprintf(output, "\nSATELLE-BASE %s %s %s\n", r.Base, t.Package, t.Name)
	start := output.data.Len()
	passed, runErr := true, error(nil)
	err := Detached(parent, c.repo, r.Base, func(base string) error {
		passed, runErr = c.runAlone(parent, base, filepath.Dir(base), scripts, t, output)
		return nil
	})
	if err == nil {
		err = runErr
	}
	if err != nil {
		fmt.Fprintf(output, "SATELLE-BASE not run: %v\n", err)
		return nil, false
	}
	if passed {
		return nil, false
	}
	lines := strings.Split(strings.TrimRight(string(output.data.Bytes()[min(start, output.data.Len()):]), "\n"), "\n")
	return lines[max(0, len(lines)-FailureLines):], true
}

const depsTemplate = `D {{.Dir}}{{range .EmbedFiles}}
F {{$.Dir}}/{{.}}{{end}}{{range .TestEmbedFiles}}
F {{$.Dir}}/{{.}}{{end}}{{range .XTestEmbedFiles}}
F {{$.Dir}}/{{.}}{{end}}`

func outsideChange(ctx context.Context, dir, base, revision, pkg string) bool {
	changed, err := git(ctx, dir, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base+".."+revision, "--")
	if err != nil {
		return false
	}
	cmd := Command(ctx, dir, "go", "list", "-e", "-deps", "-test", "-f", depsTemplate, pkg)
	listed, err := cmd.Output()
	Finish(cmd)
	if err != nil {
		return false
	}
	roots := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != roots[0] {
		roots = append(roots, real)
	}
	within := func(abs string) (string, bool) {
		for _, root := range roots {
			if rel, err := filepath.Rel(root, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel), true
			}
		}
		return "", false
	}
	dirs, files := map[string]bool{}, map[string]bool{}
	for line := range strings.SplitSeq(string(listed), "\n") {
		kind, path, ok := strings.Cut(line, " ")
		if !ok || path == "" {
			continue
		}
		rel, ok := within(filepath.Clean(path))
		if !ok {
			continue
		}
		if kind == "D" {
			dirs[rel] = true
		} else {
			files[rel] = true
		}
	}
	if len(dirs) == 0 {
		return false
	}
	for path := range strings.SplitSeq(string(changed), "\x00") {
		if path == "" {
			continue
		}
		switch filepath.Base(path) {
		case "go.mod", "go.sum", "go.work", "go.work.sum":
			return false
		}
		if files[path] || dirs[parentDir(path)] {
			return false
		}
		for d := range dirs {
			prefix := d + "/testdata/"
			if d == "." {
				prefix = "testdata/"
			}
			if strings.HasPrefix(path, prefix) {
				return false
			}
		}
	}
	return true
}

func parentDir(path string) string {
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return "."
	}
	return path[:i]
}
