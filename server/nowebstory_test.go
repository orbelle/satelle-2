package server_test

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/auth"
)

const formerNewStoryPath = storiesPath + "/new"

var postedForm = regexp.MustCompile(`<form[^>]*method="post"[^>]*action="([^"]+)"`)

func TestNoServerPageOffersStoryCreationAC1(t *testing.T) {
	e, data, ids := unconfirmedEnv(t)
	placed := e.confirmed(e.writeToken(bob.Subject), createArgs("Placed story", "satelle-2", goodSections()))["id"].(string)
	reqID := ask(t, data, factory.AskFile{Kind: "approval", Policy: "release-approval", Question: "Release now?", Why: "authority"})
	session := e.session(bob)
	pages := []string{"/f", "/f/satelle-2-factory", "/f/satelle-2-factory/members", storiesPath, storiesPath + "/",
		storiesPath + "?state=done", "/f/satelle-2-factory/ledger", itemPath(ids[0]), itemPath(ids[0]) + "/events", itemPath(placed),
		requestsPath + reqID, auth.ConnectionsPath}
	for _, path := range pages {
		resp, body := e.get(path, nil, session)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("AC1: GET %s: %s", path, resp.Status)
			continue
		}
		page := html.UnescapeString(body)
		for _, offer := range []string{"/stories/new", "New story", "new story", "Raise the story", "Raise this story", `name="park"`} {
			if strings.Contains(page, offer) {
				t.Errorf("AC1: %s offers story creation: %q", path, offer)
			}
		}
		for _, m := range postedForm.FindAllStringSubmatch(page, -1) {
			action := m[1]
			if strings.HasPrefix(action, storiesPath) && !strings.HasSuffix(action, "/revise") && !strings.HasSuffix(action, "/confirm") {
				t.Errorf("AC1: %s holds a form posting to %s", path, action)
			}
		}
	}
}

func TestFormerNewStoryRouteAndEveryWebRouteRefuseAStoryAC2(t *testing.T) {
	e, data, ids := unconfirmedEnv(t)
	session := e.session(bob)
	b, page := e.open(session, storiesPath)
	story := storyForm("Posted from a browser", "satelle-2", goodSections())
	story.Set("step", "apply")
	story.Set("csrf", e.pageCSRF(auth.SignOutPath, session))
	before := snapshot(t, data).Sequence
	for _, path := range []string{formerNewStoryPath, formerNewStoryPath + "/", storiesPath, storiesPath + "/", "/f/satelle-2-factory",
		"/f/satelle-2-factory/members", "/f/satelle-2-factory/ledger", itemPath(ids[0]), itemPath(ids[0]) + "/events",
		itemPath(ids[0]) + "/body", "/f", "/"} {
		sent := b.Post(page, path, story)
		if sent.Status != http.StatusNotFound && sent.Status != http.StatusMethodNotAllowed {
			t.Errorf("AC2: POST %s carrying a story: %d, want 404 or 405\n%s", path, sent.Status, sent.Body)
		}
	}
	if resp, _ := e.get(formerNewStoryPath, nil, session); resp.StatusCode != http.StatusNotFound {
		t.Errorf("AC2: GET %s: %s, want 404", formerNewStoryPath, resp.Status)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC2: a story posted to a web route was recorded")
	}
	if strings.Contains(e.logs.String(), "raised") {
		t.Errorf("AC2: the server logged a raise from the web:\n%s", e.logs.String())
	}
}

func TestStoryNewThroughV1AndMCPIsAcceptedAC3(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	grant, err := e.srv.Store.IssueGrant(auth.AccountKey(namespace, bob.Subject), auth.KindDevice, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	cmd, _ := json.Marshal(hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "Raised from the terminal", Member: "satelle-2",
		Category: "feature", Source: "-", Body: "## Description\n\n" + goodIntent + "\n\n## Acceptance criteria\n\n" + goodCriteria}})
	req, _ := http.NewRequest("POST", e.ts.URL+"/v1/command", bytes.NewReader(cmd))
	req.Header.Set("Authorization", "Bearer "+grant.AccessToken)
	resp := e.do(req)
	var rep hub.Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || rep.Result == nil || rep.Result.ID == "" {
		t.Fatalf("AC3: story.new over /v1: %s %+v", resp.Status, rep)
	}
	viaMCP := e.create(e.writeToken(bob.Subject), createArgs("Raised over MCP", "satelle-2", goodSections()))
	s := snapshot(t, data)
	for _, id := range []string{rep.Result.ID, viaMCP["id"].(string)} {
		if it := s.Items[id]; it == nil || it.Unconfirmed == nil || it.Unconfirmed.RaisedBy != "bob" {
			t.Errorf("AC3: %s is not raised as today: %+v", id, it)
		}
	}
}

func TestHostingDocSaysStoriesAreRaisedFromTheTerminalOrMCPAC4(t *testing.T) {
	const rule = "Stories are raised from the terminal or through MCP"
	for _, path := range []string{"../docs/HOSTING.md"} {
		b, err := os.ReadFile(filepath.FromSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ")
		if !strings.Contains(text, rule) {
			t.Errorf("AC4: %s does not say %q", path, rule)
		}
		if strings.Contains(text, "new-story form") || strings.Contains(text, "/stories/new` takes") {
			t.Errorf("AC4: %s still describes a web new story form", path)
		}
	}
}

func TestNoPageHoldsAStoryFormAndTheFormerRouteRefusesAC5(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	session := e.session(bob)
	_, body := e.get(storiesPath, nil, session)
	if strings.Contains(body, `name="title"`) || strings.Contains(body, "section:") {
		t.Errorf("AC5: the stories page holds a story form:\n%s", mainOf(body))
	}
	before := snapshot(t, data).Sequence
	resp, _ := e.post(formerNewStoryPath, session, "", url.Values{"title": {"x"}, "step": {"apply"}})
	if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotFound {
		t.Errorf("AC5: the former route answered %s", resp.Status)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC5: the former route recorded something")
	}
}
