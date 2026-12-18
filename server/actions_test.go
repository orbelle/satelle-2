package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const (
	newStoryPath = "/f/satelle-2-factory/stories/new"
	requestsPath = "/f/satelle-2-factory/requests/"
	goodIntent   = "As a person with role intake, I want to raise a story from the web, so that I need no terminal."
	goodCriteria = "1. Given a form, when it is submitted, then the story is raised."
)

var erin = oidctest.Identity{Subject: "sub-erin", Email: "erin@example.com", EmailVerified: true}

var storyShape = kernel.Shape{
	Sections: []kernel.Section{
		{Heading: "Description", Required: true, Template: "As a ..., I want ..., so that ..."},
		{Heading: "Acceptance criteria", Required: true, Template: "1. Given ..., when ..., then ..."},
		{Heading: "Out of scope"},
	},
	Criteria:        "Acceptance criteria",
	Categories:      []string{"feature", "fix"},
	RequireCategory: true,
}

func actionProcess(members map[string]kernel.Member) kernel.Process {
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Gates: []string{"story-shape"}, Next: "code", Rounds: 3},
			"code": {Next: "done", Role: "developer", Worktree: true}, "done": {Terminal: true}}}
	p := kernel.Process{Repository: kernel.Repository{Name: "Satelle 2 Factory", Members: members, Mode: kernel.Observe},
		Workflows: map[string]kernel.Flow{"delivery": flow}, Shapes: map[string]kernel.Shape{factory.StoryKind: storyShape}}
	p.Gates = map[string]kernel.Gate{"story-shape": {Kind: "check", Builtin: "fields", Shape: true}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{
		"paid-service":      {Mode: "decision", Role: "operator", Version: 1},
		"release-approval":  {Mode: "approval", Role: "operator", Version: 1},
		"rotate-credential": {Mode: "person", Role: "operator", Version: 1},
	}
	p.Screening.OpenCap = 10
	return p
}

func actionVolume(t *testing.T, members map[string]kernel.Member) string {
	t.Helper()
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	p := actionProcess(members)
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return p, policyRev, nil }
	if _, err := f.ApplyPolicy("bob", "", source); err != nil {
		t.Fatal(err)
	}
	return data
}

func twoMembers() map[string]kernel.Member {
	return map[string]kernel.Member{
		"self":      {Origin: "https://github.com/orbelle/satelle-2-factory.git"},
		"satelle-2": {Origin: "https://github.com/orbelle/satelle-2.git"},
	}
}

func named(c *server.Config) { c.Factory = "satelle-2-factory" }

func stateOf(t *testing.T, s *factory.State, id string) string {
	t.Helper()
	it, err := frame.ItemOf(s, id, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return it.State
}

func snapshot(t *testing.T, data string) *factory.State {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func storyForm(title, member string, sections map[string]string) url.Values {
	form := url.Values{"title": {title}, "member": {member}, "category": {"feature"}}
	for heading, text := range sections {
		form.Set("section:"+heading, text)
	}
	return form
}

func goodSections() map[string]string {
	return map[string]string{"Description": goodIntent, "Acceptance criteria": goodCriteria}
}

type actor struct {
	e       *env
	session *http.Cookie
}

func (a actor) csrf(path string) string { return a.e.pageCSRF(path, a.session) }

func pageOf(action string) string {
	for _, suffix := range []string{"/confirm", "/revise"} {
		if page, ok := strings.CutSuffix(action, suffix); ok {
			return page
		}
	}
	return action
}

func (a actor) send(path, step string, form url.Values) (int, string) {
	a.e.t.Helper()
	sent := url.Values{}
	for k, v := range form {
		sent[k] = v
	}
	sent.Set("step", step)
	b, page := a.e.open(a.session, pageOf(path))
	if _, offered := page.Form(path); offered {
		done := b.Submit(page, path, sent)
		return done.Status, html.UnescapeString(done.Body)
	}
	sent.Set("csrf", a.e.pageCSRF(auth.SignOutPath, a.session))
	done := b.Post(page, path, sent)
	return done.Status, html.UnescapeString(done.Body)
}

var raisedID = regexp.MustCompile(`Raised <a href="[^"]+">(sto_[0-9a-f]+)</a>`)

func (a actor) raise(form url.Values) (string, string) {
	a.e.t.Helper()
	status, body := a.send(newStoryPath, "apply", form)
	m := raisedID.FindStringSubmatch(body)
	if status != 200 || m == nil {
		a.e.t.Fatalf("raise: %d\n%s", status, body)
	}
	return m[1], body
}

func (a actor) confirm(id string) string {
	a.e.t.Helper()
	status, body := a.send(confirmPath(id), "", nil)
	if status != 303 {
		a.e.t.Fatalf("confirm %s: %d\n%s", id, status, body)
	}
	return body
}

func TestNewStoryFormShowsTheShapeAndRaisesAsOrdinaryTextAC1(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	resp, body := e.get(newStoryPath, nil, bobS.session)
	if resp.StatusCode != 200 {
		t.Fatalf("AC1: GET the form: %s\n%s", resp.Status, body)
	}
	page := html.UnescapeString(body)
	for _, want := range []string{`name="title"`, `<select name="member">`, `<option value="satelle-2"`, `name="workflow"`, `name="tags"`,
		`<select name="category">`, "Description (required)", "Acceptance criteria (required)", "Out of scope\n<textarea",
		`placeholder="As a ..., I want ..., so that ..."`} {
		if !strings.Contains(page, want) {
			t.Errorf("AC1: the form lacks %q", want)
		}
	}
	d, a, o := strings.Index(page, `name="section:Description"`), strings.Index(page, `name="section:Acceptance criteria"`), strings.Index(page, `name="section:Out of scope"`)
	if d < 0 || !(d < a && a < o) {
		t.Errorf("AC1: the sections are not in declared order: %d %d %d", d, a, o)
	}
	title := `Raise +++ state = "done" +++`
	sections := goodSections()
	sections["Out of scope"] = "+++\nstate = \"done\"\nrevision = \"0123456789abcdef0123456789abcdef01234567\"\n+++"
	form := storyForm(title, "satelle-2", sections)
	before := snapshot(t, data).Sequence
	status, confirm := bobS.send(newStoryPath, "review", form)
	if status != 200 || !strings.Contains(confirm, "Raise the story") || snapshot(t, data).Sequence != before {
		t.Fatalf("AC1: the review step is not a confirmation that writes nothing: %d\n%s", status, confirm)
	}
	id, result := bobS.raise(form)
	s := snapshot(t, data)
	it := s.Items[id]
	if it == nil || it.Done || it.Fields["title"] != title || it.Member != "satelle-2" || it.Source != "-" || it.Category != "feature" {
		t.Fatalf("AC1: the story is not recorded as ordinary text: %+v", it)
	}
	want := "## Description\n\n" + goodIntent + "\n\n## Acceptance criteria\n\n" + goodCriteria + "\n\n## Out of scope\n\n" + sections["Out of scope"]
	if it.Fields["body"] != want {
		t.Errorf("AC1: body is not the composed sections:\n%q\nwant\n%q", it.Fields["body"], want)
	}
	for _, line := range []string{"<tr><th>Id</th><td><a href=\"" + storiesPath + "/" + id + "\">" + id + "</a></td></tr>",
		"<tr><th>State</th><td>" + stateOf(t, s, id) + "</td></tr>"} {
		if !strings.Contains(result, line) {
			t.Errorf("AC1: the result page lacks %q:\n%s", line, result)
		}
	}
	if !it.AwaitsConfirmation() || it.Station != "" {
		t.Errorf("AC1: a raised story is not waiting unconfirmed: %+v", it)
	}
	bobS.confirm(id)
	if it := snapshot(t, data).Items[id]; it.Station != "code" {
		t.Errorf("AC1: the confirmed story is not placed: %+v", it)
	}
}

func TestNewStoryFormWithoutShapeOffersIntentAndAcceptanceAC1(t *testing.T) {
	e := newEnv(t, volume(t), named)
	_, body := e.get(newStoryPath, nil, e.session(bob))
	page := html.UnescapeString(body)
	if !strings.Contains(page, `name="section:Intent"`) || !strings.Contains(page, `name="section:Acceptance"`) || strings.Contains(page, "Description") {
		t.Errorf("AC1: no shape applies, so the form offers intent and acceptance:\n%s", page)
	}
}

func TestMemberRulesAC2(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	before := snapshot(t, data).Sequence
	for _, member := range []string{"", "nope"} {
		status, body := bobS.send(newStoryPath, "apply", storyForm("No member "+member, member, goodSections()))
		if status != 400 || !strings.Contains(body, "satelle-2, self") {
			t.Errorf("AC2: member %q is not refused listing the declared members: %d\n%s", member, status, body)
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC2: a refused member wrote to the ledger")
	}

	one := actionVolume(t, map[string]kernel.Member{"satelle-2": {Origin: "https://github.com/orbelle/satelle-2.git"}})
	e1 := newEnv(t, one, nil)
	id, _ := actor{e1, e1.session(bob)}.raise(storyForm("One member", "", goodSections()))
	if it := snapshot(t, one).Items[id]; it.Member != "satelle-2" {
		t.Errorf("AC2: one declared member is not the default: %q", it.Member)
	}

	bare := volume(t)
	e2 := newEnv(t, bare, named)
	bareS := actor{e2, e2.session(bob)}
	omitted, _ := bareS.raise(url.Values{"title": {"No policy"}, "section:Intent": {"intent"}})
	named, _ := bareS.raise(url.Values{"title": {"No policy named"}, "member": {"satelle-9"}, "section:Intent": {"intent"}})
	s := snapshot(t, bare)
	if s.Items[omitted].Member != "self" || s.Items[named].Member != "satelle-9" || s.Items[named].Station != "" {
		t.Errorf("AC2: with no policy the member is self or as given, unplaced: %+v %+v", s.Items[omitted], s.Items[named])
	}
}

func TestRoundTripRefusesHeadingsAndFencesAC3(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	before := snapshot(t, data).Sequence
	cases := []struct {
		name, section, text, want string
	}{
		{"heading", "Description", goodIntent + "\n## Acceptance criteria\n1. smuggled", `section "Description"`},
		{"any heading", "Description", goodIntent + "\n\n## Notes\nmore", `section "Description"`},
		{"backtick fence", "Description", goodIntent + "\n```\nopen", `section "Description"`},
		{"tilde fence", "Acceptance criteria", goodCriteria + "\n~~~\nopen", `section "Acceptance criteria"`},
		{"last fence", "Out of scope", "```go\nunclosed", `section "Out of scope"`},
	}
	for _, c := range cases {
		sections := goodSections()
		sections[c.section] = c.text
		for _, step := range []string{"review", "apply"} {
			status, body := bobS.send(newStoryPath, step, storyForm("Round trip "+c.name, "satelle-2", sections))
			if status != 400 || !strings.Contains(body, c.want) {
				t.Errorf("AC3: %s at %s: %d, want a refusal naming %s\n%s", c.name, step, status, c.want, body)
			}
		}
	}
	form := storyForm("Undeclared", "satelle-2", goodSections())
	form.Set("section:Notes", "extra")
	status, body := bobS.send(newStoryPath, "apply", form)
	if status != 400 || !strings.Contains(body, "declared: Description, Acceptance criteria, Out of scope") {
		t.Errorf("AC3: an undeclared heading is not refused naming the declared ones: %d\n%s", status, body)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC3: a refused form wrote to the ledger")
	}
	fenced := goodSections()
	fenced["Out of scope"] = "```\n## not a heading\n```"
	id, _ := bobS.raise(storyForm("Fenced heading", "satelle-2", fenced))
	it := snapshot(t, data).Items[id]
	if it.Fields["out-of-scope"] != fenced["Out of scope"] {
		t.Errorf("AC3: a closed fence did not round-trip: %+v", it.Fields)
	}
	_, page := e.get(itemPath(id), nil, bobS.session)
	if !strings.Contains(page, "<h2>Story</h2>") || !strings.Contains(page, "<h2>Description</h2>") || !strings.Contains(html.UnescapeString(page), "## not a heading") {
		t.Errorf("AC3: the item page does not render the stored body:\n%s", page)
	}
}

func TestDigestCoversTheSectionsAC4(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	form := storyForm("Same title", "satelle-2", goodSections())
	first, _ := bobS.raise(form)
	status, body := bobS.send(newStoryPath, "apply", form)
	if status != 409 || !strings.Contains(body, "already raised as "+first) {
		t.Errorf("AC4: the same content raised twice: %d\n%s", status, body)
	}
	other := goodSections()
	other["Out of scope"] = "Everything else."
	second, _ := bobS.raise(storyForm("Same title", "satelle-2", other))
	if second == first {
		t.Error("AC4: stories differing in sections share an id")
	}
}

func TestStartGateRunsAtTheHubAC5(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	good, _ := bobS.raise(storyForm("Complete story", "satelle-2", goodSections()))
	bobS.confirm(good)
	s := snapshot(t, data)
	if it := s.Items[good]; it.Station != "code" || it.Done || it.Returned != nil {
		t.Errorf("AC5: a complete story is not placed without findings: %+v", it)
	}
	missing := goodSections()
	delete(missing, "Acceptance criteria")
	held, _ := bobS.raise(storyForm("Missing criteria", "satelle-2", missing))
	bobS.confirm(held)
	s = snapshot(t, data)
	flagged := false
	for _, ev := range s.Events {
		if ev.Subject == held && ev.Operation == factory.OpWouldRefuse {
			flagged = true
		}
	}
	if !flagged || s.Items[held].Station == "" || s.Items[held].Done {
		t.Errorf("AC5: in observe the story is placed and flagged: %+v", s.Items[held])
	}

	bare := volume(t)
	e2 := newEnv(t, bare, named)
	id, _ := actor{e2, e2.session(bob)}.raise(url.Values{"title": {"Unplaced"}, "section:Intent": {"intent"}, "section:Acceptance": {"- it works"}})
	if it := snapshot(t, bare).Items[id]; it.Station != "" || it.Workflow != "" {
		t.Errorf("AC5: with no policy the story is not unplaced: %+v", it)
	}
}

func ask(t *testing.T, data string, a factory.AskFile) string {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Ask("bob", a)
	if err != nil || r.Item.Andon.Status != "forwarded" {
		t.Fatalf("ask: %+v %v", r, err)
	}
	return r.ID
}

func TestAnswerAForwardedRequestByItsModeAC6(t *testing.T) {
	data := actionVolume(t, twoMembers())
	decisionID := ask(t, data, factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the API?", Why: "spend",
		Options: []factory.AndonOption{{ID: "pay", Label: "Pay"}, {ID: "stop", Label: "Stop"}}})
	approvalID := ask(t, data, factory.AskFile{Kind: "approval", Policy: "release-approval", Question: "Release now?", Why: "authority"})
	personID := ask(t, data, factory.AskFile{Kind: "action", Policy: "rotate-credential", Question: "Rotate the key?", Why: "person"})
	e := newEnv(t, data, nil)
	e.bind(carol, "carol")
	e.bind(erin, "worker")
	bobS := actor{e, e.session(bob)}

	_, page := e.get(requestsPath+decisionID, nil, bobS.session)
	if !strings.Contains(page, `type="radio" name="answer" value="pay"`) || !strings.Contains(page, `value="stop"`) || strings.Contains(page, `name="receipt"`) {
		t.Errorf("AC6: the decision form does not offer its options:\n%s", page)
	}
	_, page = e.get(requestsPath+approvalID, nil, bobS.session)
	if !strings.Contains(page, `<textarea name="answer"`) || strings.Contains(page, `name="receipt"`) || strings.Contains(page, `type="radio"`) {
		t.Errorf("AC6: the approval form is not a free-text answer:\n%s", page)
	}
	_, page = e.get(requestsPath+personID, nil, bobS.session)
	if !strings.Contains(page, `<textarea name="answer"`) || !strings.Contains(page, `<textarea name="receipt" rows="3" required>`) {
		t.Errorf("AC6: the person form lacks a required receipt:\n%s", page)
	}

	before := snapshot(t, data).Sequence
	status, body := bobS.send(requestsPath+decisionID, "review", url.Values{"answer": {"pay"}})
	if status != 200 || !strings.Contains(body, "Confirm the answer") || snapshot(t, data).Sequence != before {
		t.Errorf("AC6: review is not a confirmation that writes nothing: %d\n%s", status, body)
	}
	status, body = bobS.send(requestsPath+decisionID, "apply", url.Values{"answer": {"maybe"}})
	if status != 409 || !strings.Contains(body, `"maybe" is not an option of `+decisionID) {
		t.Errorf("AC6: a decision answer that is no option: %d\n%s", status, body)
	}
	status, body = bobS.send(requestsPath+personID, "apply", url.Values{"answer": {"done"}})
	if status != 409 || !strings.Contains(body, "needs a receipt") {
		t.Errorf("AC6: a person answer without a receipt: %d\n%s", status, body)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC6: a refused answer wrote to the ledger")
	}

	carolS, erinS := actor{e, e.session(carol)}, actor{e, e.session(erin)}
	for name, other := range map[string]actor{"without the role": carolS, "an agent": erinS} {
		_, page := e.get(requestsPath+approvalID, nil, other.session)
		if strings.Contains(page, `name="answer"`) || !strings.Contains(page, "needs a person with role operator") {
			t.Errorf("AC6: the form is shown to a principal %s:\n%s", name, page)
		}
		status, body := other.send(requestsPath+approvalID, "apply", url.Values{"answer": {"yes"}})
		if status != 409 || !strings.Contains(body, "refused by the hub") {
			t.Errorf("AC6: a direct POST by a principal %s is not refused by the hub: %d\n%s", name, status, body)
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC6: a refused principal wrote to the ledger")
	}

	for id, form := range map[string]url.Values{
		decisionID: {"answer": {"pay"}},
		approvalID: {"answer": {"Release it."}},
		personID:   {"answer": {"rotated"}, "receipt": {"key 7 rotated at 10:00"}},
	} {
		status, body := bobS.send(requestsPath+id, "apply", form)
		if status != 200 || !strings.Contains(body, "Answered "+id) {
			t.Errorf("AC6: answer %s: %d\n%s", id, status, body)
		}
	}
	s := snapshot(t, data)
	if a := s.Items[personID].Andon; a.Status != "answered" || a.Receipt != "key 7 rotated at 10:00" || a.AnsweredBy != "bob" {
		t.Errorf("AC6: the person answer is not recorded: %+v", a)
	}
	if a := s.Items[decisionID].Andon; a.Answer != "pay" {
		t.Errorf("AC6: the decision answer is not recorded: %+v", a)
	}
}

func TestActionsOnlyOnPostWithCSRFAndOriginAC7(t *testing.T) {
	data := actionVolume(t, twoMembers())
	id := ask(t, data, factory.AskFile{Kind: "approval", Policy: "release-approval", Question: "Release now?", Why: "authority"})
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	before := snapshot(t, data).Sequence
	for _, path := range []string{newStoryPath, requestsPath + id} {
		csrf := bobS.csrf(path)
		form := storyForm("Forged", "satelle-2", goodSections())
		form.Set("answer", "yes")
		form.Set("step", "apply")
		query := form.Encode()
		if resp, _ := e.get(path+"?"+query+"&csrf="+url.QueryEscape(csrf), nil, bobS.session); resp.StatusCode != 200 {
			t.Errorf("AC7: GET %s: %s", path, resp.Status)
		}
		withCSRF := func(csrf []string) url.Values {
			sent := url.Values{}
			for k, v := range form {
				sent[k] = v
			}
			sent["csrf"] = csrf
			return sent
		}
		for name, origin := range map[string]string{"missing origin": "", "wrong origin": "https://evil.example"} {
			if resp, _ := e.post(path, bobS.session, origin, withCSRF([]string{csrf})); resp.StatusCode != http.StatusForbidden {
				t.Errorf("AC7: %s at %s: %s, want 403", name, path, resp.Status)
			}
		}
		for name, token := range map[string][]string{"missing token": nil, "wrong token": {"x" + csrf}} {
			if resp, _ := e.submit(bobS.session, path, path, withCSRF(token)); resp.StatusCode != http.StatusForbidden {
				t.Errorf("AC7: %s at %s: %s, want 403", name, path, resp.Status)
			}
		}
		_, page := e.open(bobS.session, path)
		if sent := e.browser(nil).Submit(page, path, form); sent.Status != http.StatusForbidden {
			t.Errorf("AC7: no session at %s: %d", path, sent.Status)
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC7: a GET or a refused POST wrote to the ledger")
	}
	if resp, _ := e.post(storiesPath, bobS.session, "", url.Values{"csrf": {bobS.csrf(newStoryPath)}}); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("AC7: POST to a read page: %s", resp.Status)
	}
}

func TestSessionRevokedBeforeThePostWritesNothingAC8(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	form := storyForm("Revoked", "satelle-2", goodSections())
	status, _ := bobS.send(newStoryPath, "review", form)
	if status != 200 {
		t.Fatalf("AC8: review: %d", status)
	}
	form.Set("step", "apply")
	b, page := e.open(bobS.session, newStoryPath)
	before := snapshot(t, data).Sequence
	if err := e.srv.Store.EndSession(bobS.session.Value); err != nil {
		t.Fatal(err)
	}
	if sent := b.Submit(page, newStoryPath, form); sent.Status != http.StatusForbidden {
		t.Errorf("AC8: a revoked session's POST: %d", sent.Status)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC8: a revoked session wrote to the ledger")
	}
}

func TestWebEventsNameThePersonHostAndSessionAC9(t *testing.T) {
	data := actionVolume(t, twoMembers())
	reqID := ask(t, data, factory.AskFile{Kind: "approval", Policy: "release-approval", Question: "Release now?", Why: "authority"})
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	id, _ := bobS.raise(storyForm("Attributed", "satelle-2", goodSections()))
	if status, body := bobS.send(requestsPath+reqID, "apply", url.Values{"answer": {"Release it."}}); status != 200 {
		t.Fatalf("AC9: answer: %d\n%s", status, body)
	}
	sum := sha256.Sum256([]byte("satelle-web-session\x00" + bobS.session.Value))
	session := "web-" + hex.EncodeToString(sum[:16])
	found := map[string]bool{}
	for _, ev := range snapshot(t, data).Events {
		if ev.Operation == "story.new" && ev.Subject == id || ev.Operation == "request.answered" && ev.Subject == reqID {
			found[ev.Operation] = true
			if ev.Actor != "bob" || ev.ActorKind != ledger.KindPerson || ev.Host != "web" || ev.Session != session {
				t.Errorf("AC9: %s is not attributed to the web session: %+v", ev.Operation, ev)
			}
		}
	}
	if !found["story.new"] || !found["request.answered"] {
		t.Errorf("AC9: events missing: %v", found)
	}
}

func TestItemPageOffersNoMovingControlAC10(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	id, _ := bobS.raise(storyForm("No controls", "satelle-2", goodSections()))
	bobS.confirm(id)
	_, page := e.get(itemPath(id), nil, bobS.session)
	_, main, _ := strings.Cut(page, "<main")
	main, _, _ = strings.Cut(main, "</main>")
	lower := strings.ToLower(main)
	for _, control := range []string{"<form", "<button", "method=\"post\"", "approve", "waive", "park", "cancel", "escape"} {
		if strings.Contains(lower, control) {
			t.Errorf("AC10: the item page offers %q", control)
		}
	}
}

func TestCRLFSectionsRoundTripAC11(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	sections := map[string]string{
		"Description":         "As a person,\r\nI want CRLF text areas to work,\r\nso that browsers can submit.\r\n",
		"Acceptance criteria": "1. Given CRLF,\r\n   when composed,\r\n   then it round-trips.\r\n2. Given a fence\r\n```\r\ncode\r\n```\r\n",
	}
	id, _ := actor{e, e.session(bob)}.raise(storyForm("CRLF", "satelle-2", sections))
	it := snapshot(t, data).Items[id]
	if strings.Contains(it.Fields["body"], "\r") || it.Fields["description"] != "As a person,\nI want CRLF text areas to work,\nso that browsers can submit." {
		t.Errorf("AC11: CRLF is not normalised: %q", it.Fields)
	}
	if strings.HasSuffix(it.Fields["acceptance-criteria"], "\r") || !strings.Contains(it.Fields["acceptance-criteria"], "```\ncode\n```") {
		t.Errorf("AC11: the criteria did not round-trip: %q", it.Fields["acceptance-criteria"])
	}
}

func TestCategoryOffersTheShapeCategoriesAC12(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	_, page := e.get(newStoryPath, nil, bobS.session)
	if !strings.Contains(page, "Category (required)") || !strings.Contains(page, `<option value="feature">feature</option>`) || !strings.Contains(page, `<option value="fix">fix</option>`) {
		t.Errorf("AC12: the category field does not offer the shape's categories:\n%s", page)
	}
	form := storyForm("Categorised", "satelle-2", goodSections())
	form.Set("category", "fix")
	id, body := bobS.raise(form)
	if it := snapshot(t, data).Items[id]; it.Category != "fix" || it.Returned != nil || !strings.Contains(body, "No shape findings.") {
		t.Errorf("AC12: a story raised from the form does not pass the start gate first time: %+v\n%s", it, body)
	}
}

func TestNewStoryFormRefusedWithoutIntakeAC1(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	e.bind(carol, "carol")
	if resp, _ := e.get(newStoryPath, nil, e.session(carol)); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC1: a person without role intake sees the form: %s", resp.Status)
	}
}

func TestLiveChecksTheSessionAndTheBindingAC8(t *testing.T) {
	data := actionVolume(t, twoMembers())
	e := newEnv(t, data, nil)
	session := e.session(bob)
	req, _ := http.NewRequest("GET", e.ts.URL, nil)
	req.AddCookie(session)
	b, ok := e.srv.SignIn.Browser(req)
	if !ok {
		t.Fatal("AC8: no browser session")
	}
	if err := e.srv.SignIn.Live(b, "bob"); err != nil {
		t.Fatalf("AC8: a live session: %v", err)
	}
	if err := e.srv.SignIn.Live(b, "carol"); !errors.Is(err, auth.ErrSessionEnded) {
		t.Errorf("AC8: an account not bound to the actor: %v", err)
	}
	if err := e.srv.Store.EndSession(session.Value); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.SignIn.Live(b, "bob"); !errors.Is(err, auth.ErrSessionEnded) {
		t.Errorf("AC8: an ended session: %v", err)
	}
}
