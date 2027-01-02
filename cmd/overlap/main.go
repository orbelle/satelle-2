package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const pathsIn = "integration"

var agentMarks = []string{"CLAUDECODE", "GEMINI_CLI", "GROK_SESSION_ID", "AI_AGENT"}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := overlap(ctx, ".", os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type measured struct {
	pkg, dir, name, program string
	seconds                 string
	covers                  []int32
}

func (m *measured) id() string { return m.pkg + "." + m.name }

func (m *measured) isPath() bool { return m.pkg == pathsIn }

type block struct {
	name string
	size int
}

type measuring struct {
	ctx            context.Context
	root, tmp, to  string
	module         string
	env            []string
	mu             sync.Mutex
	number         map[string]int32
	blocks         []block
	progress       io.Writer
	done, expected int
	failed         []string
}

func overlap(ctx context.Context, root string, args []string, out, progress io.Writer) error {
	flags := flag.NewFlagSet("overlap", flag.ContinueOnError)
	flags.SetOutput(progress)
	to := flags.String("to", "", "keep the coverage profile of each test in this `folder`")
	atOnce := flags.Int("at-once", 2, "how many tests run at once")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *atOnce < 1 {
		return errors.New("-at-once is less than 1")
	}
	tmp, err := os.MkdirTemp("", "overlap-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if *to != "" {
		if err := os.MkdirAll(*to, 0o755); err != nil {
			return err
		}
	}
	m := &measuring{ctx: ctx, root: root, tmp: tmp, to: *to, number: map[string]int32{}, progress: progress}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(agentMarks, name) && (!strings.HasPrefix(name, "SATELLE_") || strings.HasPrefix(name, "SATELLE_TEST_")) {
			m.env = append(m.env, kv)
		}
	}
	module, err := m.tool("go", "list", "-m")
	if err != nil {
		return err
	}
	m.module = strings.TrimSpace(module)
	packages := flags.Args()
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	tests, err := m.tests(packages)
	if err != nil {
		return err
	}
	m.expected = len(tests)
	waiting := make(chan *measured)
	var running sync.WaitGroup
	for range *atOnce {
		running.Go(func() {
			for t := range waiting {
				m.measure(t)
			}
		})
	}
	for _, t := range tests {
		waiting <- t
	}
	close(waiting)
	running.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.table(out, slices.DeleteFunc(tests, func(t *measured) bool { return t.covers == nil }))
	if len(m.failed) != 0 {
		slices.Sort(m.failed)
		return fmt.Errorf("these tests fail alone and are not in the table: %s", strings.Join(m.failed, " "))
	}
	return nil
}

func (m *measuring) tool(name string, args ...string) (string, error) {
	cmd := exec.CommandContext(m.ctx, name, args...)
	cmd.Dir, cmd.Env = m.root, m.env
	var fault strings.Builder
	cmd.Stderr = &fault
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s%s", name, strings.Join(args, " "), err, out, fault.String())
	}
	return string(out), nil
}

func (m *measuring) coverpkg() string { return "-coverpkg=" + m.module + "/..." }

func (m *measuring) tests(packages []string) (all []*measured, err error) {
	listed, err := m.tool("go", slices.Concat([]string{"list", "-f", `{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}} {{.Dir}}{{end}}`}, packages, []string{"./" + pathsIn})...)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(listed), "\n")
	slices.Sort(lines)
	for i, line := range slices.Compact(lines) {
		pkg, dir, _ := strings.Cut(line, " ")
		program := filepath.Join(m.tmp, strconv.Itoa(i)+".test")
		fmt.Fprintf(m.progress, "building the tests of %s\n", pkg)
		if _, err := m.tool("go", "test", "-c", "-cover", m.coverpkg(), "-o", program, pkg); err != nil {
			return nil, err
		}
		list := exec.CommandContext(m.ctx, program, "-test.list", "^Test")
		list.Dir, list.Env = dir, m.env
		names, err := list.Output()
		if err != nil {
			return nil, fmt.Errorf("the tests of %s cannot be listed: %w", pkg, err)
		}
		short := "."
		if pkg != m.module {
			short = strings.TrimPrefix(pkg, m.module+"/")
		}
		for name := range strings.FieldsSeq(string(names)) {
			if strings.HasPrefix(name, "Test") {
				all = append(all, &measured{pkg: short, dir: dir, name: name, program: program})
			}
		}
	}
	return all, nil
}

func (m *measuring) measure(t *measured) {
	if m.ctx.Err() != nil {
		return
	}
	said, err := m.run(t)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.done++
	fmt.Fprintf(m.progress, "%d of %d: %s %ss\n", m.done, m.expected, t.id(), t.seconds)
	if err != nil {
		t.covers = nil
		m.failed = append(m.failed, t.id())
		fmt.Fprintf(m.progress, "%s fails alone: %v\n%s\n", t.id(), err, said)
	}
}

func (m *measuring) run(t *measured) (string, error) {
	own, err := os.MkdirTemp(m.tmp, "run-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(own)
	counters, profile, started := filepath.Join(own, "counters"), filepath.Join(own, "test"), filepath.Join(own, "started")
	if err := os.Mkdir(counters, 0o777); err != nil {
		return "", err
	}
	if err := os.Chmod(counters, 0o777); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(m.ctx, t.program, "-test.run=^"+t.name+"$", "-test.count=1", "-test.v", "-test.timeout=10m", "-test.coverprofile="+profile)
	cmd.Dir = t.dir
	cmd.Env = append(slices.Clone(m.env), "GOCOVERDIR="+counters, strings.TrimSpace("GOFLAGS="+os.Getenv("GOFLAGS")+" -cover "+m.coverpkg()))
	said := &clock{ends: regexp.MustCompile(`(?m)^--- (PASS|SKIP|FAIL): ` + t.name + ` `)}
	cmd.Stdout, cmd.Stderr = said, said
	err = cmd.Run()
	t.seconds = fmt.Sprintf("%.2f", said.ended.Sub(said.began).Seconds())
	if err != nil {
		return said.text.String(), err
	}
	inside, err := os.ReadFile(profile)
	if err != nil {
		return "", err
	}
	profiles := []string{string(inside)}
	wrote, err := os.ReadDir(counters)
	if err != nil {
		return "", err
	}
	if len(wrote) != 0 {
		if _, err := m.tool("go", "tool", "covdata", "textfmt", "-i="+counters, "-o="+started); err != nil {
			return "", err
		}
		others, err := os.ReadFile(started)
		if err != nil {
			return "", err
		}
		profiles = append(profiles, string(others))
	}
	return "", m.join(t, profiles)
}

type clock struct {
	text         bytes.Buffer
	ends         *regexp.Regexp
	began, ended time.Time
}

func (c *clock) Write(said []byte) (int, error) {
	c.text.Write(said)
	if c.began.IsZero() && bytes.Contains(c.text.Bytes(), []byte("=== RUN ")) {
		c.began, c.ended = time.Now(), time.Now()
	}
	if c.ends != nil && c.ends.Match(c.text.Bytes()) {
		c.ended, c.ends = time.Now(), nil
	}
	return len(said), nil
}

func (m *measuring) join(t *measured, profiles []string) error {
	hits := map[int32]bool{}
	for _, profile := range profiles {
		for line := range strings.Lines(profile) {
			if name, count, _ := strings.Cut(line, " "); name != "mode:" {
				size, times, _ := strings.Cut(strings.TrimSpace(count), " ")
				n, err := strconv.Atoi(size)
				if err != nil {
					return fmt.Errorf("a line of the profile cannot be read: %q", line)
				}
				at := m.numberOf(name, n)
				hits[at] = hits[at] || times != "0"
			}
		}
	}
	covers := []int32{}
	for at, hit := range hits {
		if hit {
			covers = append(covers, at)
		}
	}
	t.covers = slices.Clone(covers)
	if m.to == "" {
		return nil
	}
	m.mu.Lock()
	blocks := m.blocks
	m.mu.Unlock()
	var merged []string
	for at, hit := range hits {
		times := 0
		if hit {
			times = 1
		}
		merged = append(merged, fmt.Sprintf("%s %d %d\n", blocks[at].name, blocks[at].size, times))
	}
	slices.Sort(merged)
	name := strings.ReplaceAll(t.id(), "/", "_") + ".cover"
	return os.WriteFile(filepath.Join(m.to, name), []byte("mode: set\n"+strings.Join(merged, "")), 0o644)
}

func (m *measuring) numberOf(name string, size int) int32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, known := m.number[name]
	if !known {
		at, name = int32(len(m.blocks)), strings.Clone(name)
		m.number[name], m.blocks = at, append(m.blocks, block{name, size})
	}
	return at
}

func (m *measuring) table(out io.Writer, tests []*measured) {
	total, times := make([]int, len(tests)), make([]int, len(m.blocks))
	for i, t := range tests {
		for _, at := range t.covers {
			total[i] += m.blocks[at].size
			times[at]++
		}
	}
	fmt.Fprintln(out, strings.Join([]string{"package", "test", "seconds", "statements", "only here", "covers", "covered by", "paths"}, "\t"))
	for i, t := range tests {
		alone, per := 0, map[string]int{}
		covered := make([]bool, len(m.blocks))
		for _, at := range t.covers {
			covered[at] = true
			if times[at] == 1 {
				alone += m.blocks[at].size
			}
			file, _, _ := strings.Cut(m.blocks[at].name, ":")
			per[strings.TrimPrefix(path.Dir(file), m.module+"/")] += m.blocks[at].size
		}
		var covers, by, through []string
		for pkg, n := range per {
			if n != 0 {
				covers = append(covers, fmt.Sprintf("%s=%d", pkg, n))
			}
		}
		slices.Sort(covers)
		nearest, most := "", 0
		for j, other := range tests {
			if i == j {
				continue
			}
			common := 0
			for _, at := range other.covers {
				if covered[at] {
					common += m.blocks[at].size
				}
			}
			switch share := float64(common) / float64(total[i]); {
			case common == 0:
			case other.isPath():
				through = append(through, fmt.Sprintf("%s=%.2f", other.name, share))
			case common == total[i]:
				by = append(by, other.id())
			case common > most:
				nearest, most = fmt.Sprintf("%s=%.4f", other.id(), share), common
			}
		}
		if len(by) == 0 && nearest != "" {
			by = []string{nearest}
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\n", t.pkg, t.name, t.seconds, total[i], alone,
			strings.Join(covers, " "), strings.Join(by, " "), strings.Join(through, " "))
	}
}
