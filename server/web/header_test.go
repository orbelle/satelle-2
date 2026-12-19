package web

import (
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

var headerList = regexp.MustCompile(`(?s)<dl class="fields" id="header">(.*?)</dl>`)

var headerPair = regexp.MustCompile(`<dt>([^<]*)</dt><dd>([^<]*)</dd>`)

func headerPairs(body string) []frame.Field {
	m := headerList.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	var out []frame.Field
	for _, p := range headerPair.FindAllStringSubmatch(m[1], -1) {
		out = append(out, frame.Field{Name: p[1], Value: p[2]})
	}
	return out
}

func TestAC2TheFactoryPageShowsTheHeaderFieldsWithTheirNamesAndValues(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	f := frame.Frame{Factory: "press", Policy: "b3f45682aec0ffee", Mode: "observe", Hub: frame.Hub{OK: true}, View: "all",
		Primary: &frame.Primary{Holder: "driver", Host: "nuc", Epoch: 3, Version: "2.2.123", Commit: "abcdef1234", Until: "2026-12-19T13:00:00Z", Live: true},
		Hosts:   []factory.HostLoad{{Host: "nuc", Running: 1, MaxParallel: 4, Primary: true, Ready: true}, {Host: "spare", MaxParallel: 2, Ready: true}},
		Flow:    &frame.Flow{Open: 5, Limit: 20}}
	body := renderFactory(t, FactoryOf("press", f, now))
	want := f.Header()
	for i := range want {
		want[i].Name, want[i].Value = esc(want[i].Name), esc(want[i].Value)
	}
	if got := headerPairs(body); !slices.Equal(got, want) {
		t.Fatalf("AC2: the page's header\n%q\nwant\n%q\n%s", got, want, body)
	}
}
