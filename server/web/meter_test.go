package web

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

func flowFrame(counts map[string][]string) frame.Frame {
	var f frame.Frame
	route := []string{"code", "unit", "review"}
	categories := []string{kernel.CategoryCode, kernel.CategoryTest, kernel.CategoryApproved}
	for at, station := range route {
		for i, state := range counts[station] {
			f.Stories = append(f.Stories, frame.Story{ID: fmt.Sprintf("sto_%s%02d", station, i), State: state, Station: station, Route: route,
				RouteCategories: categories, FlowCategory: categories[at]})
		}
	}
	return f
}

func repeat(state string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = state
	}
	return out
}

func flowRow(t *testing.T, f frame.Frame, category string) string {
	t.Helper()
	flow := panel(t, renderFactory(t, FactoryOf("my-repo", f, time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC))), "flow")
	m := regexp.MustCompile(`<tr class="flow-category"><td class="name">(?:<details><summary>)?` + category + `(?:</summary>.*?</details>)?</td>.*?</tr>`).FindString(flow)
	if m == "" {
		t.Fatalf("no flow row for %s:\n%s", category, flow)
	}
	return m
}

func dashCSS(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../web/assets/static/css/dash.css")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var segment = regexp.MustCompile(`<span class="seg seg-([a-z]+)">`)

func segmentsOf(row string) []string {
	var out []string
	for _, m := range segment.FindAllStringSubmatch(row, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestAC1MeterSegmentsAreGreenThenYellowThenRed(t *testing.T) {
	for _, n := range []int{1, 5, 6, 10, 11, MeterCap} {
		row := flowRow(t, flowFrame(map[string][]string{"code": repeat("queued", n)}), "code")
		segs := segmentsOf(row)
		if len(segs) != n {
			t.Fatalf("AC1: %d items drew %d segments:\n%s", n, len(segs), row)
		}
		for i, level := range segs {
			want := LevelNormal
			switch {
			case i+1 > 10:
				want = LevelOver
			case i+1 > 5:
				want = LevelBusy
			}
			if level != want {
				t.Errorf("AC1: %d items, segment %d is %s, want %s", n, i+1, level, want)
			}
		}
	}
	for level, colour := range map[string]string{LevelNormal: "--state-running", LevelBusy: "--state-waiting", LevelOver: "--state-held"} {
		if !strings.Contains(dashCSS(t), fmt.Sprintf(".seg-%s { color: var(%s); }", level, colour)) {
			t.Errorf("AC1: segment %s is not coloured %s", level, colour)
		}
	}
}

func TestAC2RowPastTheCapIsDrawnAtTheCapAndStatesN(t *testing.T) {
	n := MeterCap + 7
	row := flowRow(t, flowFrame(map[string][]string{"code": repeat("queued", n)}), "code")
	if got := len(segmentsOf(row)); got != MeterCap {
		t.Errorf("AC2: %d items drew %d segments, want the cap %d:\n%s", n, got, MeterCap, row)
	}
	if !strings.Contains(row, fmt.Sprintf(`<td class="num">%d</td>`, n)) || !strings.Contains(row, fmt.Sprintf("%d items, over", n)) {
		t.Errorf("AC2: the row does not state %d:\n%s", n, row)
	}
}

func TestAC3RowStatesCountAndLevelInWords(t *testing.T) {
	for n, words := range map[int]string{1: "1 item, normal", 5: "5 items, normal", 6: "6 items, busy", 10: "10 items, busy", 11: "11 items, over"} {
		row := flowRow(t, flowFrame(map[string][]string{"code": repeat("queued", n)}), "code")
		if !strings.Contains(row, `<span class="meter" aria-hidden="true">`) {
			t.Errorf("AC3: the meter is not hidden from assistive reading:\n%s", row)
		}
		visible := regexp.MustCompile(`<span class="meter" aria-hidden="true">.*?</span></span>|<[^>]+>`).ReplaceAllString(row, " ")
		if !strings.Contains(visible, words) {
			t.Errorf("AC3: %d items read without colour lack %q: %s", n, words, visible)
		}
	}
}

func TestAC4ItemStatesStayInTheStatesColumn(t *testing.T) {
	states := append(append(repeat("running", 2), repeat("held", 1)...), repeat("queued", 9)...)
	row := flowRow(t, flowFrame(map[string][]string{"unit": states}), kernel.CategoryTest)
	cells := regexp.MustCompile(`<td[^>]*>(.*?)</td>`).FindAllStringSubmatch(row, -1)
	if len(cells) != 4 {
		t.Fatalf("AC4: the row has %d cells, want category, items, load and states:\n%s", len(cells), row)
	}
	if cells[3][1] != "2 running, 1 held, 9 queued" {
		t.Errorf("AC4: the states column reads %q", cells[3][1])
	}
	if strings.Contains(cells[2][0], "tone-") || strings.Contains(cells[2][1], "running") || strings.Contains(cells[2][1], "held") {
		t.Errorf("AC4: the load cell carries item states: %s", cells[2][0])
	}
}
