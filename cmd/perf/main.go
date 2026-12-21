package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/build"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/orbelle/satelle/v2/internal/perf"
)

const (
	usage      = "usage: perf [-rounds N] BASE | perf load -h"
	buildSlots = 4
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "load" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := LoadMain(ctx, os.Args[2:], os.Stdout)
		stop()
		os.Exit(code)
	}
	fl := flag.NewFlagSet("perf", flag.ContinueOnError)
	rounds := fl.Int("rounds", 3, "most runs of a perf test on each side, interleaved; a package runs again only while HEAD exceeds BASE")
	if err := fl.Parse(os.Args[1:]); err != nil || fl.NArg() != 1 || *rounds < 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := Run(ctx, ".", fl.Arg(0), *rounds, os.Stdout)
	stop()
	os.Exit(code)
}

type side struct {
	name string
	root string
	pkgs map[string][]string
	bins map[string]string
	best map[string]perf.Sample
	from map[string]string
	fail map[string]string
}

func exceeding(head, base *side) []string {
	pkgs := map[string]bool{}
	for key, h := range head.best {
		if b, ok := base.best[key]; ok && h.Exceeds(b.Value) {
			pkgs[head.from[key]] = true
		}
	}
	return sortedKeys(pkgs)
}

func Run(ctx context.Context, dir, base string, rounds int, out io.Writer) int {
	say := func(format string, a ...any) { fmt.Fprintf(out, "perf: "+format+"\n", a...) }
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		say("not in a git work tree: %v", err)
		return 2
	}
	rev, err := git(root, "rev-parse", "--verify", "--quiet", base+"^{commit}")
	if err != nil {
		say("no commit %s: %v", base, err)
		return 2
	}
	tmp, err := os.MkdirTemp("", "satelle-perf-")
	if err != nil {
		say("%v", err)
		return 2
	}
	defer os.RemoveAll(tmp)
	baseRoot := filepath.Join(tmp, "base")
	if err := extract(root, rev, baseRoot); err != nil {
		say("extracting %s: %v", base, err)
		return 2
	}
	head := &side{name: "HEAD", root: root}
	bas := &side{name: "BASE " + shortRev(rev), root: baseRoot}
	failed := false
	for _, s := range []*side{head, bas} {
		s.best, s.from, s.fail, s.bins = map[string]perf.Sample{}, map[string]string{}, map[string]string{}, map[string]string{}
		if s.pkgs, err = Packages(s.root); err != nil {
			say("listing the perf tests of %s: %v", s.name, err)
			return 2
		}
	}
	if len(head.pkgs) == 0 {
		say("HEAD has no test behind the perf build tag")
		return 0
	}
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		builds = make(chan struct{}, buildSlots)
	)
	for i, pkg := range sortedKeys(head.pkgs) {
		for _, s := range []*side{head, bas} {
			if s.pkgs[pkg] == nil {
				continue
			}
			bin := filepath.Join(tmp, fmt.Sprintf("%s-%d.test", strings.Fields(s.name)[0], i))
			wg.Add(1)
			go func() {
				defer wg.Done()
				builds <- struct{}{}
				b, err := goTest(ctx, s.root, "-c", "-trimpath", "-tags", "perf", "-o", bin, "./"+pkg)
				<-builds
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					say("%s: %s does not build with the perf tag: %v\n%s", s.name, pkg, err, b)
					if s == head {
						failed = true
					}
					return
				}
				s.bins[pkg] = bin
			}()
		}
	}
	wg.Wait()
	pending, ran := sortedKeys(head.pkgs), 0
	for ; ran < rounds && len(pending) > 0 && ctx.Err() == nil; ran++ {
		if ran > 0 {
			say("round %d of %d: measuring again %s, where HEAD exceeds %s", ran+1, rounds, strings.Join(pending, " "), bas.name)
		}
		for _, pkg := range pending {
			order := []*side{bas, head}
			if ran%2 == 1 {
				order = []*side{head, bas}
			}
			for _, s := range order {
				s.runOnce(ctx, pkg)
			}
		}
		pending = exceeding(head, bas)
	}
	if ctx.Err() != nil {
		say("stopped: %v", context.Cause(ctx))
		return 2
	}
	for _, key := range sortedKeys(head.fail) {
		say("FAIL %s at HEAD: %s", key, head.fail[key])
		failed = true
	}
	for _, key := range sortedKeys(bas.fail) {
		say("%s at %s: %s; not compared", key, bas.name, bas.fail[key])
	}
	for _, key := range sortedKeys(head.best) {
		h := head.best[key]
		b, ok := bas.best[key]
		switch {
		case !ok:
			say("%s %s: %s at HEAD, no measurement at %s", h.Test, h.Metric, num(h.Value), bas.name)
		case h.Exceeds(b.Value):
			say("FAIL %s %s: %s at HEAD exceeds %s at %s by more than %sx and %s", h.Test, h.Metric, num(h.Value), num(b.Value), bas.name, num(h.Ratio), num(h.Floor))
			failed = true
		default:
			say("ok %s %s: %s at HEAD, %s at %s (ratio %s, floor %s)", h.Test, h.Metric, num(h.Value), num(b.Value), bas.name, num(h.Ratio), num(h.Floor))
		}
	}
	if failed {
		say("fail against %s", bas.name)
		return 1
	}
	say("pass against %s, best of %d interleaved round(s)", bas.name, ran)
	return 0
}

var failLine = regexp.MustCompile(`(?m)^\s*--- FAIL: (Test\S+)`)

func (s *side) runOnce(ctx context.Context, pkg string) {
	bin, names := s.bins[pkg], s.pkgs[pkg]
	if bin == "" || ctx.Err() != nil {
		return
	}
	cmd := exec.CommandContext(ctx, bin, "-test.run", "^("+strings.Join(names, "|")+")$", "-test.count=1", "-test.timeout=30m")
	cmd.Dir = filepath.Join(s.root, pkg)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	for _, line := range strings.Split(stdout.String(), "\n") {
		if sample, ok := perf.Parse(line); ok {
			if b, seen := s.best[sample.Key()]; !seen || sample.Value < b.Value {
				s.best[sample.Key()] = sample
			}
			s.from[sample.Key()] = pkg
		}
	}
	if err == nil {
		return
	}
	text := stdout.String() + stderr.String()
	tests := failLine.FindAllStringSubmatch(text, -1)
	if len(tests) == 0 {
		s.fail[pkg] = fmt.Sprintf("%v\n%s", err, tail(text))
		return
	}
	for _, m := range tests {
		s.fail[m[1]] = fmt.Sprintf("failed in %s\n%s", pkg, tail(text))
	}
}

var testFunc = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]*)\(t \*testing\.T\)`)

func Packages(root string) (map[string][]string, error) {
	plain := build.Default
	tagged := build.Default
	tagged.BuildTags = append(slices.Clone(tagged.BuildTags), "perf")
	pkgs := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dir := filepath.Dir(path)
		withTag, err := tagged.MatchFile(dir, d.Name())
		if err != nil || !withTag {
			return err
		}
		without, err := plain.MatchFile(dir, d.Name())
		if err != nil || without {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for _, m := range testFunc.FindAllSubmatch(src, -1) {
			pkgs[rel] = append(pkgs[rel], string(m[1]))
		}
		return nil
	})
	for _, names := range pkgs {
		slices.Sort(names)
	}
	return pkgs, err
}

func extract(root, rev, dst string) error {
	cmd := exec.Command("git", "archive", "--format=tar", rev)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	untarErr := untar(pipe, dst)
	_, _ = io.Copy(io.Discard, pipe)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return untarErr
}

func untar(r io.Reader, dst string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(filepath.FromSlash(h.Name))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("archive entry %q leaves the tree", h.Name)
		}
		path := filepath.Join(dst, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)&0o777|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(h.Linkname, path); err != nil {
				return err
			}
		}
	}
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func goTest(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"test"}, args...)...)
	cmd.Dir = dir
	return cmd.CombinedOutput()
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

func tail(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
