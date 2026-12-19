package integration

import (
	"html"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/server/web"
	"github.com/orbelle/satelle/v2/tui"
)

var pageHeader = regexp.MustCompile(`(?s)<dl class="fields" id="header">(.*?)</dl>`)

var pageField = regexp.MustCompile(`<dt>([^<]*)</dt><dd>([^<]*)</dd>`)

func webHeader(t *testing.T, body string) []frame.Field {
	t.Helper()
	m := pageHeader.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the factory page has no header list:\n%s", body)
	}
	var out []frame.Field
	for _, p := range pageField.FindAllStringSubmatch(m[1], -1) {
		out = append(out, frame.Field{Name: html.UnescapeString(p[1]), Value: html.UnescapeString(p[2])})
	}
	return out
}

func tuiHeader(t *testing.T, lines []string) []frame.Field {
	t.Helper()
	var rows []string
	for _, line := range lines {
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "  ") && len(rows) > 0 {
			rows[len(rows)-1] += " " + strings.TrimSpace(line)
			continue
		}
		rows = append(rows, line)
	}
	factoryName, rest, ok := strings.Cut(rows[0], "  policy ")
	policy, hub, ok2 := strings.Cut(rest, "  hub ")
	if !ok || !ok2 {
		t.Fatalf("the TUI's first line is not factory, policy and hub: %q", rows[0])
	}
	out := []frame.Field{{Name: "factory", Value: factoryName}, {Name: "policy", Value: policy}, {Name: "hub", Value: hub}}
	for _, row := range rows[1:] {
		name, value, ok := strings.Cut(row, ": ")
		if !ok {
			t.Fatalf("a TUI header line is not a named field: %q", row)
		}
		out = append(out, frame.Field{Name: name, Value: value})
	}
	return out
}

func TestAC2TheTUIHeaderAndTheWebFactoryPageShowTheSameFieldsWithTheSameNamesAndValues(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	s := &factory.State{Items: map[string]*factory.Item{},
		DriverLease: &factory.DriverLease{Holder: "driver", Host: "nuc", Epoch: 3, Version: "2.2.123", Commit: "abcdef1234", Until: now.Add(time.Minute).UnixMilli()},
		Drivers: map[string]*factory.DriverReport{
			"nuc":   {Host: "nuc", Holder: "driver", MaxParallel: 4, Ready: true, At: now.UnixMilli()},
			"spare": {Host: "spare", Holder: "driver", MaxParallel: 2, Ready: true, At: now.UnixMilli()},
		}}
	f := frame.Build(s, frame.Settings{Now: now, Factory: "press", Mode: "observe"})
	f.Flow = &frame.Flow{Open: 5, Limit: 20}
	if names := fieldNames(f.Header()); !slices.Equal(names, []string{"factory", "policy", "hub", "primary", "hosts", "open work"}) {
		t.Fatalf("AC2: the fixture's header fields %q", names)
	}
	rec := httptest.NewRecorder()
	web.Factory(rec, 200, web.FactoryOf("press", f, now))
	page := webHeader(t, rec.Body.String())
	for _, width := range []int{80, 120, 200} {
		got := tuiHeader(t, tui.Render(f, tui.View{}, width, 0))
		if !slices.Equal(got, page) {
			t.Fatalf("AC2: width %d: the TUI header\n%q\nthe web page\n%q", width, got, page)
		}
	}
	if !slices.Equal(page, f.Header()) {
		t.Fatalf("AC2: the web page\n%q\nthe header model\n%q", page, f.Header())
	}
}

func fieldNames(fs []frame.Field) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Name
	}
	return out
}
