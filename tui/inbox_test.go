package tui

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

func inboxFrame() frame.Frame {
	route := []string{"backlog", "code", "done"}
	f := frame.Frame{Factory: "press", Mode: "enforce", Hub: frame.Hub{OK: true}}
	for _, id := range []string{"sto_q0000001", "sto_q0000002", "sto_q0000003", "sto_q0000004", "sto_q0000005", "sto_q0000006", "sto_q0000007"} {
		f.Stories = append(f.Stories, frame.Story{ID: id, Title: "queued", State: "queued", Station: "backlog", Route: route})
	}
	f.Stories = append(f.Stories,
		frame.Story{ID: "sto_run00001", Title: "running", State: "running", Station: "code", Route: route},
		frame.Story{ID: "sto_gate0001", Title: "gates", State: "gates", Station: "code", Route: route},
		frame.Story{ID: "sto_wait0001", Title: "waiting", State: "waiting", Station: "code", Route: route},
		frame.Story{ID: "sto_obs00001", Title: "observed", State: "queued", Station: "backlog", Route: route,
			Findings: []string{"ready: criterion 2 of sha256:abcd must be testable"}},
		frame.Story{ID: "sto_ret00001", Title: "returned", State: "queued", Inbox: "returned", Revision: 2,
			Findings: []string{"ready: field \"description\" must match"}},
		frame.Story{ID: "sto_park0001", Title: "parked", State: "queued", Inbox: "parked", Revision: 1},
		frame.Story{ID: "sto_held0001", Title: "held", State: "held", Inbox: "held", Revision: 3,
			Hold: &frame.Hold{Recovery: "satelle resume sto_held0001"}},
	)
	f.Counts = frame.Count(f.Stories, 0)
	return f
}

func TestInboxAC5StatusAtWidth80ShowsEveryInboxCountWithGatesAndWaits(t *testing.T) {
	lines := Render(inboxFrame(), View{}, 80, 0)
	text := strings.Join(lines, "\n")
	for _, want := range []string{"1 running  1 gates  1 waiting", "3 inbox (1 returned, 1 parked, 1 held, 0 submitted)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status at width 80 lacks %q:\n%s", want, text)
		}
	}
}

func TestInboxAC5QueuedOverflowStaysUnderNextAboveTheInbox(t *testing.T) {
	text := strings.Join(Render(inboxFrame(), View{}, 80, 0), "\n")
	more, heading := strings.Index(text, "more queued (satelle story list)"), strings.Index(text, "Inbox: 3 inbox")
	if more < 0 || heading < 0 || more > heading {
		t.Fatalf("queued overflow not between Next and Inbox:\n%s", text)
	}
	if last := strings.LastIndex(text, "sto_q00000"); last > more || strings.Index(text, "Next (") > more {
		t.Fatalf("queued overflow not after the queued rows:\n%s", text)
	}
}

func TestInboxAC3StatusShowsFindingsOnAPlacedObserveStory(t *testing.T) {
	f := inboxFrame()
	f.Stories = f.Stories[10:11]
	f.Counts = frame.Count(f.Stories, 0)
	text := strings.Join(Render(f, View{}, 80, 0), "\n")
	if !strings.Contains(text, "sto_obs00001") || !strings.Contains(text, "finding: ready: criterion 2 of sha256:abcd") {
		t.Fatalf("placed observe story's findings not shown:\n%s", text)
	}
}

func TestInboxAC5DetailShowsInboxStateRevisionAndFindings(t *testing.T) {
	f := inboxFrame()
	text := strings.Join(detail(f.Stories[11], 80), "\n")
	for _, want := range []string{"Inbox: returned, revision 2", "Finding: ready: field \"description\" must match"} {
		if !strings.Contains(text, want) {
			t.Fatalf("detail lacks %q:\n%s", want, text)
		}
	}
	if d := strings.Join(detail(f.Stories[10], 80), "\n"); !strings.Contains(d, "Finding: ready: criterion 2") {
		t.Fatalf("observe detail lacks findings:\n%s", d)
	}
}
