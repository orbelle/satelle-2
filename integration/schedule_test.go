package integration

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	sweeping = "name = \"sweeping\"\nstart = \"sweep\"\n[steps.sweep]\ncommand = \"look\"\npass = \"swept\"\n[steps.swept]\nend = true\n"
	dusted   = "[schedules.dust]\nworkflow = \"sweeping\"\nevery = \"3s\"\non = \"machine\"\nrepository = \"trial\"\n"
	audited  = "[schedules.audit]\nworkflow = \"sweeping\"\nevery = \"3s\"\non = \"factory\"\nrepository = \"trial\"\n"
)

type planned struct {
	Name, Machine string
	Running, Last *struct{ Item string }
	Held          *struct{ By, Reason string }
}

func (m *machine) schedules() []planned {
	m.w.t.Helper()
	var s struct{ Schedules []planned }
	m.reads(&s, "status")
	return s.Schedules
}

func (m *machine) lastRuns(name string) (items []string) {
	m.w.t.Helper()
	for _, s := range m.schedules() {
		if s.Name == name && s.Last != nil {
			items = append(items, s.Last.Item)
		}
	}
	return items
}

func (m *machine) shownAs() string {
	m.w.t.Helper()
	for _, h := range m.status().Joined.Hosts {
		if h.This {
			return fmt.Sprintf("machine-%d", h.ID)
		}
	}
	m.w.t.Fatalf("%s is not among the machines", m.name)
	return ""
}

func (m *machine) issue() string {
	m.w.t.Helper()
	return `<tr class="row" id="` + strings.Replace(m.shownAs(), "machine", "issue-away", 1) + `"`
}

func (r record) slots(schedule string) (made map[string]time.Time) {
	made = map[string]time.Time{}
	for _, e := range r {
		if e.Did == "created" && e.Evidence.Schedule == schedule {
			made[e.Item] = e.At
		}
	}
	return made
}

func TestAFactoryDoesItsRecurringWorkOnEachMachineAndAPersonHoldsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	killed := w.machine("one", w.newer)
	killed.makeFactory("trial", map[string]string{
		"satelle.toml":            settings("trial", "items = 1\nwork_grace = \"1m\""),
		"workflows/sweeping.toml": sweeping + dusted + audited,
	})
	killed.works()
	w.await("the first machine is prime", func() bool { return killed.status().prime() })
	next := w.machine("two", w.newer)
	next.clones("trial")
	next.works()

	w.await("each machine has done its own, and one of them that of the factory", func() bool {
		return len(killed.lastRuns("dust")) == 2 && len(killed.lastRuns("audit")) == 1
	})
	w.await("the page shows the last run of each", func() bool {
		body := w.open("/f/trial/machines?open=schedule-dust&open=schedule-audit")
		return strings.Contains(body, "<h2>Schedules</h2>") && strings.Count(body, "the last run, ended at") == 3
	})

	form := regexp.MustCompile(`(?s)<form class="filters" method="post" action="([^"]+)">(?:[^<]|<[^/]|</[^f])*?>Hold schedule dust</button>`)
	page := w.browser.Open(w.server + "/f/trial/machines?open=schedule-dust")
	action := form.FindStringSubmatch(page.Body)
	if action == nil {
		t.Fatalf("the page offers no hold:\n%s", page.Body)
	}
	w.carriedOut(w.browser.Submit(page, action[1], url.Values{"reason": {"the broom is away"}}))
	held := func(m *machine) bool {
		return slices.ContainsFunc(m.schedules(), func(s planned) bool {
			return s.Name == "dust" && s.Held != nil && s.Held.By == "ann" && s.Held.Reason == "the broom is away"
		})
	}
	w.await("both machines say who holds it and why", func() bool { return held(killed) && held(next) })
	ready := func(m *machine) bool {
		goes := slices.ContainsFunc(m.schedules(), func(s planned) bool { return s.Name == "dust" && s.Running != nil })
		serving := 0
		for _, h := range m.status().Joined.Hosts {
			if h.This || h.Serves {
				serving++
			}
		}
		return !goes && serving == 2
	}
	w.await("nothing of it goes on, and both machines serve", func() bool { return ready(killed) })
	leads, by := killed, []string(nil)
	w.await("what was started by hand ends, also when the prime changed before it was sent", func() bool {
		if next.status().prime() {
			leads = next
		}
		if made := leads.log().slots("dust"); by != nil && !slices.ContainsFunc(by, func(id string) bool { return made[id].IsZero() }) {
			return leads.ended(by...)
		}
		if !ready(leads) {
			return false
		}
		said, err := leads.satelle("schedule", "start", "dust")
		if err != nil {
			return false
		}
		if by = strings.Fields(said); len(by) != 2 {
			t.Fatalf("two machines serve, and the start answers %v", by)
		}
		return false
	})
	before := len(leads.log().slots("dust"))
	one, two := killed.issue(), next.issue()
	w.await("while both machines work Active says that of neither", func() bool {
		body := w.open("/f/trial/")
		return !strings.Contains(body, one) && !strings.Contains(body, two)
	})

	w.await("the server knows all", func() bool { return killed.status().Joined.Unsent == 0 })
	w.kill(killed.serving)
	testutil.KillUnder(t, killed.home, w.said)
	w.await("the other machine is prime", func() bool { return next.status().prime() })
	w.await("Active says that the first does not answer, and that the work goes on", func() bool {
		body := w.open("/f/trial/")
		_, row, found := strings.Cut(body, one)
		row, _, _ = strings.Cut(row, "</tr>")
		return found && strings.Contains(shown(row), "no answer") && strings.Contains(shown(row), "Takes no work, it goes on at") && !strings.Contains(body, two)
	})
	page = w.browser.Open(w.server + "/f/trial/?open=" + url.QueryEscape(regexp.MustCompile(`"(issue-[^"]+)`).FindStringSubmatch(one)[1]))
	_, row, _ := strings.Cut(page.Body, one)
	clears := regexp.MustCompile(`action="(/f/trial/issues/[^"]+)"`).FindStringSubmatch(row)
	named := regexp.MustCompile(`<td class="id"><span data-id="(iss_[0-9a-f]{8})">`).FindStringSubmatch(row)
	if clears == nil || named == nil {
		t.Fatalf("Active offers no clear of the issue, or gives it no ID:\n%s", page.Body)
	}
	if left := w.browser.Follow(w.browser.Submit(page, clears[1], nil)); strings.Contains(left.Body, one) || !strings.Contains(left.Body, "Show 1 cleared") {
		t.Errorf("once its issue was cleared Active is\n%s", left.Body)
	}
	taken := len(next.log().slots("audit"))
	testutil.AwaitFor(t, 10*time.Minute, "the task of the factory goes on there", func() bool { return len(next.log().slots("audit")) >= taken+2 }, w.said, w.runs...)
	log := next.log()
	if n := len(log.slots("dust")); n != before {
		t.Errorf("the schedule on hold made %d tasks more", n-before)
	}
	var at []time.Time
	for _, made := range log.slots("audit") {
		at = append(at, made)
	}
	slices.SortFunc(at, time.Time.Compare)
	for i := 1; i < len(at); i++ {
		if at[i].Sub(at[i-1]) < 3*time.Second {
			t.Errorf("two tasks of the factory were made for one time: %s and %s", at[i-1], at[i])
		}
	}
	for id := range log.slots("audit") {
		if n := log.times(id, "finished", "sweep"); n > 1 {
			t.Errorf("the task %s was done %d times", id, n)
		}
	}
	second := next.shownAs()
	w.stop(next.serving)
	w.await("the page Status shows that the second is gone", func() bool {
		return strings.Contains(w.opened("status", second), "State gone")
	})
	if body := w.open("/f/trial/"); strings.Contains(body, two) || !strings.Contains(body, one) {
		t.Errorf("once the second was stopped in order Active is\n%s", body)
	}
	killed.serve()
	record := "/f/trial/issues/" + named[1]
	w.await("the issue has ended once the first machine works again", func() bool {
		return strings.Contains(w.open("/f/trial/issues"), `href="`+record+`"`) && !strings.Contains(w.open("/f/trial/"), one)
	})
	found := w.browser.Follow(w.browser.Open(w.server + "/f/trial/stories?q=" + named[1]))
	if text := shown(found.Body); found.URL.Path != record || !strings.Contains(text, "no answer") || !strings.Contains(text, "cleared by ann") || !strings.Contains(text, "Ended 20") {
		t.Errorf("the search for the ended issue leads to %s with\n%s", found.URL, found.Body)
	}
}
