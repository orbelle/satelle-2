package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type assistant struct {
	w       *world
	session *mcp.ClientSession
	shut    bool
}

type told struct {
	Page, Act, State, Story, Reason, Step, Title, Text string

	ChangeFor uint64 `json:"change_for"`
	Moves     []struct {
		To  string
		For uint64
	}
	Asks []struct {
		Gate string
		For  uint64
	}
}

var errAsksAgain = errors.New("the client asks the person to let it in again")

var changePage = regexp.MustCompile(`http://\S+/clients/change\?\S+`)

func (w *world) client() *assistant {
	t := w.t
	t.Helper()
	const back = "https://client.example/back"
	a := &assistant{w: w}
	oauth, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Made-up client", RedirectURIs: []string{back}, GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none"}},
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			if a.shut {
				return nil, errAsksAgain
			}
			done := w.browser.Submit(w.browser.Open(args.URL), "/oauth/authorize", url.Values{"decision": {"allow"}})
			to, err := url.Parse(done.Header.Get("Location"))
			if err != nil || done.Status != http.StatusSeeOther {
				return nil, fmt.Errorf("the page answers %d: %s", done.Status, done.Body)
			}
			q := to.Query()
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.session, err = mcp.NewClient(&mcp.Implementation{Name: "made-up", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: w.server + "/mcp", OAuthHandler: oauth}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.session.Close() })
	return a
}

type readOf struct {
	Last      json.RawMessage
	Parts     map[string]json.RawMessage
	Unchanged []string
}

func (a *assistant) calls(name string, args map[string]any) (text string, fault bool) {
	a.w.t.Helper()
	if !slices.Contains([]string{"story", "find", "act"}, name) {
		fields := maps.Clone(args)
		delete(fields, "key")
		return a.call("do", map[string]any{"factory": "trial", "act": name, "key": args["key"], "fields": fields})
	}
	text, fault = a.call("read", map[string]any{"factories": []string{"trial"}, "parts": map[string]any{name: args}})
	if fault {
		return text, fault
	}
	return string(a.one(text).Parts[name]), false
}

func (a *assistant) one(text string) readOf {
	a.w.t.Helper()
	var got struct{ Data struct{ Factories []readOf } }
	if err := json.Unmarshal([]byte(text), &got); err != nil || len(got.Data.Factories) != 1 {
		a.w.t.Fatalf("read answers %s", text)
	}
	return got.Data.Factories[0]
}

func (a *assistant) call(tool string, args map[string]any) (text string, fault bool) {
	a.w.t.Helper()
	a.w.await("the client is let in", func() bool {
		r, err := a.session.CallTool(a.w.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			a.w.t.Fatal(err)
		}
		text, fault = r.Content[0].(*mcp.TextContent).Text, r.IsError
		return !fault || !strings.Contains(text, "asks too often")
	})
	return text, fault
}

func toldBy(text string) (told, error) {
	var got struct {
		Page string
		Data told
	}
	err := json.Unmarshal([]byte(text), &got)
	got.Data.Page = got.Page
	return got.Data, err
}

func (a *assistant) does(tool string, args map[string]any) told {
	a.w.t.Helper()
	text, fault := a.calls(tool, args)
	got, err := toldBy(text)
	if err != nil || fault {
		a.w.t.Fatalf("%s answers %s", tool, text)
	}
	return got
}

func (a *assistant) allowed(page string) {
	a.w.t.Helper()
	if done := a.w.browser.Submit(a.w.browser.Open(page), "/clients/change", url.Values{"decision": {"allow"}}); done.Status != http.StatusSeeOther {
		a.w.t.Fatalf("the person who allows it is answered %d:\n%s", done.Status, done.Body)
	}
}

func (a *assistant) carriedOut(act string) (done told) {
	a.w.t.Helper()
	a.w.await("the story of the client is raised", func() bool {
		if done = a.does("act", map[string]any{"act": act}); done.State == "refused" {
			a.w.t.Fatalf("it was refused: %s", done.Reason)
		}
		return done.State == "carried out"
	})
	return done
}

func (a *assistant) raises(asked map[string]any) (id string) {
	a.w.t.Helper()
	return a.sends("raise", asked)
}

func (a *assistant) sends(tool string, asked map[string]any) (id string) {
	a.w.t.Helper()
	return a.carriedOut(a.asksFor(tool, asked).Act).Story
}

func (a *assistant) asksFor(tool string, asked map[string]any) (got told) {
	a.w.t.Helper()
	a.w.await("the server takes the story", func() bool {
		said, fault := a.calls(tool, asked)
		if page := changePage.FindString(said); fault && page != "" {
			a.allowed(page)
		}
		var err error
		got, err = toldBy(said)
		return !fault && err == nil
	})
	return got
}

func TestAnAIClientRaisesAStoryAndReadsHowItGoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	own := strings.Replace(settings("trial", "items = 1"), "[repositories.trial]\npath = \".\"", fmt.Sprintf("[repositories.desk]\npath = %q", filepath.Join(m.home, "trial")), 1)
	m.makeFactory("trial", map[string]string{"satelle.toml": own})
	m.works()
	goOn := w.pauses("first")

	client := w.client()
	asked := map[string]any{"key": "one", "title": "A story of a client", "text": "Do it\nmake one made | changed", "repository": "desk"}
	refusal, fault := client.calls("raise", asked)
	page := changePage.FindString(refusal)
	if !fault || page == "" {
		t.Fatalf("a client that may not change the factory yet is told %s", refusal)
	}
	client.allowed(page)
	raised := client.carriedOut(client.does("raise", asked).Act)
	at := func(step string) func() bool {
		return func() bool { return client.does("story", map[string]any{"story": raised.Story}).Step == step }
	}
	w.await("an agent works on it", func() bool { return m.status().workers() == 1 })
	w.await("the client reads that it is worked on", at("first"))
	page = w.open("/f/trial/stories?repository=desk")
	if _, repos, _ := strings.Cut(page, "<h2>Repos</h2>"); !strings.HasPrefix(shown(repos), "trial 1 ") || strings.Contains(shown(page), "desk") {
		t.Errorf("the menu does not list the repository of the factory once, as trial:\n%s", shown(page))
	}
	if text := shown(page); !strings.Contains(text, "Stories of trial") || !strings.Contains(text, "A story of a client") {
		t.Errorf("the address with the name of satelle.toml does not lead to the stories of trial:\n%s", text)
	}
	if rows := regexp.MustCompile(`id="repository-([^"]*)"`).FindAllStringSubmatch(w.open("/f/trial/performance"), -1); len(rows) != 1 || rows[0][1] != "trial" {
		t.Errorf("Performance has the rows %q", rows)
	}
	question := map[string]any{"factories": []string{"trial"}, "parts": map[string]any{"stories": map[string]any{"where": map[string]any{"id": raised.Story}, "give": []string{"step"}}}}
	first, _ := client.call("read", question)
	question["after"], question["wait"] = map[string]any{"trial": client.one(first).Last}, "50s"
	goOn()
	w.await("the client is told that it is done", func() bool {
		said, fault := client.call("read", question)
		if fault {
			t.Fatalf("the wait of the client ends with %s", said)
		}
		question["after"] = map[string]any{"trial": client.one(said).Last}
		return strings.Contains(string(client.one(said).Parts["stories"]), `"step":"last"`)
	})
	if !slices.ContainsFunc(m.log(), func(e entry) bool {
		return e.Item == raised.Story && e.Did == "created" && e.Actor == "Made-up client for ann"
	}) {
		t.Errorf("satelle log does not name the client: %+v", m.log())
	}
}
