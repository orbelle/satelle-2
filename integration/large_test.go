package integration

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

type figure struct{ measured, limit int }

type opening struct{ statements, bytes figure }

const changedStory = "sto_00000007"

var (
	mainPages = []struct {
		name, path   string
		shows        []string
		first, again opening
		sent         figure
	}{
		{"Active", "/f/trial/", []string{`>Stories <span class="count">200</span>`, "for the operator: 0, running: 20, next: 0", "The title of a story"},
			opening{figure{9, 10}, figure{860_708, 1_300_000}}, opening{figure{9, 10}, figure{855_215, 1_300_000}}, figure{21_551, 32_000}},
		{"Stories", "/f/trial/stories", []string{`<span class="count">200 / 2000</span>`, `>Running <span class="count">20</span>`, `>prose <span class="count">180</span>`},
			opening{figure{12, 18}, figure{865_082, 1_300_000}}, opening{figure{12, 18}, figure{859_301, 1_300_000}}, figure{71_813, 105_000}},
		{"Machines", "/f/trial/machines", []string{`<h1>Machines <span class="count">12</span></h1>`, "nut-11"},
			opening{figure{15, 20}, figure{4_476_075, 5_400_000}}, opening{figure{15, 20}, figure{874_531, 1_300_000}}, figure{13_496, 20_000}},
		{"an open story", "/f/trial/stories/" + changedStory, []string{"The title of a story", `<tr id="e`},
			opening{figure{20, 27}, figure{4_547_178, 5_500_000}}, opening{figure{20, 27}, figure{945_127, 1_400_000}}, figure{60_687, 90_000}},
	}
	oneChange  = figure{1_391_648, 2_100_000}
	byTheClock = figure{3_928, 6_000}
)

func TestASignedInPersonOpensTheMainPagesOfALargeFactoryWithinTheirLimits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.db = cloudtest.Large(t)
	direct := w.db.Server
	var asked *cloudtest.Asked
	w.db.Server, asked = cloudtest.Asks(t, direct)
	w.serveThePages()
	server := w.services[0]

	quiet := func() {
		t.Helper()
		asked.Take()
		w.await("satelle-server asks nothing but by the clock", func() bool {
			if asked.Seen().Rounds < 2 {
				return false
			}
			return asked.Take().Statements == 0
		})
	}
	within := func(what string, got int, of figure) {
		t.Helper()
		t.Logf("%s: %d, measured %d, limit %d", what, got, of.measured, of.limit)
		if got > of.limit {
			t.Errorf("%s: %d, which is over the limit of %d", what, got, of.limit)
		}
	}
	opens := func(path string) string {
		t.Helper()
		page := w.browser.Open(w.server + path)
		if page.Status != http.StatusOK || strings.Contains(page.Body, "being read") || strings.Contains(page.Body, "cannot be read") {
			t.Fatalf("%s answers %d:\n%s", path, page.Status, page.Body)
		}
		return page.Body
	}
	behind := func(body string) bool { return strings.Contains(body, "late=1") || strings.Contains(body, "is behind") }

	for _, p := range mainPages {
		server.kill()
		server.start()
		for _, o := range []struct {
			when string
			opening
		}{{"first", p.first}, {"again", p.again}} {
			quiet()
			body := opens(p.path)
			cost := asked.Take()
			if behind(body) || slices.ContainsFunc(p.shows, func(want string) bool { return !strings.Contains(body, want) }) {
				t.Fatalf("%s does not show the factory:\n%s", p.name, body)
			}
			within(p.name+", "+o.when+", statements", cost.Statements, o.statements)
			within(p.name+", "+o.when+", bytes from the database", cost.Bytes, o.bytes)
			within(p.name+", "+o.when+", bytes sent", len(body), p.sent)
		}
	}

	story := mainPages[len(mainPages)-1]
	quiet()
	cloudtest.Change(t, direct, changedStory, "mood:changed")
	last := cloudtest.Cost{}
	w.await("satelle-server has worked the change in", func() bool {
		seen := asked.Seen()
		if seen.Statements != last.Statements {
			last = seen
		}
		return last.Statements != 0 && seen.Rounds >= last.Rounds+2
	})
	if body := opens(story.path); behind(body) || !strings.Contains(body, "mood:changed") {
		t.Fatalf("the page does not show the change:\n%s", body)
	}
	within("one change, bytes from the database", asked.Take().Bytes, oneChange)

	quiet()
	w.await("satelle-server looked again by the clock, with no page opened", func() bool {
		seen := asked.Seen()
		return seen.Looks >= 1 && seen.Rounds >= 2
	})
	if seen := asked.Seen(); seen.Statements != 0 || seen.Bytes != 0 {
		t.Errorf("with no page opened %+v is counted", seen)
	}
	within("the largest answer to a question of the clock, in bytes", asked.Seen().LargestByTheClock, byTheClock)
}
