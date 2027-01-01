package realsize

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	looks = 100 * time.Millisecond
	again = 500 * time.Millisecond
)

type Limits struct {
	Memory              int64
	Page, Behind, Ready time.Duration
}

type most struct {
	page string
	took time.Duration
	at   time.Duration
}

type Run struct {
	limits Limits
	began  time.Time

	mu       sync.Mutex
	peak     int64
	over     time.Duration
	slowest  most
	behind   most
	opened   map[string]int
	failures []string
}

func Begin(limits Limits) *Run {
	return &Run{limits: limits, began: time.Now(), opened: map[string]int{}}
}

func (r *Run) since() time.Duration { return time.Since(r.began) }

func (r *Run) Fails(what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, fmt.Sprintf("%s %s after its start", what, shown(r.since())))
}

func (r *Run) Watch(name string, pid int, gone <-chan struct{}, whole int64, ended func()) (stop func()) {
	told, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			used, peak := memory(name, pid)
			r.holds(peak)
			if used > whole {
				syscall.Kill(pid, syscall.SIGKILL)
			}
			select {
			case <-gone:
				r.mu.Lock()
				last := r.peak
				r.mu.Unlock()
				r.Fails(fmt.Sprintf("satelle-server ended by itself, with at most %d MB of memory seen before,", last>>20))
				ended()
				return
			case <-told:
				return
			case <-time.After(looks):
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(told)
		<-done
	})
}

func (r *Run) holds(peak int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if peak > r.limits.Memory && r.peak <= r.limits.Memory {
		r.over = r.since()
	}
	r.peak = max(r.peak, peak)
}

var sizes = regexp.MustCompile(`(?m)^Vm(HWM|RSS|Swap):\s+(\d+) kB$`)

func memory(name string, pid int) (used, peak int64) {
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if !strings.HasPrefix(string(status), "Name:\t"+name+"\n") {
		return 0, 0
	}
	for _, size := range sizes.FindAllSubmatch(status, -1) {
		kb, _ := strconv.ParseInt(string(size[2]), 10, 64)
		if string(size[1]) == "HWM" {
			peak = kb << 10
		} else {
			used += kb << 10
		}
	}
	return used, max(used, peak)
}

func Late(body string) bool {
	return strings.Contains(body, "is behind") || strings.Contains(body, "late=1") || strings.Contains(body, "is being read")
}

func Shown(ctx context.Context, page *http.Request) (body string, whole bool) {
	answer, err := http.DefaultTransport.RoundTrip(page.Clone(ctx))
	if err != nil {
		return "", false
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	return string(text), err == nil && answer.StatusCode == http.StatusOK
}

func (r *Run) Opens(ctx context.Context, name string, page *http.Request, each time.Duration) {
	rests := func(d time.Duration) bool {
		select {
		case <-time.After(d):
			return true
		case <-ctx.Done():
			return false
		}
	}
	var late time.Time
	for ok := true; ok; ok = rests(each) {
		asked := time.Now()
		body, whole := Shown(ctx, page)
		for !whole && rests(again) {
			body, whole = Shown(ctx, page)
		}
		r.took(name, time.Since(asked), whole)
		switch {
		case !whole:
		case !Late(body):
			late = time.Time{}
		case late.IsZero():
			late = time.Now()
		default:
			r.lags(name, time.Since(late))
		}
	}
}

func (r *Run) took(name string, took time.Duration, whole bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if whole {
		r.opened[name]++
	}
	if took > r.slowest.took && (whole || took > r.limits.Page) {
		r.slowest = most{name, took, r.since()}
	}
}

func (r *Run) lags(name string, took time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if took > r.behind.took {
		r.behind = most{name, took, r.since()}
	}
}

func (r *Run) Opened(name string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opened[name]
}

func shown(d time.Duration) string { return d.Round(10 * time.Millisecond).String() }

func (r *Run) Line() (line string, within bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	passed := append([]string(nil), r.failures...)
	if r.peak > r.limits.Memory {
		passed = append(passed, fmt.Sprintf("satelle-server used %d MB of memory, and may use %d MB, which it passed %s after its start", r.peak>>20, r.limits.Memory>>20, shown(r.over)))
	}
	if r.slowest.took > r.limits.Page {
		passed = append(passed, fmt.Sprintf("the page %s took %s, and may take %s, %s after the start of satelle-server", r.slowest.page, shown(r.slowest.took), r.limits.Page, shown(r.slowest.at)))
	}
	if r.behind.took > r.limits.Behind {
		passed = append(passed, fmt.Sprintf("the page %s said for %s that it is behind, and may for %s, %s after the start of satelle-server", r.behind.page, shown(r.behind.took), r.limits.Behind, shown(r.behind.at)))
	}
	if len(passed) != 0 {
		return "failed: " + strings.Join(passed, "; "), false
	}
	return fmt.Sprintf("passed: satelle-server used at most %d MB of memory, the slowest page was %s with %s, and a page was behind for at most %s",
		r.peak>>20, r.slowest.page, shown(r.slowest.took), shown(r.behind.took)), true
}
