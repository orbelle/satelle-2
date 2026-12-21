package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/web/assets"
)

const (
	longHost      = "omarchy-bobmcallan-home-workstation-0001"
	longPrincipal = "bob.mcallan-operator-principal"
	fullDate      = "2026-12-18T07:52:09Z"
	laterDate     = "2026-12-18T19:04:31Z"
	longAgent     = "gemini-reviewer-long-name"
	emptyCell     = `<span class="empty">-</span>`
)

type rendered struct {
	name string
	body string
	long []string
}

func renderEveryPage(t *testing.T) []rendered {
	t.Helper()
	return renderEveryPageOf(t, Build{})
}

func renderEveryPageOf(t *testing.T, b Build) []rendered {
	t.Helper()
	if len(longHost) != 40 || len(longPrincipal) != 30 {
		t.Fatalf("fixture lengths: host %d, principal %d", len(longHost), len(longPrincipal))
	}
	render := func(f func(http.ResponseWriter)) string {
		rec := httptest.NewRecorder()
		WithBuild(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { f(w) }), b).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		return rec.Body.String()
	}
	gate := frame.ItemGate{Seq: 5, Station: "code", Gate: "unit", Kind: "check", Mode: "enforce", Result: "pass", QueuedMS: 1500, MS: 42000,
		Judges: []frame.JudgeDigests{{Agent: "gemini"}}, Findings: []factory.Finding{{ID: "F1", Text: "a finding"}}}
	item := ItemView{Slug: "home", Home: "/f/home", Stories: "/f/home/stories", Events: "/f/home/stories/sto_1/events", RequestBase: "/f/home/requests/",
		Item: frame.Item{ID: "sto_1", Title: "A long story title that is free text and may wrap", State: "held",
			Lease:      &frame.ItemLease{Owner: longPrincipal, Epoch: 1, Until: fullDate},
			Hold:       &frame.ItemHold{Station: "code", Obligation: "gate-failed", Reason: "the unit gate failed on a long free-text reason", Role: "operator", Recovery: "rework the story and present it again"},
			FollowUpOf: &frame.Parent{ID: "sto_0", Title: "The parent story's free-text title", State: "done"},
			Branch:     "story/sto_1", Revision: "0123456789abcdef0123456789abcdef01234567",
			Waits: []frame.Wait{{Seq: 3, Cause: "quota", Since: fullDate}, {Current: true, Gate: "review", Cause: "quota", Reset: laterDate, Since: fullDate}},
			Presentations: []frame.Presentation{{Seq: 4, At: fullDate, Station: "code", Revision: "abc", Round: 1, By: longPrincipal,
				Gates: []frame.ItemGate{gate, {Seq: 6, Gate: "review", Kind: "judge", Mode: "observe", Result: "pass"}}}},
			Unpresented: []frame.ItemGate{gate},
			Requests:    []frame.ItemRequest{{ID: "req_1", Kind: "decision", Question: "Ship it?", Status: "open"}}},
		Inbox: &InboxView{State: "returned", Revision: 1, RaisedBy: longPrincipal, RaisedAt: fullDate, Reason: "returned because its acceptance needs another criterion",
			Revisions: []RevisionRow{{Seq: 2, Number: 1, Op: "story.new", At: fullDate, Actor: longPrincipal, Host: longHost, Why: "raised"},
				{Seq: 9, Number: 2, Op: "story.revise", Actor: longPrincipal}}},
		V1: &V1View{V1History: frame.V1History{ID: "PRJ-1", Loaded: true, Events: []frame.V1Event{{Seq: 1, At: fullDate, Actor: longPrincipal, Kind: "item.created"}, {Seq: 2, Kind: "note"}}}},
	}
	activity := Activity{
		InProgress: []StoryRow{{ID: "sto_run", Title: "Running", Member: "satelle-2", Station: "code", State: "running", Progress: "2/4", Who: longPrincipal + "@" + longHost}},
		Held:       []StoryRow{{ID: "sto_held", Title: "Held", Station: "unit", State: "held", Progress: "3/4", Reason: "rounds"}},
		Approvals:  []ApprovalRow{{ID: "req_1", Kind: "approval", Item: "sto_run", Question: "Approve the plan?"}, {ID: "req_2"}},
	}
	route := []string{"backlog", "code", "unit", "done"}
	dashboard := frame.Frame{
		Stories: []frame.Story{{ID: "sto_run", State: "running", Station: "code", Route: route, FlowCategory: "code",
			RouteCategories: []string{"backlog", "code", "test", "release"}}},
		Candidates: []frame.Candidate{{ID: "rc_1", Workflow: "release", Station: "merge", State: "queued", Stories: []string{"sto_1"}, FlowCategory: "merge"},
			{ID: "rc_2", Workflow: "release", Station: "land", State: "running", Stories: []string{"sto_2"}, Holder: longPrincipal + "@" + longHost, Revision: "0123456789abcdef", FlowCategory: "release"}},
	}
	agents, _ := AgentsOf(frame.Frame{Agents: []frame.Agent{{Agent: longAgent, State: frame.AgentCooling, Until: fullDate, Cause: "quota"}, {Agent: "claude", State: frame.AgentAvailable}}}, time.Time{})
	return []rendered{
		{name: "home", body: render(func(r http.ResponseWriter) { Home(r, 200, HomeView{SignIn: SignInPath}) })},
		{name: "sign-out", body: render(func(r http.ResponseWriter) { SignOut(r, 200, SignOutView{SignedIn: true, Action: SignOutPath}) })},
		{name: "connections", long: []string{longHost, longPrincipal, fullDate, laterDate}, body: render(func(r http.ResponseWriter) {
			Connections(r, 200, ConnectionsView{Action: ConnectionsPath, Connections: []Connection{
				{ID: "grt_1", Kind: "device", Host: longHost, Principal: longPrincipal, Created: fullDate, LastUsed: laterDate},
				{ID: "grt_2", Kind: "CLI", Host: longHost, Principal: longPrincipal, Created: fullDate},
			}})
		})},
		{name: "connections confirm", body: render(func(r http.ResponseWriter) {
			Connections(r, 200, ConnectionsView{Action: ConnectionsPath, Confirm: &Connection{ID: "grt_1", Kind: "device", Host: longHost, Created: fullDate}})
		})},
		{name: "device", body: render(func(r http.ResponseWriter) {
			Device(r, 200, DeviceView{Step: DeviceConfirm, Principal: longPrincipal, Host: longHost, Asked: longPrincipal})
		})},
		{name: "invite", body: render(func(r http.ResponseWriter) {
			Invite(r, 200, InviteView{Step: InviteEnter, Principal: longPrincipal})
		})},
		{name: "consent", body: render(func(r http.ResponseWriter) {
			Consent(r, 200, "", ConsentView{ClientID: "client", RedirectHost: longHost, Factories: []string{"home"}})
		})},
		{name: "oauth error", body: render(func(r http.ResponseWriter) { OAuthError(r, 400, "refused") })},
		{name: "factories", long: []string{longPrincipal}, body: render(func(r http.ResponseWriter) {
			Factories(r, 200, FactoriesView{SignedIn: true, Principal: longPrincipal, Factories: []FactoryLink{
				{Slug: "home", Href: "/f/home", Principal: longPrincipal, Roles: "owner, operator", Counts: Badges(frame.Counts{Queued: 3})},
				{Slug: "away", Href: "/f/away"},
			}})
		})},
		{name: "factory", long: []string{longPrincipal + "@" + longHost, longAgent}, body: render(func(r http.ResponseWriter) {
			Factory(r, 200, FactoryView{Slug: "home", Mode: "observe", Seq: 7, Activity: activity,
				Agents: agents, AgentSource: "as the driver reported them", Flow: FlowOf(dashboard), Candidates: CandidatesOf(dashboard.Candidates)})
		})},
		{name: "members", long: []string{longPrincipal}, body: render(func(r http.ResponseWriter) {
			Members(r, 200, MembersView{Slug: "home", Owner: true, Members: []MemberRow{{Name: "self", Origin: "https://github.com/orbelle/satelle-2-factory.git", Control: true}, {Name: "x"}},
				Principals: []PrincipalRow{{Name: longPrincipal, Kind: "person", Roles: "owner", Bound: true}, {Name: "worker", Kind: "agent"}}})
		})},
		{name: "stories", long: []string{fullDate}, body: render(func(r http.ResponseWriter) {
			Stories(r, 200, StoriesView{Slug: "home", Rows: []ListRow{
				{ID: "sto_1", Href: "/f/home/stories/sto_1", Title: "A title that wraps when the column is narrow", State: "running", Tone: ToneRunning, Progress: "2/4", Activity: fullDate,
					Tags: []TagChip{{Tag: "web", Href: "/f/home/stories?tag=web"}}, Visits: []frame.Visit{{Station: "code", Visits: 2, Rejections: 1, Current: true}}},
				{ID: "sto_2", Href: "/f/home/stories/sto_2", Title: "Queued", State: "queued", Tone: ToneWaiting, Progress: "-/-"},
			}})
		})},
		{name: "item", long: []string{longHost, longPrincipal, fullDate, laterDate, "story/sto_1", "0123456789abcdef0123456789abcdef01234567"}, body: render(func(r http.ResponseWriter) { ItemPage(r, 200, item) })},
		{name: "events", long: []string{longHost, longPrincipal, fullDate}, body: render(func(r http.ResponseWriter) {
			Events(r, 200, EventsView{Slug: "home", Title: "ledger", Rows: []EventRow{
				{Seq: 1, At: fullDate, Actor: longPrincipal, ActorKind: "person", Host: longHost, Op: "story.new", Item: "sto_1", ItemHref: "/f/home/stories/sto_1", Hash: "sha256:aa"},
				{Seq: 2, Op: "policy.apply", Hash: "sha256:bb", Prev: "sha256:aa"},
			}})
		})},
		{name: "revise story confirm", body: render(func(r http.ResponseWriter) {
			ReviseStory(r, 200, StoryForm{Slug: "home", Step: StepConfirm, ID: "sto_1", Title: "A title", Member: "satelle-2", Workflow: "delivery", Tags: "server, web", Category: "fix", Why: "the criteria were unclear"})
		})},
		{name: "revise story done", body: render(func(r http.ResponseWriter) {
			ReviseStory(r, 200, StoryForm{Slug: "home", Step: StepDone, ID: "sto_1", State: "queued"})
		})},
		{name: "request", long: []string{longPrincipal}, body: render(func(r http.ResponseWriter) {
			Request(r, 200, RequestForm{Slug: "home", ID: "req_1", Item: "sto_1", Mode: "decision", Role: "owner", Question: "Ship it?", Why: "two policies disagree", Status: "open", Policy: "aa6b9258adef",
				Answer: "yes", AnsweredBy: longPrincipal})
		})},
	}
}

var (
	tablePattern = regexp.MustCompile(`(?s)<table[^>]*>.*?</table>`)
	rowPattern   = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
	cellPattern  = regexp.MustCompile(`(?s)<(th|td)((?:\s+[a-z-]+="[^"]*")*)>(.*?)</(?:th|td)>`)
	classPattern = regexp.MustCompile(`class="([^"]*)"`)
	colspan      = regexp.MustCompile(`colspan=`)
)

type cell struct {
	tag, class, text string
	spans            bool
}

func rowsOf(table string) [][]cell {
	var rows [][]cell
	for _, r := range rowPattern.FindAllStringSubmatch(table, -1) {
		var cells []cell
		for _, c := range cellPattern.FindAllStringSubmatch(r[1], -1) {
			class := ""
			if m := classPattern.FindStringSubmatch(c[2]); m != nil {
				class = m[1]
			}
			cells = append(cells, cell{tag: c[1], class: class, text: c[3], spans: colspan.MatchString(c[2])})
		}
		rows = append(rows, cells)
	}
	return rows
}

func TestEveryPageSharesOneFrameAC5AC6(t *testing.T) {
	order := []string{`<link rel="stylesheet" href="` + assets.Path(ServerStyles) + `">`, `<body class="server">`, `<header class="site-header">`, `<main class="page"`, `</main>`, `<footer class="site-footer">`, `</body>`}
	for _, p := range renderEveryPage(t) {
		at := 0
		for _, want := range order {
			i := strings.Index(p.body[at:], want)
			if i < 0 {
				t.Errorf("AC5: %s lacks %q after byte %d:\n%s", p.name, want, at, p.body)
				break
			}
			at += i + len(want)
		}
		if n := strings.Count(p.body, "<main"); n != 1 {
			t.Errorf("AC5: %s has %d main elements", p.name, n)
		}
		if strings.Contains(p.body, `class="prose"`) {
			t.Errorf("AC1: %s still narrows its content to a prose column", p.name)
		}
	}
}

func TestEveryTableScrollsInItsOwnContainerAC3AC6(t *testing.T) {
	tables := 0
	for _, p := range renderEveryPage(t) {
		n := strings.Count(p.body, "<table")
		tables += n
		if wrapped := strings.Count(p.body, `<div class="table-scroll"><table`); wrapped != n {
			t.Errorf("AC3: %s has %d tables, %d inside a scroll container", p.name, n, wrapped)
		}
		if strings.Count(p.body, `<div class="table-scroll">`) != strings.Count(p.body, "</table></div>") {
			t.Errorf("AC3: %s does not close every scroll container after its table", p.name)
		}
	}
	if tables < 15 {
		t.Errorf("AC6: only %d tables rendered", tables)
	}
}

func TestEveryColumnSharesItsHeadingsAlignmentAC2AC4AC6(t *testing.T) {
	allowed := map[string]bool{"": true, "num": true, "wrap": true}
	for _, p := range renderEveryPage(t) {
		for _, table := range tablePattern.FindAllString(p.body, -1) {
			rows := rowsOf(table)
			if !strings.Contains(table, "<thead>") {
				for _, r := range rows {
					if len(r) != 2 || r[0].tag != "th" || r[1].tag != "td" {
						t.Errorf("AC2: %s: a key and value row is not a heading then a value: %+v", p.name, r)
					}
				}
				continue
			}
			head := rows[0]
			for _, h := range head {
				if h.tag != "th" || !allowed[h.class] {
					t.Errorf("AC2: %s: heading %+v", p.name, h)
				}
				if strings.TrimSpace(h.text) == "" {
					t.Errorf("AC2: %s: a column has no heading:\n%s", p.name, table)
				}
			}
			for _, r := range rows[1:] {
				if len(r) > 1 && r[1].spans {
					continue
				}
				if len(r) != len(head) {
					t.Errorf("AC4: %s: a row has %d cells under %d headings:\n%s", p.name, len(r), len(head), table)
					continue
				}
				for i, c := range r {
					if layoutOf(c) != layoutOf(head[i]) {
						t.Errorf("AC2: %s: column %q lays out its heading as %q and a cell as %q", p.name, head[i].text, layoutOf(head[i]), layoutOf(c))
					}
					if strings.TrimSpace(c.text) == "" {
						t.Errorf("AC4: %s: column %q has an empty cell with no dash", p.name, head[i].text)
					}
				}
			}
		}
	}
}

func TestLongValuesSitInCellsThatDoNotWrapAC2AC6(t *testing.T) {
	for _, p := range renderEveryPage(t) {
		for _, v := range p.long {
			found := false
			for _, table := range tablePattern.FindAllString(p.body, -1) {
				for _, r := range rowsOf(table) {
					for _, c := range r {
						if strings.Contains(c.text, v) {
							found = true
							if wraps(c) {
								t.Errorf("AC2: %s: %q sits in a wrapping column", p.name, v)
							}
						}
					}
				}
			}
			if !found {
				t.Errorf("AC6: %s does not show %q in a table", p.name, v)
			}
		}
	}
}

func layoutOf(c cell) string {
	var tokens []string
	for _, k := range strings.Fields(c.class) {
		if k == "num" || k == "wrap" {
			tokens = append(tokens, k)
		}
	}
	slices.Sort(tokens)
	return strings.Join(tokens, " ")
}

func wraps(c cell) bool {
	return slices.Contains(strings.Fields(c.class), "wrap")
}

func TestKeyValueTablesWrapOnlyTheirFreeTextRowsAC2AC6(t *testing.T) {
	free := map[string]bool{"Title": true, "Why": true, "Question": true, "Why unsettled": true, "Follow-up of": true, "Reason": true, "Recovery": true}
	seen := map[string]bool{}
	for _, p := range renderEveryPage(t) {
		for _, table := range tablePattern.FindAllString(p.body, -1) {
			if !strings.HasPrefix(table, `<table class="item">`) {
				continue
			}
			for _, r := range rowsOf(table) {
				if len(r) != 2 || r[0].tag != "th" || r[1].tag != "td" {
					t.Errorf("AC2: %s: a key-value row is not one heading and one value: %+v", p.name, r)
					continue
				}
				seen[r[0].text] = true
				if wraps(r[1]) != free[r[0].text] {
					t.Errorf("AC2: %s: %q wraps %v, want %v", p.name, r[0].text, wraps(r[1]), free[r[0].text])
				}
			}
		}
	}
	for _, h := range []string{"Title", "Why", "Question", "Why unsettled", "Follow-up of", "Reason", "Recovery", "Lease", "Raised by", "Branch", "Revision", "Role", "Policy", "Answer"} {
		if !seen[h] {
			t.Errorf("AC6: no rendered key-value table has a %q row", h)
		}
	}
}

func TestDatesAndCountsAlignRightAC2(t *testing.T) {
	want := map[string][]string{
		"connections": {"Created", "Last used"},
		"stories":     {"Updated"},
		"factory":     {"Items", "Progress", "Round/rej", "Would refuse", "Since"},
		"events":      {"Seq", "Time", "Epoch"},
		"item":        {"Revision", "Time", "Resets", "Since", "Queued ms", "Run ms", "Seq", "At"},
	}
	free := map[string][]string{
		"stories": {"Title"}, "factory": {"Detail", "Title", "Question", "Reason"}, "item": {"Why", "Cause", "Question", "Answer", "Payload"},
	}
	for _, p := range renderEveryPage(t) {
		for _, h := range want[p.name] {
			if !strings.Contains(p.body, `<th class="num">`+h+`</th>`) {
				t.Errorf("AC2: %s: %q is not right-aligned", p.name, h)
			}
		}
		for _, h := range free[p.name] {
			if !strings.Contains(p.body, `<th class="wrap">`+h+`</th>`) {
				t.Errorf("AC2: %s: free text %q does not wrap", p.name, h)
			}
		}
	}
}

func TestConnectionsShowADashForEmptyValuesAndRevokeInAnActionColumnAC2AC4(t *testing.T) {
	rec := httptest.NewRecorder()
	Connections(rec, 200, ConnectionsView{Action: ConnectionsPath, Connections: []Connection{
		{ID: "grt_1", Kind: "device", Host: longHost, Principal: longPrincipal, Created: fullDate, LastUsed: laterDate},
		{ID: "grt_2", Kind: "device", Host: longHost, Principal: longPrincipal, Created: fullDate},
	}})
	body := rec.Body.String()
	rows := rowsOf(tablePattern.FindString(body))
	head := rows[0]
	if last := head[len(head)-1]; last.text != "Action" {
		t.Errorf("AC2: the last column is headed %q", last.text)
	}
	for _, r := range rows[1:] {
		if !strings.Contains(r[len(r)-1].text, ">Revoke</a>") {
			t.Errorf("AC2: Revoke is not in the last column: %+v", r)
		}
		for i, h := range head {
			if (h.text == "Client" || h.text == "Factories" || h.text == "Scope") && r[i].text != emptyCell {
				t.Errorf("AC4: an empty %s shows %q", h.text, r[i].text)
			}
		}
	}
	if got := rows[2][7].text; got != emptyCell {
		t.Errorf("AC4: a connection never used shows %q", got)
	}
	want := `<tr><td>device</td><td>` + longHost + `</td><td>` + emptyCell + `</td><td>` + emptyCell + `</td><td>` + emptyCell + `</td><td>` + longPrincipal +
		`</td><td class="num">` + fullDate + `</td><td class="num">` + laterDate + `</td><td><a href="/account/connections?revoke=grt_1">Revoke</a></td></tr>`
	if !strings.Contains(body, want) {
		t.Errorf("AC4: the device connection row is not %q:\n%s", want, body)
	}
}

func TestAC1TheFactoryPageCarriesNoLiveScriptOrPollAttribute(t *testing.T) {
	rec := httptest.NewRecorder()
	Factory(rec, 200, FactoryView{Slug: "home", Seq: 42})
	body := rec.Body.String()
	if !strings.Contains(body, `<main class="page">`) || strings.Contains(body, "data-live") || strings.Contains(body, "js/live.") {
		t.Errorf("AC1: the factory page carries a live poll:\n%s", body)
	}
	if got := pageScripts.FindAllStringSubmatch(body, -1); len(got) != 1 || !strings.Contains(got[0][1], "/js/site.") {
		t.Errorf("AC1: the factory page's scripts are %v, want site.js alone", got)
	}
}

func stylesheet(t *testing.T) string {
	t.Helper()
	rec := httptest.NewRecorder()
	Static().ServeHTTP(rec, httptest.NewRequest("GET", assets.Path(ServerStyles), nil))
	if rec.Code != 200 {
		t.Fatalf("the server stylesheet = %d", rec.Code)
	}
	return rec.Body.String()
}

var (
	rulePattern = regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	declPattern = regexp.MustCompile(`([a-z-]+)\s*:\s*([^;]+);`)
)

func rules(css string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, r := range rulePattern.FindAllStringSubmatch(css, -1) {
		decls := map[string]string{}
		for _, d := range declPattern.FindAllStringSubmatch(r[2], -1) {
			decls[d[1]] = strings.TrimSpace(d[2])
		}
		for _, sel := range strings.Split(r[1], ",") {
			sel = strings.Join(strings.Fields(sel), " ")
			if out[sel] == nil {
				out[sel] = map[string]string{}
			}
			for k, v := range decls {
				out[sel][k] = v
			}
		}
	}
	return out
}

func TestStylesheetBoundsTheWidthAC1AC6(t *testing.T) {
	r := rules(stylesheet(t))
	root := r[".server"]
	for k, v := range map[string]string{"--unit": "20px", "--page-max": "1400px", "--content-max": "calc(var(--page-max) + 2 * var(--unit))", "min-width": "360px"} {
		if root[k] != v {
			t.Errorf("AC1: .server %s = %q, want %q", k, root[k], v)
		}
	}
	for _, sel := range []string{".server .site-header-inner", ".server main.page", ".server .site-footer"} {
		for k, v := range map[string]string{"max-width": "var(--content-max)", "margin": "0 auto", "padding-left": "var(--unit)", "padding-right": "var(--unit)", "box-sizing": "border-box", "width": "100%"} {
			if r[sel][k] != v {
				t.Errorf("AC1: %s %s = %q, want %q", sel, k, r[sel][k], v)
			}
		}
	}
}

func TestStylesheetKeepsCellsOnOneLineAndScrollsTablesAC2AC3AC4AC6(t *testing.T) {
	r := rules(stylesheet(t))
	for sel, want := range map[string]map[string]string{
		".server th":            {"white-space": "nowrap", "text-align": "left"},
		".server td":            {"white-space": "nowrap", "text-align": "left"},
		".server th.num":        {"text-align": "right"},
		".server td.num":        {"text-align": "right"},
		".server th.wrap":       {"white-space": "normal"},
		".server td.wrap":       {"white-space": "normal"},
		".server .table-scroll": {"overflow-x": "auto", "max-width": "100%"},
		".server .empty":        {"color": "var(--muted)"},
	} {
		for k, v := range want {
			if r[sel][k] != v {
				t.Errorf("%s %s = %q, want %q", sel, k, r[sel][k], v)
			}
		}
	}
	for sel, decls := range r {
		if decls["white-space"] == "normal" && strings.Contains(sel, "td") && !strings.Contains(sel, ".wrap") && !strings.Contains(sel, "[colspan]") && !strings.Contains(sel, ".markdown") {
			t.Errorf("AC2: %s lets every value cell it selects wrap", sel)
		}
	}
}

var (
	unitValue = regexp.MustCompile(`^(0|auto|var\(--unit\)|calc\(var\(--unit\) \* [0-9.]+\))$`)
	textScale = regexp.MustCompile(`^calc\(var\(--text-base\) \* ([0-9.]+)\)$`)
)

func topLevel(v string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range v + " " {
		switch {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ' ' && depth == 0:
			if i > start {
				out = append(out, v[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func TestStylesheetUsesOneScaleAC5(t *testing.T) {
	css := stylesheet(t)
	r := rules(css)
	for sel, decls := range r {
		for k, v := range decls {
			switch {
			case k == "margin" || k == "padding" || k == "gap" || strings.HasPrefix(k, "margin-") || strings.HasPrefix(k, "padding-"):
				for _, tok := range topLevel(v) {
					if !unitValue.MatchString(tok) {
						t.Errorf("AC5: %s %s: %q is not a multiple of the spacing unit", sel, k, tok)
					}
				}
			case k == "line-height":
				if v != "var(--line-height)" && sel != ".server" {
					t.Errorf("AC5: %s line-height %q is not the uniform one", sel, v)
				}
			}
		}
	}
	if r[".server"]["line-height"] != "var(--line-height)" || r[".server"]["--line-height"] == "" {
		t.Errorf("AC5: the body's line height is not the one token: %v", r[".server"])
	}
	for _, h := range []string{".server h1", ".server h2", ".server h3"} {
		m := textScale.FindStringSubmatch(r[h]["font-size"])
		if m == nil {
			t.Errorf("AC5: %s font-size %q is not a multiple of body size", h, r[h]["font-size"])
			continue
		}
		if k, _ := strconv.ParseFloat(m[1], 64); k > 2 {
			t.Errorf("AC5: %s is %v times body size", h, k)
		}
	}
	if !strings.Contains(css, ".server :is(h1, h2, h3,") {
		t.Errorf("AC5: headings do not share the uniform line height")
	}
}

func TestTheDashboardTablesShowAMutedDashForEmptyValuesAC4AC6(t *testing.T) {
	var factory string
	for _, p := range renderEveryPage(t) {
		if p.name == "factory" {
			factory = p.body
		}
	}
	section := func(id string) string {
		start := strings.Index(factory, `<section class="panel" id="`+id+`">`)
		if start < 0 {
			t.Fatalf("AC6: the factory page has no %s panel:\n%s", id, factory)
		}
		end := strings.Index(factory[start:], "</section>")
		return factory[start : start+end]
	}
	for _, c := range []struct{ panel, row string }{
		{"agents", `<tr><td class="name">claude</td><td class="name tone-` + StateTone(frame.AgentAvailable) + `">available</td><td class="wrap">` + emptyCell + `</td></tr>`},
		{"flow", `<tr class="flow-category"><td class="name">plan</td><td class="num">0</td><td class="load"><span class="meter" aria-hidden="true"></span> <span class="level level-normal">0 items, normal</span></td><td>` + emptyCell + `</td></tr>`},
		{"flow", `<tr class="flow-category"><td class="name">integration test</td><td class="num">0</td><td class="load"><span class="meter" aria-hidden="true"></span> <span class="level level-normal">0 items, normal</span></td><td>` + emptyCell + `</td></tr>`},
		{"candidates", `<td>` + emptyCell + `</td></tr>`},
		{"candidates", `<td>` + longPrincipal + "@" + longHost + `</td></tr>`},
	} {
		if !strings.Contains(section(c.panel), c.row) {
			t.Errorf("AC4: the %s panel lacks %q:\n%s", c.panel, c.row, section(c.panel))
		}
	}
	for _, id := range []string{"agents", "flow", "candidates"} {
		if s := section(id); strings.Contains(s, "<td>-</td>") || strings.Contains(s, ">-<br>") {
			t.Errorf("AC4: the %s panel shows an unmuted dash:\n%s", id, s)
		}
	}
}

func TestWhoOrWaitJoinsOnlyTheValuesPresentAC4(t *testing.T) {
	quota := "unit: quota"
	route := []string{"backlog", "code", "unit", "done"}
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		story frame.Story
		want  string
	}{
		{frame.Story{ID: "sto_wait", State: "waiting", Station: "unit", Route: route, Waiting: &quota}, "<td>unit: quota</td>"},
		{frame.Story{ID: "sto_both", State: "waiting", Station: "unit", Route: route, Waiting: &quota, Who: &frame.Who{Agent: "claude", Host: "nuc"}}, "<td>claude@nuc; unit: quota</td>"},
		{frame.Story{ID: "sto_queue", State: "queued", Station: "code", Route: route, Queue: "unit"}, "<td>queued: unit</td>"},
		{frame.Story{ID: "sto_idle", State: "queued", Station: "code", Route: route}, "<td>" + emptyCell + "</td>"},
	} {
		rec := httptest.NewRecorder()
		Factory(rec, 200, FactoryView{Slug: "home", Activity: Activity{InProgress: []StoryRow{row(c.story, "home", now)}}})
		if body := rec.Body.String(); !strings.Contains(body, c.want) {
			t.Errorf("AC4: %s's who or wait cell is not %q:\n%s", c.story.ID, c.want, body)
		}
	}
}
