package main

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var runnerMeasure = regexp.MustCompile(strings.Join([]string{
	`pg_current_wal`, `pg_wal_lsn_diff`, `pg_stat_wal`, `pg_stat_database`, `pg_stat_bgwriter`, `pg_database_size`,
	`time\.Since\(`, `runtime\.ReadMem` + `Stats`, `Get` + `rusage`, `testing\.AllocsPerRun`, `testing\.Benchmark\(`,
	`"github\.com/orbelle/satelle/v2/internal/` + `perf"`, `/proc/loadavg`, `/proc/meminfo`,
}, "|"))

type measuringTest struct {
	File, Test, Measure string
}

func (m measuringTest) String() string {
	return m.File + ": " + m.Test + " reads " + m.Measure
}

func measuringTests(dir string, names []string, ctx build.Context) ([]measuringTest, error) {
	type fn struct {
		file, measure string
		refs          []string
	}
	funcs := map[string]*fn{}
	var tests []string
	importsPerf := map[string]string{}
	fset := token.NewFileSet()
	for _, name := range names {
		ok, err := ctx.MatchFile(dir, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, imp := range file.Imports {
			if m := runnerMeasure.FindString(imp.Path.Value); m != "" {
				importsPerf[name] = m
			}
		}
		for _, decl := range file.Decls {
			d, ok := decl.(*ast.FuncDecl)
			if !ok || d.Body == nil {
				continue
			}
			f := &fn{file: name, measure: runnerMeasure.FindString(string(src[fset.Position(d.Body.Pos()).Offset:fset.Position(d.Body.End()).Offset]))}
			ast.Inspect(d.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Ident:
					f.refs = append(f.refs, n.Name)
				case *ast.SelectorExpr:
					f.refs = append(f.refs, n.Sel.Name)
				}
				return true
			})
			key := d.Name.Name
			if prev, ok := funcs[key]; ok {
				prev.refs = append(prev.refs, f.refs...)
				if prev.measure == "" {
					prev.measure = f.measure
				}
				continue
			}
			funcs[key] = f
			if d.Recv == nil && strings.HasPrefix(key, "Test") && key != "TestMain" {
				tests = append(tests, key)
			}
		}
	}
	var found []measuringTest
	for _, test := range tests {
		seen := map[string]bool{test: true}
		queue := []string{test}
		for len(queue) > 0 {
			f := funcs[queue[0]]
			queue = queue[1:]
			if f.measure != "" {
				found = append(found, measuringTest{File: filepath.Join(dir, funcs[test].file), Test: test, Measure: f.measure})
				break
			}
			for _, ref := range f.refs {
				if _, ok := funcs[ref]; ok && !seen[ref] {
					seen[ref] = true
					queue = append(queue, ref)
				}
			}
		}
		if len(found) == 0 || found[len(found)-1].Test != test {
			if m, ok := importsPerf[funcs[test].file]; ok {
				found = append(found, measuringTest{File: filepath.Join(dir, funcs[test].file), Test: test, Measure: m})
			}
		}
	}
	return found, nil
}

func perfContext() build.Context {
	ctx := build.Default
	ctx.BuildTags = append(append([]string(nil), ctx.BuildTags...), "perf")
	return ctx
}

func runnerMeasuringTests(t *testing.T, root string) (normal, perfBuild []measuringTest) {
	t.Helper()
	dirs := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			dirs[filepath.Dir(path)] = append(dirs[filepath.Dir(path)], d.Name())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(dirs))
	for dir := range dirs {
		keys = append(keys, dir)
	}
	sort.Strings(keys)
	for _, dir := range keys {
		n, err := measuringTests(dir, dirs[dir], build.Default)
		if err != nil {
			t.Fatal(err)
		}
		normal = append(normal, n...)
		p, err := measuringTests(dir, dirs[dir], perfContext())
		if err != nil {
			t.Fatal(err)
		}
		perfBuild = append(perfBuild, p...)
	}
	return normal, perfBuild
}

func TestAC3NoTestInTheNormalBuildReadsARunnerWideMeasure(t *testing.T) {
	normal, perfBuild := runnerMeasuringTests(t, filepath.Join("..", ".."))
	for _, m := range perfBuild {
		t.Logf("AC3: perf build: %s", m)
	}
	for _, m := range normal {
		t.Errorf("AC3: %s in the build go test runs without the perf tag; a WAL, timing or memory ratio measures the runner, so move it behind //go:build perf", m)
	}
	var wal bool
	for _, m := range perfBuild {
		if m.Test == "TestAC2TheSameCommandsWriteTheSameWALAt500And20000Items" {
			wal = true
		}
	}
	if !wal {
		t.Error("AC3: the WAL ratio of server/ledgerpg is not listed as a perf build test")
	}
}

func TestAC3TheRunnerMeasureCheckFollowsHelpersAndSparesThePerfBuild(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"wal_test.go": "package x\n\nfunc measure(db *DB) float64 { return db.q(`SELECT pg_wal_" + "lsn_diff(1)`) }\n\n" +
			"func cost(db *DB) float64 { return measure(db) }\n\nfunc TestWALRatio(t *testing.T) { _ = cost(nil) }\n\nfunc TestRowBytes(t *testing.T) { _ = rows(nil) }\n\nfunc rows(db *DB) int { return 1 }\n",
		"meter_test.go":      "package x\n\nfunc TestMeter(t *testing.T) { run(t, walMeter) }\n\nfunc run(t *testing.T, m func()) {}\n",
		"meter_perf_test.go": "//go:build perf\n\npackage x\n\nfunc walMeter() { _ = `SELECT pg_current_" + "wal_insert_lsn()` }\n\nfunc TestMemory(t *testing.T) { runtime.ReadMem" + "Stats(nil) }\n",
		"clock_test.go":      "package x\n\nfunc TestClock(t *testing.T) { start := time.Now(); _ = time." + "Since(start) }\n",
	}
	var names []string
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	listed := func(ctx build.Context) map[string]bool {
		found, err := measuringTests(dir, names, ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, m := range found {
			out[m.Test] = true
		}
		return out
	}
	normal := listed(build.Default)
	for test, want := range map[string]bool{"TestWALRatio": true, "TestClock": true, "TestRowBytes": false, "TestMeter": false, "TestMemory": false} {
		if normal[test] != want {
			t.Errorf("AC3: the normal build lists %s: %v, want %v (%v)", test, normal[test], want, normal)
		}
	}
	perfBuild := listed(perfContext())
	for _, test := range []string{"TestWALRatio", "TestMeter", "TestMemory", "TestClock"} {
		if !perfBuild[test] {
			t.Errorf("AC3: the perf build does not list %s (%v)", test, perfBuild)
		}
	}
}
