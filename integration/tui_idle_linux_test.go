package integration

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const userHZ = 100

func cpuTime(t *testing.T, pid int) time.Duration {
	t.Helper()
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	var ticks int64
	for _, f := range fields[11:13] {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		ticks += n
	}
	return time.Duration(ticks) * time.Second / userHZ
}

func TestTUIAC1AC2IdleUsesUnderOnePercentOfACoreAndAChangeRedrawsWithinTwoSeconds(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	root := testutil.TempDir(t)
	c.expect(0, root, "init")
	c.confirm(root, c.run(root, true, "+++\ntitle='First'\n+++\n", "story", "new", "-"))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, "tui", "--json")
	cmd.Dir, cmd.Env = root, commandEnv(t, c.env...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	frames := make(chan string, 64)
	go func() {
		defer close(frames)
		lines := bufio.NewScanner(stdout)
		lines.Buffer(nil, 1<<24)
		for lines.Scan() {
			frames <- lines.Text()
		}
	}()
	next := func(within time.Duration, what string) string {
		t.Helper()
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatalf("tui exited waiting for %s", what)
			}
			return f
		case <-time.After(within):
			t.Fatalf("no frame within %s for %s", within, what)
		}
		return ""
	}
	if first := next(10*time.Second, "the first frame"); !strings.Contains(first, "First") {
		t.Fatalf("first frame: %s", first)
	}
	const idle = 5 * time.Second
	before := cpuTime(t, cmd.Process.Pid)
	time.Sleep(idle)
	used := cpuTime(t, cmd.Process.Pid) - before
	t.Logf("AC1: %s of CPU over %s idle", used, idle)
	if used*100 >= idle {
		t.Fatalf("AC1: the idle tui used %s of CPU over %s, 1%% or more of a core", used, idle)
	}
	select {
	case f := <-frames:
		t.Fatalf("AC1: a frame while idle: %.200s", f)
	default:
	}
	c.run(root, true, "+++\ntitle='Second'\n+++\n", "story", "new", "-")
	at := time.Now()
	for {
		f := next(2*time.Second-time.Since(at), "the new story")
		if strings.Contains(f, "Second") {
			t.Logf("AC2: redrawn %s after the story was raised", time.Since(at).Round(time.Millisecond))
			break
		}
	}
	if since := time.Since(at); testutil.Overran(since, 2*time.Second) {
		t.Fatalf("AC2: redrawn %s after the change", since)
	}
}
