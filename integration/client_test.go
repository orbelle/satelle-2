package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

type assistant struct {
	*installed
	session *mcp.ClientSession
}

func (i *installed) assistant(server string, b *browsertest.Browser) *assistant {
	i.t.Helper()
	const back = "https://client.example/back"
	oauth, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Made-up client", RedirectURIs: []string{back}, GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none"}},
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			done := b.Submit(b.Open(args.URL), "/oauth/authorize", url.Values{"decision": {"allow"}})
			to, err := url.Parse(done.Header.Get("Location"))
			if err != nil || done.Status != http.StatusSeeOther {
				return nil, fmt.Errorf("the page answers %d: %s", done.Status, done.Body)
			}
			q := to.Query()
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		i.t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "made-up", Version: "1"}, nil).Connect(i.t.Context(), &mcp.StreamableClientTransport{Endpoint: server + "/mcp", OAuthHandler: oauth}, nil)
	if err != nil {
		i.t.Fatal(err)
	}
	i.t.Cleanup(func() { session.Close() })
	return &assistant{i, session}
}

type told struct {
	Page string
	Data struct {
		Act, State, Story, Reason, Step string
		Asks                            []struct{ For uint64 }
		Example                         struct {
			Title, Text, Category, Repository string
			Tags                              []string
		}
	}
}

func (a *assistant) calls(tool string, args map[string]any) (text string, fault bool) {
	a.t.Helper()
	args["factory"] = "trial"
	r, err := a.session.CallTool(a.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		a.t.Fatal(err)
	}
	return r.Content[0].(*mcp.TextContent).Text, r.IsError
}

func (a *assistant) does(tool string, args map[string]any) (got told) {
	a.t.Helper()
	text, fault := a.calls(tool, args)
	if err := json.Unmarshal([]byte(text), &got); err != nil || fault {
		a.t.Fatalf("AC8: %s answers %s", tool, text)
	}
	return got
}

func (a *assistant) comes(what string, done func() bool) {
	a.t.Helper()
	a.until(what, func() bool {
		if done() {
			return true
		}
		time.Sleep(400 * time.Millisecond)
		return false
	})
}

func (a *assistant) carriedOut(act string) (got told) {
	a.t.Helper()
	a.comes(act+" is carried out", func() bool {
		if got = a.does("act", map[string]any{"act": act}); got.Data.State == "refused" {
			a.t.Fatalf("AC8: it was refused: %s", got.Data.Reason)
		}
		return got.Data.State == "carried out"
	})
	return got
}

func (a *assistant) comesTo(story, step string) (got told) {
	a.t.Helper()
	a.comes(story+" comes to "+step, func() bool {
		got = a.does("story", map[string]any{"story": story})
		return got.Data.Step == step
	})
	return got
}

func TestAnAIClientRaisesAStoryAC8(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	at := filepath.Join(i.factory, ".satelle")
	for name, text := range map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n[people]\nann = [\"reader\"]\n",
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\n[steps.draft]\ncommand = \"work\"\ngates = [\"neat\"]\npass = \"desk\"\n" +
			"[steps.desk]\ngates = [\"liked\"]\npass = \"sent\"\n[steps.sent]\nend = true\n",
	} {
		writeFile(t, filepath.Join(at, name), text)
	}
	git(t, i.factory, "add", "--all")
	git(t, i.factory, "commit", "-q", "-m", "Ask")
	i.ok("apply")
	i.login(server, b)
	i.ok("join")
	i.serve()

	a := i.assistant(server, b)
	letter := map[string]any{"key": "letter", "title": "A letter", "text": "Dear reader", "category": "letter", "repository": "trial"}
	refusal, fault := a.calls("raise", letter)
	page := regexp.MustCompile(`http://\S+/clients/change\?\S+`).FindString(refusal)
	if !fault || page == "" {
		t.Fatalf("AC8: a client that may not change the factory is told %s", refusal)
	}
	if done := b.Submit(b.Open(page), "/clients/change", url.Values{"decision": {"allow"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("AC8: the person who allows it is answered %d:\n%s", done.Status, done.Body)
	}
	raised := a.carriedOut(a.does("raise", letter).Data.Act)
	id := raised.Data.Story
	a.comesTo(id, "desk")

	like := a.does("form", map[string]any{}).Data.Example
	again := a.carriedOut(a.does("raise", map[string]any{"key": "again", "title": like.Title, "text": like.Text, "category": like.Category, "repository": like.Repository, "tags": like.Tags}).Data.Act)
	if like.Title != "A letter" || again.Data.Story == id {
		t.Errorf("AC7: the example is %+v, and raising it makes %s", like, again.Data.Story)
	}
	a.comesTo(again.Data.Story, "desk")

	var asked told
	a.comes("the reader is asked", func() bool {
		asked = a.does("story", map[string]any{"story": id})
		return len(asked.Data.Asks) == 1
	})
	answer := a.does("answer", map[string]any{"key": "yes", "story": id, "for": asked.Data.Asks[0].For, "answer": "yes", "reason": "it is kind"})
	if answer.Data.State != "waits for the person" || !strings.HasPrefix(answer.Page, server+"/f/trial/acts/act_") {
		t.Fatalf("AC8: the client that answers for the reader is told %+v", answer)
	}
	of := func() (found []ledger.Event) {
		for _, e := range i.readBack(b, server) {
			if e.Session == answer.Data.Act {
				found = append(found, e)
			}
		}
		return found
	}
	if held := of(); len(held) != 0 || a.does("story", map[string]any{"story": id}).Data.Step != "desk" {
		t.Errorf("AC8: before the person confirmed it the ledger holds %+v", held)
	}
	confirm := b.Open(answer.Page)
	if !strings.Contains(confirm.Body, "it is kind</textarea>") {
		t.Errorf("AC4: what the client proposed is not filled in:\n%s", confirm.Body)
	}
	b.Submit(confirm, strings.TrimPrefix(answer.Page, server), url.Values{"answer": {"yes"}, "reason": {"it is kind"}})
	a.comesTo(id, "sent")
	if held := of(); len(held) != 1 || held[0].Actor != "ann" || held[0].ActorKind != ledger.KindPerson || held[0].Operation != "engine.finished" {
		t.Errorf("AC8: the answer is in the ledger as %+v", held)
	}
	for _, e := range i.readBack(b, server) {
		if (e.Session == raised.Data.Act || e.Session == again.Data.Act) && (e.Actor != "Made-up client for ann" || e.ActorKind != ledger.KindAgent) {
			t.Errorf("AC3: the client raised a story as %+v", e)
		}
	}
}
