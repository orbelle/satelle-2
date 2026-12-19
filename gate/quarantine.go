package gate

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

type quarantineKey struct{}

type Quarantines struct {
	Held  []factory.Quarantine
	Owned []factory.Quarantine
}

type quarantineScope struct {
	Quarantines
	fresh bool
}

func WithQuarantine(ctx context.Context, q Quarantines, fresh bool) context.Context {
	return context.WithValue(ctx, quarantineKey{}, quarantineScope{Quarantines: Quarantines{Held: slices.Clone(q.Held), Owned: slices.Clone(q.Owned)}, fresh: fresh})
}

func quarantineOf(ctx context.Context) quarantineScope {
	q, _ := ctx.Value(quarantineKey{}).(quarantineScope)
	return q
}

func QuarantineFor(s *factory.State, it *factory.Item) Quarantines {
	exempt := []string{it.ID}
	if it.Train != nil {
		exempt = append(exempt, it.Train.Stories...)
	}
	var q Quarantines
	for _, h := range s.Quarantined(it.Member) {
		if slices.Contains(exempt, h.Fix) {
			q.Owned = append(q.Owned, h)
		} else {
			q.Held = append(q.Held, h)
		}
	}
	return q
}

func (c check) quarantinedAs(t failedTest) (string, bool) {
	for _, q := range c.quarantined {
		if q.Package == t.Package && (q.Test == t.Name || strings.HasPrefix(t.Name, q.Test+"/")) {
			return q.Fix, true
		}
	}
	return "", false
}

func (c check) fixes(t failedTest) (string, bool) {
	for _, q := range c.owned {
		if q.Package == t.Package && (q.Test == t.Name || strings.HasPrefix(t.Name, q.Test+"/") || strings.HasPrefix(q.Test, t.Name+"/")) {
			return q.Fix, true
		}
	}
	return "", false
}

func (c check) skipFlag(dir string) string {
	if len(c.quarantined) == 0 {
		return ""
	}
	module := modulePath(dir)
	var tops []string
	for _, q := range c.quarantined {
		top, _, _ := strings.Cut(q.Test, "/")
		if top != "" && !slices.Contains(tops, top) {
			tops = append(tops, top)
		}
	}
	declared, ok := testDeclarations(dir, tops)
	if module == "" || !ok {
		return ""
	}
	var patterns []string
	for _, q := range c.quarantined {
		top, _, _ := strings.Cut(q.Test, "/")
		own, inModule := packageDir(module, q.Package)
		if top == "" || !inModule || !slices.Equal(declared[top], []string{own}) {
			continue
		}
		if p := RunPattern(q.Test); !slices.Contains(patterns, p) {
			patterns = append(patterns, p)
		}
	}
	if len(patterns) == 0 {
		return ""
	}
	slices.Sort(patterns)
	return "-skip=" + strings.Join(patterns, "|")
}

func (c check) skipEnv(dir string) []string {
	skip := c.skipFlag(dir)
	if skip == "" {
		return nil
	}
	return []string{"GOFLAGS=" + strings.TrimSpace(os.Getenv("GOFLAGS")+" "+skip)}
}

func modulePath(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	lines := bufio.NewScanner(bytes.NewReader(data))
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		rest, ok := strings.CutPrefix(line, "module")
		if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		rest, _, _ = strings.Cut(rest, "//")
		rest = strings.TrimSpace(rest)
		if unquoted, err := strconv.Unquote(rest); err == nil {
			rest = unquoted
		}
		return rest
	}
	return ""
}

func packageDir(module, pkg string) (string, bool) {
	if pkg == module {
		return ".", true
	}
	rel, ok := strings.CutPrefix(pkg, module+"/")
	if !ok || rel == "" {
		return "", false
	}
	return path.Clean(rel), true
}

var testFunc = regexp.MustCompile(`(?m)^func\s+(\w+)\s*\(`)

func testDeclarations(dir string, names []string) (map[string][]string, bool) {
	declared := map[string][]string{}
	err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if file != dir && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, filepath.Dir(file))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for _, m := range testFunc.FindAllSubmatch(data, -1) {
			name := string(m[1])
			if slices.Contains(names, name) && !slices.Contains(declared[name], rel) {
				declared[name] = append(declared[name], rel)
			}
		}
		return nil
	})
	return declared, err == nil
}

func (c check) onBase(parent context.Context, dir string, scripts *policy.Scripts, r *factory.CheckResult, t failedTest, output *capture) ([]string, bool) {
	if fix, own := c.fixes(t); own {
		fmt.Fprintf(output, "\nSATELLE-BASE %s %s is the test %s fixes: not run on the base, not quarantined\n", t.Package, t.Name, fix)
		return nil, false
	}
	if !c.fresh || c.repo == "" || !commitID.MatchString(r.Base) || r.Base == r.Revision || !outsideChange(parent, dir, r.Base, r.Revision, t.Package) {
		return nil, false
	}
	fmt.Fprintf(output, "\nSATELLE-BASE %s %s %s\n", r.Base, t.Package, t.Name)
	var base capture
	passed, runErr := true, error(nil)
	err := Detached(parent, c.repo, r.Base, func(checkout string) error {
		passed, runErr = c.runAlone(parent, checkout, filepath.Dir(checkout), scripts, t, &base)
		return nil
	})
	output.Write(base.data.Bytes())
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
	rep := parseTests(base.data.String())
	i := slices.IndexFunc(rep.Tests, func(o failedTest) bool {
		return o.Package == t.Package && (o.Name == t.Name || strings.HasPrefix(o.Name, t.Name+"/"))
	})
	if i < 0 {
		fmt.Fprintf(output, "SATELLE-BASE the base run failed without reporting %s failing: not quarantined\n", t.Name)
		return nil, false
	}
	return rep.Tests[i].tail(), true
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
