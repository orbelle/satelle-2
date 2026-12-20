package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

type dashFixture struct {
	state *factory.State
	now   time.Time
	ids   map[string]string
}

func dashLedger(t *testing.T) dashFixture {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	f.Origin.Host = "nuc"
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "unit"}, "unit": {Next: "done"},
			"done": {Terminal: true}}}}}
	proc.Name, proc.Members = "my-repo", map[string]kernel.Member{"self": {}}
	rev := strings.Repeat("a", 40)
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil }); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, title := range []string{"Running", "Gates", "Waiting", "Held", "Parked", "Queued"} {
		now = now.Add(time.Minute)
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids[title] = r.ID
	}
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "Landed", Origin: "bootstrap", State: "done", Revision: "abc1234"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	a, err := f.Claim("bob", factory.Claim{Item: ids["Running"], Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Bind(ids["Running"], a.Lease.Epoch, "sess-1"); err != nil {
		t.Fatal(err)
	}
	b, err := f.Claim("bob", factory.Claim{Item: ids["Gates"], Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	tip := strings.Repeat("b", 40)
	if err := f.RecordWorktree("bob", ids["Gates"], b.Lease.Epoch, "story/"+ids["Gates"], rev); err != nil {
		t.Fatal(err)
	}
	if err := f.Push("bob", ids["Gates"], b.Lease.Epoch, "", tip); err != nil {
		t.Fatal(err)
	}
	if err := f.PushConfirmed("bob", ids["Gates"], b.Lease.Epoch, tip); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Present("bob", ids["Gates"], b.Lease.Epoch, tip); err != nil {
		t.Fatal(err)
	}
	h, err := f.Claim("bob", factory.Claim{Item: ids["Held"], Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := f.HoldContained(ids["Held"], h.Lease.Epoch, "wrote /tmp/outside"); err != nil || !held {
		t.Fatalf("hold: %v %v", held, err)
	}
	if err := f.Park("bob", ids["Parked"], "waiting on the vendor's API"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	report := &factory.DriverStatus{Build: "release", Agents: []factory.ReportedAgent{{Agent: "claude", Availability: "available"},
		{Agent: "gemini", Availability: "cooling", Until: "2026-12-18T10:00:00Z", Cause: "quota"}}}
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "nuc", Version: "2.1.0", Commit: "0123456789abcdef0123", Report: report}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.Items[ids["Waiting"]].CheckWait = &factory.CheckWait{Gate: "unit", Cause: "quota"}
	s.Items[ids["Waiting"]].Station = "unit"
	cand := &factory.Item{ID: "cnd_aaaaaaaa", Kind: "candidate", Member: "self", Workflow: "release", Station: "merge-candidate",
		Train: &factory.Train{Stories: []string{ids["Gates"], ids["Running"]}, Revision: tip},
		Hold:  &factory.Hold{Station: "merge-candidate", Obligation: "gate-failed", Evidence: `{"cause":"gate-failed","why":"integration failed"}`}}
	s.Items[cand.ID] = cand
	s.Events = append(s.Events, factory.Event{Sequence: uint64(len(s.Events) + 1), Operation: factory.OpTrainOpen, Subject: cand.ID,
		Hash: "sha256:" + strings.Repeat("c", 64)})
	return dashFixture{state: s, now: now.Add(90 * time.Second), ids: ids}
}

func statusJSON(t *testing.T, s *factory.State, now time.Time) frame.Frame {
	t.Helper()
	data, err := json.Marshal(frame.Build(s, frame.Settings{Now: now}))
	if err != nil {
		t.Fatal(err)
	}
	var out frame.Frame
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func renderFactory(t *testing.T, v FactoryView) string {
	t.Helper()
	rec := httptest.NewRecorder()
	Factory(rec, 200, v)
	return rec.Body.String()
}

func panel(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `<section class="panel`)
	for start >= 0 && !strings.HasPrefix(body[start:], fmt.Sprintf(`<section class="panel" id="%s">`, id)) &&
		!strings.HasPrefix(body[start:], fmt.Sprintf(`<section class="panel span-all" id="%s">`, id)) {
		next := strings.Index(body[start+1:], `<section class="panel`)
		if next < 0 {
			start = -1
			break
		}
		start += next + 1
	}
	if start < 0 {
		t.Fatalf("no panel %s:\n%s", id, body)
	}
	end := strings.Index(body[start:], "</section>")
	return body[start : start+end]
}

func esc(s string) string { return template.HTMLEscapeString(s) }

func sinceAge(t *testing.T, s frame.Story, now time.Time) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s.Since)
	if err != nil {
		t.Fatalf("AC1: %s has no since in status --json: %q", s.ID, s.Since)
	}
	return Ago(now.Sub(at))
}

func TestAC1AC8EveryPanelShowsTheStatusJSONData(t *testing.T) {
	x := dashLedger(t)
	status := statusJSON(t, x.state, x.now)
	byTitle := map[string]frame.Story{}
	for _, s := range status.Stories {
		byTitle[s.Title] = s
	}
	for title, state := range map[string]string{"Running": "running", "Gates": "gates", "Waiting": "waiting", "Held": "held",
		"Parked": "parked", "Queued": "queued", "Landed": "done"} {
		if got := byTitle[title].State; got != state {
			t.Fatalf("AC8: fixture %s is %q in status --json, want %s", title, got, state)
		}
	}
	body := renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now))

	driver := panel(t, body, "driver")
	p := status.Primary
	for _, want := range []string{"version</dt><dd>" + p.Version, "commit</dt><dd>" + p.Commit[:12], "build</dt><dd>" + p.Build,
		"yes, primary on " + p.Host, p.Reported + " (1m ago)"} {
		if !strings.Contains(driver, want) {
			t.Errorf("AC1: the driver panel lacks %q:\n%s", want, driver)
		}
	}
	if strings.Contains(driver, "No driver is reporting") {
		t.Errorf("AC2: a fresh report shows as missing:\n%s", driver)
	}

	agents := panel(t, body, "agents")
	if len(p.Agents) != 2 {
		t.Fatalf("AC8: status --json carries agents %+v", p.Agents)
	}
	for _, a := range p.Agents {
		if !regexp.MustCompile(`<td class="name">` + a.Agent + `</td><td class="name tone-[a-z]+">` + a.State + `</td>`).MatchString(agents) {
			t.Errorf("AC1: the agents panel lacks %s %s:\n%s", a.Agent, a.State, agents)
		}
	}
	if !strings.Contains(agents, "until 2026-12-18T10:00:00Z (quota)") || !strings.Contains(agents, "tone-held") {
		t.Errorf("AC1: the cooling agent's availability:\n%s", agents)
	}

	flow := panel(t, body, "flow")
	counts, stations := map[string]int{}, map[string]int{}
	for _, s := range status.Stories {
		if s.State != "done" && s.State != "cancelled" && s.Inbox == "" {
			counts[s.FlowCategory]++
			stations[s.Station]++
		}
	}
	if counts["code"] == 0 || counts["test"] == 0 {
		t.Fatalf("AC1: status --json carries no flow categories: %v", counts)
	}
	for category, n := range counts {
		if !regexp.MustCompile(`(?s)<summary>` + category + `</summary>.*?</details></td><td class="num">` + fmt.Sprint(n) + `</td>`).MatchString(flow) {
			t.Errorf("AC1: the flow panel lacks %s with %d:\n%s", category, n, flow)
		}
	}
	for station, n := range stations {
		if !strings.Contains(flow, fmt.Sprintf(`<span class="name">%s</span> <span class="num">%d</span>`, station, n)) {
			t.Errorf("AC1: the flow panel lacks station %s with %d:\n%s", station, n, flow)
		}
	}
	if strings.Index(flow, ">code<") > strings.Index(flow, ">unit<") {
		t.Errorf("AC1: the flow panel does not follow the route:\n%s", flow)
	}

	progress := panel(t, body, "in-progress")
	for _, title := range []string{"Running", "Gates", "Waiting"} {
		s := byTitle[title]
		step := 0
		for i, st := range s.Route {
			if st == s.Station {
				step = i + 1
			}
		}
		wants := []string{s.ID, s.Title, `<td class="name">` + s.Station + "</td>", ">" + s.State + "</td>",
			fmt.Sprintf(`<progress max="%d" value="%d"`, len(s.Route), step), fmt.Sprintf("%d/%d", step, len(s.Route)),
			fmt.Sprintf("r%d/%d", s.Round, s.Rejections), `datetime="` + s.Since + `"`, ">" + sinceAge(t, s, x.now) + "</time>"}
		if s.Who != nil {
			wants = append(wants, s.Who.Person+"@"+s.Who.Host)
		}
		if s.Waiting != nil {
			wants = append(wants, esc(*s.Waiting))
		}
		for _, want := range wants {
			if !strings.Contains(progress, want) {
				t.Errorf("AC1: in progress lacks %q for %s:\n%s", want, title, progress)
			}
		}
	}

	held := panel(t, body, "held")
	for _, title := range []string{"Held", "Parked"} {
		s := byTitle[title]
		for _, want := range []string{s.ID, s.Title, ">" + s.State + "</td>", "why: " + esc(s.Hold.Reason), `datetime="` + s.Since + `"`,
			">" + sinceAge(t, s, x.now) + "</time>", fmt.Sprintf("r%d/%d", s.Round, s.Rejections)} {
			if !strings.Contains(held, want) {
				t.Errorf("AC1: held and parked lacks %q for %s:\n%s", want, title, held)
			}
		}
	}

	candidates := panel(t, body, "candidates")
	if len(status.Candidates) != 1 {
		t.Fatalf("AC8: status --json candidates %+v", status.Candidates)
	}
	c := status.Candidates[0]
	for _, want := range []string{c.ID, c.Workflow, c.Station, ">" + c.State + "</td>", fmt.Sprintf("%d stories", len(c.Stories)),
		"held: " + c.Obligation + ": " + c.Reason} {
		if !strings.Contains(candidates, want) {
			t.Errorf("AC1: candidates lacks %q:\n%s", want, candidates)
		}
	}
	for _, id := range c.Stories {
		if !strings.Contains(candidates, "<code>"+id+"</code>") {
			t.Errorf("AC1: candidates does not say it carries %s:\n%s", id, candidates)
		}
	}

	next := panel(t, body, "next")
	if q := byTitle["Queued"]; !strings.Contains(next, q.ID) || strings.Contains(body, byTitle["Landed"].ID) {
		t.Errorf("AC1: next lists %s, or the page lists the done story:\n%s", q.ID, next)
	}
	for _, b := range Badges(status.Counts) {
		if !strings.Contains(body, fmt.Sprintf("%d %s</span>", b.Count, b.Label)) {
			t.Errorf("AC6: the counts lack %d %s", b.Count, b.Label)
		}
	}
}

func TestAC2TheDriverPanelWarnsWhenNoDriverReportsForFiveMinutes(t *testing.T) {
	x := dashLedger(t)
	reported := x.now.Add(-90 * time.Second)
	for _, c := range []struct {
		after time.Duration
		warn  bool
	}{{0, false}, {4*time.Minute + 59*time.Second, false}, {5 * time.Minute, true}, {time.Hour, true}} {
		now := reported.Add(c.after)
		driver := panel(t, renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: now}), now)), "driver")
		warned := strings.Contains(driver, `<p class="warning" role="status">No driver is reporting`)
		if warned != c.warn {
			t.Errorf("AC2: %s after the report, warned %v:\n%s", c.after, warned, driver)
		}
	}
	x.state.DriverLease = nil
	driver := panel(t, renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now)), "driver")
	if !strings.Contains(driver, `class="warning"`) || !strings.Contains(driver, "No driver is reporting") {
		t.Errorf("AC2: no lease at all:\n%s", driver)
	}
}

func TestAC3TheHeadAndReloadSitInASmallFooter(t *testing.T) {
	x := dashLedger(t)
	v := FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now)
	body := renderFactory(t, v)
	foot := regexp.MustCompile(`<p class="live-foot">Built at ledger sequence (\d+), head <code>([^<]+)</code>\. <a href="/f/home">Reload</a></p>\s*</div>\s*</main>`)
	if m := foot.FindStringSubmatch(body); m == nil || m[1] != fmt.Sprint(v.Seq) || m[2] != v.Head {
		t.Errorf("AC3: the head line and reload are not the page's footer:\n%s", body)
	}
	if strings.Count(body, "Reload") != 1 || strings.Count(body, v.Head) != 1 {
		t.Errorf("AC3: the reload link or head shows outside the footer")
	}
	if !strings.Contains(body, `<main class="page" data-live="/f/home/head" data-seq="`+fmt.Sprint(v.Seq)+`">`) {
		t.Errorf("AC3: the page does not carry its head poll")
	}
}

func TestAC4ThePolicyModeIsLabelled(t *testing.T) {
	for mode, want := range map[string]string{"observe": "policy mode: observe (hooks record, refuse nothing)", "enforce": "policy mode: enforce"} {
		x := dashLedger(t)
		f := frame.Build(x.state, frame.Settings{Now: x.now})
		f.Mode = mode
		body := renderFactory(t, FactoryOf("home", f, x.now))
		if !strings.Contains(body, `<span class="mode">`+esc(want)+`</span>`) {
			t.Errorf("AC4: mode %s is not labelled %q", mode, want)
		}
		if regexp.MustCompile(`· ` + mode + ` ·`).MatchString(body) {
			t.Errorf("AC4: the bare mode %s shows", mode)
		}
	}
}

func TestAC6FactoriesShowLabelledBadgesThatDoNotWrap(t *testing.T) {
	rec := httptest.NewRecorder()
	c := frame.Counts{Running: 2, Held: 1, Approvals: 0, Parked: 3, Queued: 7, Done: 9}
	Factories(rec, 200, FactoriesView{SignedIn: true, Principal: "bob", Factories: []FactoryLink{{Slug: "satelle-2-factory",
		Href: "/f/satelle-2-factory", Principal: "bob", Roles: "owner, operator, intake", Counts: Badges(c)}}})
	body := rec.Body.String()
	for _, want := range []string{`<main class="page">`, `<div class="dash">`, `<td class="name"><a href="/f/satelle-2-factory">satelle-2-factory</a></td>`,
		`<td class="name">owner, operator, intake</td>`, `<td class="counts"><span class="badges">`,
		`<span class="badge tone-running">2 running</span>`, `<span class="badge tone-held">1 held</span>`,
		`<span class="badge tone-waiting zero">0 approvals</span>`, `<span class="badge tone-parked">3 parked</span>`,
		`<span class="badge tone-waiting">7 queued</span>`, `<span class="badge tone-done">9 done</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("AC6: /f lacks %q:\n%s", want, body)
		}
	}
	var labels []string
	for _, b := range Badges(c) {
		labels = append(labels, b.Label)
	}
	if got := strings.Join(labels, " "); got != "running held approvals parked queued done" {
		t.Errorf("AC6: badges %s", got)
	}
}
