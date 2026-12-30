package integration

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/browsertest"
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

func rowOf(body, says string) (key, row string) {
	for _, m := range regexp.MustCompile(`(?s)<tr class="row" id="([^"]+)">.*?</tr>`).FindAllStringSubmatch(body, -1) {
		if strings.Contains(shown(m[0]), says) {
			return m[1], shown(m[0])
		}
	}
	return "", ""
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
	view := func() *browsertest.Page {
		active := w.browser.Open(w.server + "/f/trial/")
		return w.browser.Click(w.browser.Click(active, "Tasks 1"), "sweeping")
	}
	w.await("the view of the task lists the last runs of each schedule", func() bool {
		for _, name := range []string{"dust", "audit"} {
			runs := killed.lastRuns(name)
			body := view().Body
			if slices.ContainsFunc(runs, func(id string) bool { return !strings.Contains(body, `<tr class="row" id="s-`+id+`"`) }) {
				return false
			}
		}
		return true
	})

	form := regexp.MustCompile(`(?s)<form class="filters" method="post" action="([^"]+)">(?:[^<]|<[^/]|</[^f])*?>Hold schedule dust</button>`)
	page := view()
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
	one, two := killed.shownAs(), next.shownAs()
	const silent = "no answer"
	w.await("while both machines work Active says that of neither", func() bool {
		key, _ := rowOf(w.open("/f/trial/"), silent)
		return key == ""
	})

	w.await("the server knows all", func() bool { return killed.status().Joined.Unsent == 0 })
	w.kill(killed.serving)
	testutil.KillUnder(t, killed.home, w.said)
	w.await("the other machine is prime", func() bool { return next.status().prime() })
	limit, row := "", ""
	w.await("Active has the first that does not answer among the actions, as a limit with its number", func() bool {
		limit, row = rowOf(w.open("/f/trial/"), silent)
		return strings.HasPrefix(limit, "trouble-")
	})
	number := strings.TrimPrefix(limit, "trouble-")
	if !strings.HasPrefix(row, number+" ") || !strings.Contains(row, " limit orchestrator ") {
		t.Errorf("the row of the first machine says %q", row)
	}
	record := "/f/trial/needs/" + number
	page = w.browser.Open(w.server + record)
	if text := shown(page.Body); !strings.Contains(text, "Takes no work, it goes on at") {
		t.Errorf("the opened limit does not say that the work goes on:\n%s", text)
	}
	if left := w.browser.Follow(w.browser.Submit(page, record+"/clear", nil)); strings.Contains(left.Body, limit) || !strings.Contains(left.Body, "Show 1 cleared") {
		t.Errorf("once the limit was cleared Active is\n%s", left.Body)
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
	w.stop(next.serving)
	w.await("the page Status shows that the second is gone", func() bool {
		return strings.Contains(w.opened("status", two), "State gone")
	})
	w.await("with no prime Active says that the first machine does not answer, though its limit was cleared", func() bool {
		key, row := rowOf(w.open("/f/trial/"), silent)
		return key == one && strings.Contains(row, "operator")
	})
	if body := w.open("/f/trial/"); strings.Contains(body, `id="`+two+`"`) {
		t.Errorf("once the second was stopped in order Active is\n%s", body)
	}
	killed.serve()
	w.await("nothing of it is under Actions once the first machine works again", func() bool {
		body := w.open("/f/trial/")
		key, _ := rowOf(body, silent)
		return key == "" && !strings.Contains(body, " cleared</a>")
	})
	found := w.browser.Follow(w.browser.Open(w.server + "/f/trial/stories?q=" + number))
	if text := shown(found.Body); found.URL.Path != record || !strings.Contains(text, silent) || !strings.Contains(text, "This action is over, since 20") || !strings.Contains(text, "Ended 20") {
		t.Errorf("the search for the ended limit leads to %s with\n%s", found.URL, found.Body)
	}
}
