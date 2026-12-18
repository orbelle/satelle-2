package server_test

import (
	"html"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestFollowUpAC3TheWebStoryPageNamesTheParentAndItsState(t *testing.T) {
	data := actionVolume(t, twoMembers())
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	raise := func(title, parent string) string {
		t.Helper()
		r, err := f.NewStory("bob", factory.StoryFile{Title: title, Member: "satelle-2", Category: "feature", Source: "-", FollowUpOf: parent,
			Body: "## Description\n" + goodIntent + " " + title + "\n\n## Acceptance criteria\n" + goodCriteria})
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	parent := raise("The parent story", "")
	child := raise("The follow-up story", parent)
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	_, body := e.get(itemPath(child), nil, e.session(bob))
	page := html.UnescapeString(body)
	want := `<tr><th>Follow-up of</th><td class="follow-up-of wrap"><a href="` + itemPath(parent) + `">` + parent + `</a> (`
	if !strings.Contains(page, want) || !strings.Contains(page, ") The parent story</td></tr>") ||
		!strings.Contains(page, "<tr><th>Inbox state</th><td>unconfirmed</td></tr>") {
		t.Fatalf("AC3: the follow-up's page does not name its parent and its state:\n%s", mainOf(page))
	}
	_, body = e.get(itemPath(parent), nil, e.session(bob))
	if strings.Contains(body, "Follow-up of") {
		t.Fatalf("AC3: the parent's page names a parent:\n%s", mainOf(html.UnescapeString(body)))
	}
}
