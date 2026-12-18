package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html"
	"net/http"
	"net/url"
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

func (a actor) raise(form url.Values) (string, map[string]any) {
	a.e.t.Helper()
	args := map[string]any{"factory": readFactory, "title": form.Get("title"), "category": form.Get("category")}
	if member := form.Get("member"); member != "" {
		args["member"] = member
	}
	sections := map[string]string{}
	for key := range form {
		if heading, ok := strings.CutPrefix(key, "section:"); ok {
			sections[heading] = form.Get(key)
		}
	}
	args["sections"] = sections
	if form.Get("park") != "" {
		args["park"] = true
	}
	raised := a.e.create(a.e.writeToken(bob.Subject), args)
	return raised["id"].(string), raised
}

func (a actor) confirm(id string) string {
	a.e.t.Helper()
	status, body := a.send(confirmPath(id), "", nil)
	if status != 303 {
		a.e.t.Fatalf("confirm %s: %d\n%s", id, status, body)
	}
	return body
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
	for _, path := range []string{requestsPath + id} {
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
	if resp, _ := e.post(storiesPath, bobS.session, "", url.Values{"csrf": {bobS.csrf(requestsPath + id)}}); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("AC7: POST to a read page: %s", resp.Status)
	}
}

func TestSessionRevokedBeforeThePostWritesNothingAC8(t *testing.T) {
	data := actionVolume(t, twoMembers())
	path := requestsPath + ask(t, data, factory.AskFile{Kind: "approval", Policy: "release-approval", Question: "Release now?", Why: "authority"})
	e := newEnv(t, data, nil)
	bobS := actor{e, e.session(bob)}
	form := url.Values{"answer": {"Release it."}}
	status, _ := bobS.send(path, "review", form)
	if status != 200 {
		t.Fatalf("AC8: review: %d", status)
	}
	form.Set("step", "apply")
	b, page := e.open(bobS.session, path)
	before := snapshot(t, data).Sequence
	if err := e.srv.Store.EndSession(bobS.session.Value); err != nil {
		t.Fatal(err)
	}
	if sent := b.Submit(page, path, form); sent.Status != http.StatusForbidden {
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
	bobS.confirm(id)
	if status, body := bobS.send(requestsPath+reqID, "apply", url.Values{"answer": {"Release it."}}); status != 200 {
		t.Fatalf("AC9: answer: %d\n%s", status, body)
	}
	sum := sha256.Sum256([]byte("satelle-web-session\x00" + bobS.session.Value))
	session := "web-" + hex.EncodeToString(sum[:16])
	found := map[string]bool{}
	for _, ev := range snapshot(t, data).Events {
		if ev.Operation == factory.OpStoryConfirm && ev.Subject == id || ev.Operation == "request.answered" && ev.Subject == reqID {
			found[ev.Operation] = true
			if ev.Actor != "bob" || ev.ActorKind != ledger.KindPerson || ev.Host != "web" || ev.Session != session {
				t.Errorf("AC9: %s is not attributed to the web session: %+v", ev.Operation, ev)
			}
		}
	}
	if !found[factory.OpStoryConfirm] || !found["request.answered"] {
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
