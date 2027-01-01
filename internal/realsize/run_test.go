package realsize

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

var wide = Limits{Memory: 1 << 40, Page: time.Hour, Behind: time.Hour, Ready: time.Hour}

func process(t *testing.T) (pid int, gone chan struct{}, ends func()) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the memory of a process is read from /proc")
	}
	cmd := exec.Command("cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(in, "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	gone = make(chan struct{})
	go func() {
		defer close(gone)
		cmd.Wait()
	}()
	t.Cleanup(func() {
		in.Close()
		<-gone
	})
	return cmd.Process.Pid, gone, func() { in.Close() }
}

func fails(t *testing.T, r *Run, says ...string) {
	t.Helper()
	line, within := r.Line()
	if within || !strings.HasPrefix(line, "failed: ") {
		t.Fatalf("the run does not fail: %s", line)
	}
	for _, part := range says {
		if !strings.Contains(line, part) {
			t.Errorf("the line does not say %q: %s", part, line)
		}
	}
}

func TestARunFailsWhenTheServerEndsByItself(t *testing.T) {
	t.Parallel()
	pid, gone, ends := process(t)
	r, over := Begin(wide), make(chan struct{})
	stop := r.Watch("cat", pid, gone, wide.Memory, func() { close(over) })
	ends()
	<-over
	stop()
	fails(t, r, "satelle-server ended by itself", "after its start")
}

func TestARunFailsWhenTheServerTakesMoreMemoryThanItMay(t *testing.T) {
	t.Parallel()
	pid, gone, _ := process(t)
	limits := wide
	limits.Memory = 1
	r := Begin(limits)
	r.Watch("cat", pid, gone, wide.Memory, func() { t.Error("the server ended") })()
	fails(t, r, "MB of memory, and may use 0 MB, which it passed", "after its start")
}

func TestTheMemoryOfWhatStartsTheServerDoesNotCount(t *testing.T) {
	t.Parallel()
	pid, gone, _ := process(t)
	limits := wide
	limits.Memory = 1
	r := Begin(limits)
	r.Watch("satelle-server", pid, gone, 1, func() { t.Error("the server ended") })()
	if line, within := r.Line(); !within {
		t.Errorf("a program that is not the server fails the run: %s", line)
	}
}

func TestAServerThatPassesTheMemoryOfItsMachineIsEnded(t *testing.T) {
	t.Parallel()
	pid, gone, _ := process(t)
	r, over := Begin(wide), make(chan struct{})
	stop := r.Watch("cat", pid, gone, 1, func() { close(over) })
	<-over
	stop()
	fails(t, r, "satelle-server ended by itself")
}

func opens(t *testing.T, r *Run, times int, says ...string) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	asked := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked == times {
			stop()
			return
		}
		io.WriteString(w, says[min(asked, len(says)-1)])
		asked++
	}))
	defer site.Close()
	page, err := http.NewRequest(http.MethodGet, site.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Opens(ctx, "Stories", page, 0)
	if r.Opened("Stories") < times {
		t.Fatalf("the page was opened %d times, and not %d", r.Opened("Stories"), times)
	}
}

func TestARunFailsWhenAPageTakesLongerThanItMay(t *testing.T) {
	t.Parallel()
	limits := wide
	limits.Page = 1
	r := Begin(limits)
	opens(t, r, 1, "all is well")
	fails(t, r, "the page Stories took ", "and may take 1ns", "after the start of satelle-server")
}

func TestARunFailsWhenAPageSaysForLongerThanItMayThatItIsBehind(t *testing.T) {
	t.Parallel()
	limits := wide
	limits.Behind = 1
	r := Begin(limits)
	opens(t, r, 2, "This page is behind: the events from 7 on are still being read.")
	fails(t, r, "the page Stories said for ", "that it is behind, and may for 1ns", "after the start of satelle-server")
}

func TestARunWithinItsLimitsPassesAndSaysHowNearItCame(t *testing.T) {
	t.Parallel()
	pid, gone, _ := process(t)
	limits := wide
	limits.Behind = 1
	r := Begin(limits)
	stop := r.Watch("cat", pid, gone, wide.Memory, func() { t.Error("the server ended") })
	opens(t, r, 3, "This page is behind: event 7", "all is well", "This page is behind: event 9")
	stop()
	line, within := r.Line()
	for _, part := range []string{"passed: satelle-server used at most ", "the slowest page was Stories with ", "a page was behind for at most 0s"} {
		if !within || !strings.Contains(line, part) {
			t.Errorf("the line does not say %q: %s", part, line)
		}
	}
}
