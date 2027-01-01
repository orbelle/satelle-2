package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const (
	changes = "/f/north/changes?less=1"
	asking  = "GET /f/{factory}/changes"
)

func markOf(t *testing.T, c cost) string {
	t.Helper()
	var said struct{ Mark string }
	if err := json.Unmarshal([]byte(c.body), &said); err != nil || c.status != http.StatusOK || said.Mark == "" {
		t.Fatalf("AC3: an asking answers %d %q: %v", c.status, c.body, err)
	}
	return said.Mark
}

func TestAnAskingCostsTheSignInOnlyAC3(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	l := &large{Stage: c.Stage, t: t, server: c.server, browser: c.browser}
	l.machine("home", "")
	numbers := c.factory.finds(missing("quill", engine.KindLimit), missing("ink", engine.KindLimit))
	row := func(number uint64) string { return fmt.Sprintf(`id="trouble-%d"`, number) }
	action := fmt.Sprintf("/f/north/needs/%d", numbers[0])
	if left := c.browser.Follow(c.browser.Submit(c.browser.Open(c.server+action), action+"/clear", nil)); strings.Contains(left.Body, row(numbers[0])) || !strings.Contains(left.Body, row(numbers[1])) || !strings.Contains(left.Body, "Show 1 cleared") {
		t.Fatalf("of two limits one is not cleared:\n%s", left.Body)
	}
	const statements = "satelle_database_statements_total"
	before := l.metric(statements, "none")
	shown := l.ask("/f/north/", routes["/f/north/"], "")
	tokens := regexp.MustCompile(`data-version="([^"]+)"`).FindAllStringSubmatch(shown.body, -1)
	if len(tokens) != 2 {
		t.Fatalf("the page has %d parts with a version", len(tokens))
	}
	changes := changes + "&menu=" + tokens[0][1] + "&content=" + tokens[1][1]
	first := l.ask(changes, asking, "")
	if !strings.Contains(first.body, `"due":[]`) {
		t.Errorf("with nothing new an asking answers %s", first.body)
	}
	if first.statements != 1 || first.rows != 1 {
		t.Errorf("AC3: an asking makes %d statements and reads %d rows, and not only the sign-in", first.statements, first.rows)
	}
	mark := markOf(t, first)
	if !strings.Contains(shown.body, `data-mark="`+mark+`"`) {
		t.Errorf("AC3: the page does not have the mark %s of an asking", mark)
	}
	list := l.ask("/f/", routes["/f/"], "")
	all := l.ask("/f/changes", "GET /f/changes", "")
	if all.statements != 1 || all.rows != 1 {
		t.Errorf("AC7: an asking for the list makes %d statements and reads %d rows, and not only the sign-in", all.statements, all.rows)
	}
	whole := markOf(t, all)
	if !strings.Contains(list.body, `data-mark="`+whole+`"`) {
		t.Errorf("AC7: the list does not have the mark %s of an asking", whole)
	}
	c.factory.story("sto_2", "Sonnet of dust")
	c.factory.send()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if markOf(t, l.fetch(changes, "")) != mark && markOf(t, l.fetch("/f/changes", "")) != whole {
			break
		}
		if time.Now().After(end) {
			t.Fatal("AC3: an event is never seen")
		}
	}
	if l.metric(statements, "look") == 0 || l.metric(statements, "none") != before {
		t.Errorf("AC3: the metrics do not count what the server looks at by itself:\n%s", l.metrics())
	}
	if got := l.fetch("/f/absent/changes", ""); got.status != http.StatusNotFound {
		t.Errorf("AC3: a factory of nobody answers %d", got.status)
	}
	for _, path := range []string{changes, "/f/changes"} {
		if out := browsertest.New(t, nil).Open(c.server + path); out.Status != http.StatusSeeOther {
			t.Errorf("AC3: one who is not signed in gets %d at %s", out.Status, path)
		}
	}
}
