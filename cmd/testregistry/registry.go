package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const registryFile = "testregistry.tsv"
const header = "package\tname\tclass\treference"

const (
	classRequirement    = "requirement"
	classImplementation = "implementation"
	classUnclassified   = "unclassified"
)

type testID struct{ pkg, name string }

type row struct {
	testID
	class, reference string
	line             int
}

func (r row) String() string {
	return r.pkg + "\t" + r.name + "\t" + r.class + "\t" + r.reference
}

func (r row) label() string {
	return fmt.Sprintf("%s %s %s %s", r.pkg, r.name, r.class, r.reference)
}

func isTestName(name string) bool {
	if !strings.HasPrefix(name, "Test") || name == "TestMain" {
		return false
	}
	if len(name) == 4 {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[4:])
	return !unicode.IsLower(r)
}

func isTestFunc(fn *ast.FuncDecl) bool {
	if fn.Recv != nil || !isTestName(fn.Name.Name) || fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
		return false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "T"
}

func scan(root string) ([]testID, error) {
	seen := map[testID]bool{}
	var ids []testID
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			base := d.Name()
			if base == "testdata" || base == "vendor" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := "."
		if rel != "." {
			pkg = "./" + filepath.ToSlash(rel)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !isTestFunc(fn) {
				continue
			}
			id := testID{pkg, fn.Name.Name}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		return nil
	})
	return ids, err
}

var specReference = regexp.MustCompile(`^SPEC (\S.*\S|\S) ([1-9][0-9]*)$`)
var storyReference = regexp.MustCompile(`^(sto_[0-9a-f]+) AC([1-9][0-9]*)$`)

func checkRow(r row) error {
	switch r.class {
	case classRequirement:
		if !specReference.MatchString(r.reference) && !storyReference.MatchString(r.reference) {
			return fmt.Errorf("a requirement names a SPEC statement (SPEC SECTION N) or a story criterion (sto_ID ACN), not %q", r.reference)
		}
	case classImplementation, classUnclassified:
		if r.reference != "" {
			return fmt.Errorf("a %s test names no requirement, but this row names %q", r.class, r.reference)
		}
	default:
		return fmt.Errorf("class %q is not requirement, implementation or unclassified", r.class)
	}
	return nil
}

func parseRegistry(data []byte) ([]row, error) {
	var rows []row
	var problems []string
	seen := map[testID]int{}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(data) == 0 || lines[0] != header {
		return nil, fmt.Errorf("%s: line 1 is not the header %q", registryFile, header)
	}
	for i, text := range lines[1:] {
		n := i + 2
		fields := strings.Split(text, "\t")
		if len(fields) != 4 {
			problems = append(problems, fmt.Sprintf("line %d: %q has %d columns, not 4", n, text, len(fields)))
			continue
		}
		r := row{testID{fields[0], fields[1]}, fields[2], fields[3], n}
		if err := checkRow(r); err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %s: %v", n, r.label(), err))
			continue
		}
		if first, dup := seen[r.testID]; dup {
			problems = append(problems, fmt.Sprintf("line %d: %s repeats line %d", n, r.label(), first))
			continue
		}
		seen[r.testID] = n
		rows = append(rows, r)
	}
	if len(problems) != 0 {
		return nil, fmt.Errorf("%s:\n%s", registryFile, strings.Join(problems, "\n"))
	}
	return rows, nil
}

func generate(tests []testID, previous []row) []row {
	kept := map[testID]row{}
	for _, r := range previous {
		kept[r.testID] = r
	}
	rows := make([]row, 0, len(tests))
	for _, id := range tests {
		r, ok := kept[id]
		if !ok {
			r = row{testID: id, class: classUnclassified}
		}
		r.line = 0
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].pkg != rows[j].pkg {
			return rows[i].pkg < rows[j].pkg
		}
		return rows[i].name < rows[j].name
	})
	return rows
}

func format(rows []row) []byte {
	var b bytes.Buffer
	b.WriteString(header + "\n")
	for _, r := range rows {
		b.WriteString(r.String() + "\n")
	}
	return b.Bytes()
}

func readRegistry(root string) ([]row, bool, error) {
	data, err := os.ReadFile(filepath.Join(root, registryFile))
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	rows, err := parseRegistry(data)
	return rows, true, err
}

func expected(root string) ([]byte, []byte, error) {
	data, err := os.ReadFile(filepath.Join(root, registryFile))
	if err != nil {
		return nil, nil, err
	}
	rows, err := parseRegistry(data)
	if err != nil {
		return data, nil, err
	}
	tests, err := scan(root)
	if err != nil {
		return data, nil, err
	}
	return data, format(generate(tests, rows)), nil
}

func differences(have, want []byte) []string {
	haveLines := strings.Split(strings.TrimSuffix(string(have), "\n"), "\n")
	wantLines := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
	wanted := map[string]bool{}
	for _, l := range wantLines {
		wanted[l] = true
	}
	had := map[string]bool{}
	var out []string
	for i, l := range haveLines {
		had[l] = true
		if !wanted[l] {
			out = append(out, fmt.Sprintf("line %d: %q is not what the generator writes", i+1, l))
		}
	}
	for _, l := range wantLines {
		if !had[l] {
			out = append(out, fmt.Sprintf("missing row: the generator writes %q", l))
		}
	}
	if len(out) == 0 && !bytes.Equal(have, want) {
		out = append(out, "the rows are out of the generator's order (package, then name)")
	}
	return out
}

type spec map[string]int

func readSpec(path string) (spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := spec{}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			section = strings.TrimSpace(strings.TrimPrefix(line, "## "))
		case section != "" && strings.HasPrefix(line, "- "):
			s[section]++
		}
	}
	return s, nil
}

type stories map[string]map[int]bool

var frontMatterID = regexp.MustCompile(`^id\s*=\s*['"](sto_[0-9a-f]+)['"]\s*$`)
var numberedCriterion = regexp.MustCompile(`^([1-9][0-9]*)\. `)
var namedCriterion = regexp.MustCompile(`^- AC([1-9][0-9]*):`)

func readStories(dir string) (stories, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	all := stories{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		id := ""
		criteria := map[int]bool{}
		inCriteria := false
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if m := frontMatterID.FindStringSubmatch(line); m != nil && id == "" {
				id = m[1]
				continue
			}
			if strings.HasPrefix(line, "## ") {
				inCriteria = strings.TrimSpace(strings.TrimPrefix(line, "## ")) == "Acceptance criteria"
				continue
			}
			if !inCriteria {
				continue
			}
			m := numberedCriterion.FindStringSubmatch(line)
			if m == nil {
				m = namedCriterion.FindStringSubmatch(line)
			}
			if m != nil {
				n, _ := strconv.Atoi(m[1])
				criteria[n] = true
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if id != "" {
			all[id] = criteria
		}
	}
	return all, nil
}

func stale(rows []row, s spec, st stories) []string {
	var out []string
	for _, r := range rows {
		if r.class != classRequirement {
			continue
		}
		if m := specReference.FindStringSubmatch(r.reference); m != nil {
			n, _ := strconv.Atoi(m[2])
			if n > s[m[1]] {
				out = append(out, fmt.Sprintf("%s: docs/SPEC.md has no statement %d under ## %s", r.label(), n, m[1]))
			}
			continue
		}
		m := storyReference.FindStringSubmatch(r.reference)
		if st == nil {
			out = append(out, fmt.Sprintf("%s: no story source to find %s in (-stories DIR)", r.label(), m[1]))
			continue
		}
		criteria, ok := st[m[1]]
		if !ok {
			out = append(out, fmt.Sprintf("%s: no story %s", r.label(), m[1]))
			continue
		}
		n, _ := strconv.Atoi(m[2])
		if !criteria[n] {
			out = append(out, fmt.Sprintf("%s: story %s has no criterion AC%d", r.label(), m[1], n))
		}
	}
	return out
}
