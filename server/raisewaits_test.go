package server_test

import (
	"html"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/server/mcp"
)

func TestRaisingNeverQueuesAC1AnOwnersStoryFromTheWebOrMCPWaitsUnconfirmed(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	bobS := actor{e, e.session(bob)}
	web, result := bobS.raise(storyForm("Raised on the web by the owner", "satelle-2", goodSections()))
	viaMCP := e.create(e.writeToken(bob.Subject), createArgs("Raised over MCP by the owner", "satelle-2", goodSections()))
	if viaMCP["state"] != "unconfirmed" || viaMCP["inbox"] != factory.InboxUnconfirmed {
		t.Errorf("AC1: create_story by the owner answered %v", viaMCP)
	}
	s := snapshot(t, data)
	for _, id := range []string{web, viaMCP["id"].(string)} {
		it := s.Items[id]
		if !it.AwaitsConfirmation() || it.Station != "" || it.Unconfirmed.RaisedBy != "bob" {
			t.Errorf("AC1: %s raised by the owner does not wait unconfirmed: %+v", id, it)
		}
	}
	if !strings.Contains(html.UnescapeString(result), "Raising never queues a story: it waits unconfirmed in the inbox") {
		t.Errorf("AC1: the raise result page does not say the story waits unconfirmed:\n%s", mainOf(result))
	}
}

func TestRaisingNeverQueuesAC7TheWebStoryPageAndTheMCPGuideSayRaisingNeverQueuesAndConfirmDoes(t *testing.T) {
	e, _, ids := unconfirmedEnv(t)
	for _, who := range []actor{{e, e.session(bob)}, {e, e.session(carol)}} {
		_, body := e.get(itemPath(ids[0]), nil, who.session)
		if page := html.UnescapeString(body); !strings.Contains(page, "Raising never queues a story; confirm does.") {
			t.Errorf("AC7: the web story page lacks the rule:\n%s", mainOf(page))
		}
	}
	guide := strings.Join(strings.Fields(mcp.Guide), " ")
	for _, want := range []string{
		"Raising never queues a story, whoever raised it: it waits unconfirmed",
		"Confirm does queue it",
		"Raising never queues a story; confirm does",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("AC7: the MCP guide lacks %q", want)
		}
	}
	for _, tool := range []mcp.Tool{mcp.CreateStory(), mcp.ConfirmStory()} {
		if !strings.Contains(tool.Description, "Raising never queues a story") {
			t.Errorf("AC7: %s's description does not say raising never queues a story: %s", tool.Name, tool.Description)
		}
	}
}
