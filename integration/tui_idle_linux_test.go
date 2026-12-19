package integration

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

type watchedTUI struct {
	c      *cli
	root   string
	pid    int
	frames chan string
}

func startTUI(t *testing.T) *watchedTUI {
	t.Helper()
	c := newCLI(t)
	root := testutil.TempDir(t)
	c.expect(0, root, "init")
	c.confirm(root, c.run(root, true, "+++\ntitle='First'\n+++\n", "story", "new", "-"))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, c.bin, "tui", "--json")
	cmd.Dir, cmd.Env = root, commandEnv(t, c.env...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	w := &watchedTUI{c: c, root: root, pid: cmd.Process.Pid, frames: make(chan string, 64)}
	go func() {
		defer close(w.frames)
		lines := bufio.NewScanner(stdout)
		lines.Buffer(nil, 1<<24)
		for lines.Scan() {
			w.frames <- lines.Text()
		}
	}()
	if first := w.next(t, 30*time.Second, "the first frame"); !strings.Contains(first, "First") {
		t.Fatalf("first frame: %s", first)
	}
	return w
}

func (w *watchedTUI) next(t *testing.T, within time.Duration, what string) string {
	t.Helper()
	select {
	case f, ok := <-w.frames:
		if !ok {
			t.Fatalf("tui exited waiting for %s", what)
		}
		return f
	case <-time.After(within):
		t.Fatalf("no frame within %s for %s", within, what)
	}
	return ""
}

func (w *watchedTUI) noFrame(t *testing.T) {
	t.Helper()
	select {
	case f := <-w.frames:
		t.Fatalf("AC1: a frame while idle: %.200s", f)
	default:
	}
}

func (w *watchedTUI) raiseSecond(t *testing.T) {
	t.Helper()
	w.c.run(w.root, true, "+++\ntitle='Second'\n+++\n", "story", "new", "-")
}

func (w *watchedTUI) awaitSecond(t *testing.T, within time.Duration) {
	t.Helper()
	for !strings.Contains(w.next(t, within, "the new story"), "Second") {
	}
}

const tuiIdle = 5 * time.Second

func TestTUIAC1AC2IdleDrawsNoFrameAndAChangeRedraws(t *testing.T) {
	t.Parallel()
	w := startTUI(t)
	time.Sleep(tuiIdle)
	w.noFrame(t)
	w.raiseSecond(t)
	w.awaitSecond(t, time.Minute)
}
