package serverload

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

const metricsPort = "9090"

const RefusedStory = "sto_00000000"

type CPUResult struct {
	Commit   string        `json:"commit"`
	Run      time.Duration `json:"run_ns"`
	Steady   time.Duration `json:"steady_cpu_ns"`
	Share    float64       `json:"steady_share"`
	Commands int           `json:"steady_commands"`
	Took     time.Duration `json:"steady_command_mean_ns"`
	Refused  int           `json:"refused"`
	Burst    time.Duration `json:"burst_cpu_ns"`
	Profiled bool          `json:"profiled"`
	Sealed   bool          `json:"burst_seal_time"`
	Top      string        `json:"burst_top,omitempty"`
}

func (s *Stack) CPU(ctx context.Context) (time.Duration, error) {
	var stat string
	if s.cgroup != "" {
		b, err := os.ReadFile(filepath.Join(s.cgroup, "cpu.stat"))
		if err != nil {
			return 0, err
		}
		stat = string(b)
	} else {
		out, err := docker(ctx, "exec", s.server, "cat", "/sys/fs/cgroup/cpu.stat")
		if err != nil {
			return 0, err
		}
		stat = out
	}
	return cgroupCPU(stat)
}

func cgroupCPU(stat string) (time.Duration, error) {
	sc := bufio.NewScanner(strings.NewReader(stat))
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "usage_usec "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return 0, err
			}
			return time.Duration(n) * time.Microsecond, nil
		}
	}
	return 0, fmt.Errorf("cpu.stat carries no usage_usec: %q", stat)
}

func (s *Stack) Profile(ctx context.Context, d time.Duration) ([]byte, error) {
	if s.MetricsURL == "" {
		return nil, fmt.Errorf("satelle-server runs without its metrics address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/debug/pprof/profile?seconds=%d", s.MetricsURL, int(d/time.Second)), nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the CPU profile answered %d: %s", resp.StatusCode, b)
	}
	return b, nil
}

func ProfileTop(ctx context.Context, dir string, profile []byte) (string, error) {
	file := filepath.Join(dir, "cpu.pprof")
	if err := os.WriteFile(file, profile, 0o600); err != nil {
		return "", err
	}
	out, err := exec.CommandContext(ctx, "go", "tool", "pprof", "-top", "-cum", "-nodefraction=0", "-nodecount=100000", file).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go tool pprof: %v\n%s", err, out)
	}
	return string(out), nil
}

func BuildAt(ctx context.Context, dir, out, rev string) error {
	src := filepath.Join(dir, "src-"+strings.NewReplacer("/", "-", ".", "-").Replace(rev))
	if err := os.MkdirAll(src, 0o700); err != nil {
		return err
	}
	top, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("the repository to build %s from: %v", rev, err)
	}
	archive := exec.CommandContext(ctx, "git", "archive", "--format=tar", rev)
	archive.Dir = strings.TrimSpace(string(top))
	var tar bytes.Buffer
	archive.Stdout = &tar
	var stderr bytes.Buffer
	archive.Stderr = &stderr
	if err := archive.Run(); err != nil {
		return fmt.Errorf("git archive %s: %v\n%s", rev, err, stderr.String())
	}
	extract := exec.CommandContext(ctx, "tar", "-x", "-C", src)
	extract.Stdin = &tar
	if b, err := extract.CombinedOutput(); err != nil {
		return fmt.Errorf("extract %s: %v\n%s", rev, err, b)
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags", "-X main.Commit="+rev, "-o", out, "./cmd/satelle-server")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build satelle-server at %s: %v\n%s", rev, err, b)
	}
	return nil
}

func Burst(ctx context.Context, url string, tokens Tokens, n int) (int, error) {
	c, err := hub.NewClient(url, tokens.Driver)
	if err != nil {
		return 0, err
	}
	refused := 0
	for range n {
		_, err := c.Command(ctx, hub.Command{Op: factory.OpStoryTag, Item: RefusedStory, Add: []string{"refused"}})
		switch {
		case err == nil:
			return refused, fmt.Errorf("tagging the unknown story %s was not refused", RefusedStory)
		case ctx.Err() != nil:
			return refused, ctx.Err()
		case strings.Contains(err.Error(), "no story "+RefusedStory):
			refused++
		default:
			return refused, err
		}
	}
	return refused, nil
}

func MeasureCPU(ctx context.Context, dir, rev string, l Limits) (*CPUResult, string, error) {
	bin := filepath.Join(dir, "satelle-server")
	build := func() error { return BuildAt(ctx, dir, bin, rev) }
	if rev == "" {
		build = func() error { return Build(ctx, bin, "worktree") }
	}
	if err := build(); err != nil {
		return nil, "", err
	}
	lg, err := Generate(filepath.Join(dir, "ledger"), l)
	if err != nil {
		return nil, "", err
	}
	s, err := Start(ctx, bin, l)
	if err != nil {
		return nil, "", err
	}
	defer s.Close()
	if _, err := Seed(ctx, s.URL, s.Tokens.Owner, lg); err != nil {
		return nil, s.Logs(), err
	}
	r := &CPUResult{Commit: cmp.Or(rev, "worktree")}
	var mu sync.Mutex
	var start time.Time
	var before, from time.Duration
	var steadyErr error
	samples, err := DriveSteady(ctx, s.URL, s.Tokens, lg.Stories, l, func(at time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		before, steadyErr = s.CPU(ctx)
		start, from = time.Now(), at
	})
	if err != nil {
		return nil, s.Logs(), err
	}
	mu.Lock()
	r.Run = time.Since(start)
	after, err := s.CPU(ctx)
	switch {
	case steadyErr != nil:
		err = steadyErr
	case start.IsZero():
		err = fmt.Errorf("the followers did not catch up within the %s run", l.Run)
	}
	mu.Unlock()
	if err != nil {
		return nil, s.Logs(), err
	}
	r.Steady, r.Share = after-before, float64(after-before)/float64(r.Run)
	var took time.Duration
	for _, x := range samples {
		if x.Kind == KindCommand && x.Err == "" && x.At >= from {
			r.Commands++
			took += x.Took
		}
	}
	if r.Commands > 0 {
		r.Took = took / time.Duration(r.Commands)
	}
	if l.Refused == 0 {
		return r, s.Logs(), nil
	}
	var profile []byte
	var profileErr error
	var wg sync.WaitGroup
	if l.Profile {
		wg.Add(1)
		go func() {
			defer wg.Done()
			profile, profileErr = s.Profile(ctx, 10*time.Second)
		}()
	}
	if before, err = s.CPU(ctx); err != nil {
		return nil, s.Logs(), err
	}
	r.Refused, err = Burst(ctx, s.URL, s.Tokens, l.Refused)
	if err != nil {
		wg.Wait()
		return nil, s.Logs(), err
	}
	if after, err = s.CPU(ctx); err != nil {
		return nil, s.Logs(), err
	}
	r.Burst = after - before
	wg.Wait()
	if !l.Profile {
		return r, s.Logs(), nil
	}
	if profileErr != nil {
		return nil, s.Logs(), profileErr
	}
	if r.Top, err = ProfileTop(ctx, dir, profile); err != nil {
		return nil, s.Logs(), err
	}
	r.Profiled, r.Sealed = true, strings.Contains(r.Top, "factory.checkSeal2")
	return r, s.Logs(), nil
}
