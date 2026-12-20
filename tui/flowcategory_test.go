package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func categoryFrame() frame.Frame {
	f := fixture()
	categories := []string{"backlog", "plan", "code", "test", "test", "test", "approved", "release"}
	for i := range f.Stories {
		s := &f.Stories[i]
		if s.Station == "" {
			continue
		}
		s.RouteCategories = categories
		s.FlowCategory = categories[slices.Index(s.Route, s.Station)]
	}
	f.Candidates = []frame.Candidate{{ID: "cnd_1a2b3c4d", Workflow: "release", Station: "integration-tests", State: "running",
		Route: []string{"approved-prs", "merge-candidate", "integration-tests", "release", "done"}, FlowCategory: kernel.CategoryIntegrationTest,
		RouteCategories: []string{"approved", "merge", "integration test", "release", "release"}}}
	return f
}

func categoryLines(t *testing.T, lines []string) []string {
	t.Helper()
	at := slices.Index(lines, "flow by category:")
	if at < 0 {
		t.Fatalf("AC4: no flow by category in:\n%s", strings.Join(lines, "\n"))
	}
	var out []string
	for _, line := range lines[at+1:] {
		if !strings.HasPrefix(line, "  ") {
			break
		}
		out = append(out, line)
	}
	return out
}

func TestAC4StatusAndTheTUIShowFlowByTheSameCategoriesInTheSameOrder(t *testing.T) {
	f := categoryFrame()
	want := frame.FlowCategoryLines(frame.FlowByCategory(f))[1:]
	status := categoryLines(t, Status(f, 120))
	v := View{}
	v.key(f, '\t')
	v.key(f, '\t')
	flowView := categoryLines(t, Render(f, v, 120, 0))
	if !slices.Equal(status, want) || !slices.Equal(flowView, want) {
		t.Fatalf("AC4: status\n%s\nflow view\n%s\nwant\n%s", strings.Join(status, "\n"), strings.Join(flowView, "\n"), strings.Join(want, "\n"))
	}
	var order []string
	for _, line := range status {
		if !strings.HasPrefix(line, "    ") {
			order = append(order, strings.TrimSpace(line[:22]))
		}
	}
	if !slices.Equal(order, kernel.FlowCategories) {
		t.Fatalf("AC4: categories %q, want %q", order, kernel.FlowCategories)
	}
	for _, line := range []string{
		"  code                   2  1 running, 1 parked",
		"    code                 2  1 running, 1 parked",
		"  test                   2  1 waiting, 1 held",
		"    unit                 1  1 waiting",
		"    pr                   1  1 held",
		"  integration test       1  1 running",
		"    integration-tests    1  1 running",
		"  backlog                1  1 queued",
		"    unplaced             1  1 queued",
	} {
		if !slices.Contains(status, line) {
			t.Errorf("AC4: status lacks %q:\n%s", line, strings.Join(status, "\n"))
		}
	}
	if slices.Index(status, "    unit                 1  1 waiting") > slices.Index(status, "    pr                   1  1 held") {
		t.Errorf("AC4: stations are not in route order:\n%s", strings.Join(status, "\n"))
	}
}
