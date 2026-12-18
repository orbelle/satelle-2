package tui

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

func TestJSONChangesWithoutHeadChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	var out strings.Builder
	n := 0
	read := func(bool) (frame.Frame, error) {
		f := fixture()
		n++
		switch n {
		case 1:
			f.At = "first"
		case 2:
			f.At = "clock only"
		case 3:
			f.At = "expired"
			f.Stories[0].Who = nil
			f.Stories[0].State = "queued"
		default:
			return frame.Frame{}, io.EOF
		}
		return f, nil
	}
	if err := loop(ctx, read, Options{JSON: true}, false, signals{ticks: tick.C}, &out, nil); err != io.EOF {
		t.Fatalf("loop: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 frames: %s", out.String())
	}
	for i, at := range []string{"first", "expired"} {
		var f frame.Frame
		if err := json.Unmarshal([]byte(lines[i]), &f); err != nil || f.At != at {
			t.Fatalf("frame %d: %s", i, lines[i])
		}
	}
}

func TestSelectionFollowsStoryAcrossRefresh(t *testing.T) {
	f := fixture()
	v := View{}
	v.key(f, down)
	v.key(f, '\r')
	next := fixture()
	next.Stories[0].State = "done"
	v.reselect(f, next)
	if v.Selected != 0 || !v.Detail || !strings.Contains(strings.Join(Render(next, v, 80, 12), "\n"), "Retry") {
		t.Fatalf("lost selection: %+v", v)
	}
	finished := fixture()
	finished.Stories[2].State = "done"
	v.reselect(next, finished)
	if v.Detail {
		t.Fatal("switched detail to a different story")
	}
}

// The activity view selects stories and approvals alike; a selected
// approval keeps its detail when the rows above it change.
func TestSelectionFollowsApprovalInActivity(t *testing.T) {
	f := fixture()
	v := View{}
	for range 3 {
		v.key(f, down)
	}
	v.key(f, '\r')
	if got := strings.Join(Render(f, v, 80, 24), "\n"); !strings.Contains(got, "satelle answer req_12345678 ANSWER") {
		t.Fatalf("approval detail:\n%s", got)
	}
	next := fixture()
	next.Stories[0].State = "done"
	v.reselect(f, next)
	if v.Selected != 2 || !v.Detail || !strings.Contains(strings.Join(Render(next, v, 80, 24), "\n"), "Which plan?") {
		t.Fatalf("lost approval selection: %+v", v)
	}
}
