package integration

import (
	"fmt"
	"net/http"
	"os/user"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAnAgentInvitesPeopleWithCommandsAlone(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	w.mail = posttest.New(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", map[string]string{"satelle.toml": strings.Replace(settings("trial", "items = 1"), "ann = [\"reader\"]\n", fmt.Sprintf("ann = [\"reader\", \"admin\"]\n%q = [\"admin\"]\n"+
		"[roles]\nreader = []\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n", u.Username), 1)})
	m.works()

	type invitation struct {
		ID                                 int64
		Address, Name, Role, By, Mail, Why string
		Expires                            time.Time
	}
	open := func() (all []invitation) {
		t.Helper()
		m.reads(&all, "invitation", "ls")
		return all
	}
	linked := func(said string) string {
		t.Helper()
		link := regexp.MustCompile(`http://\S+/invitation/\S+`).FindString(said)
		if link == "" {
			t.Fatalf("no link is printed:\n%s", said)
		}
		return link
	}
	refused := func(want string, args ...string) {
		t.Helper()
		if out, err := m.satelle(append([]string{"invitation"}, args...)...); err == nil || !strings.Contains(out, want) {
			t.Errorf("%q ends with %v, and does not say %q:\n%s", args, err, want, out)
		}
	}
	w.await("the server knows the roles", func() bool {
		out, err := m.satelle("invitation", "new", "di@example.com", "di", "--role", "admin")
		return err != nil && strings.Contains(out, "the role admin has the right manage") && strings.Contains(out, "Add --sure if this is meant")
	})
	if all := open(); len(all) != 0 {
		t.Fatalf("without --sure %+v is open", all)
	}
	linked(m.ok("invitation", "new", "di@example.com", "di", "--role", "admin", "--sure"))
	said := m.ok("invitation", "new", "cy@example.com", "cy", "--role", "user")
	first := linked(said)
	if !strings.Contains(said, "it is mailed to cy@example.com") {
		t.Errorf("it does not say that it is mailed:\n%s", said)
	}
	w.await("both are mailed", func() bool { all := open(); return len(all) == 2 && all[0].Mail == "sent" && all[1].Mail == "sent" })
	all := open()
	lines := strings.Split(m.ok("invitation", "ls"), "\n")
	if len(lines) != len(all) || all[0].Name != "di" || all[0].Role != "admin" || all[1].Address != "cy@example.com" {
		t.Fatalf("listed are %+v and\n%s", all, strings.Join(lines, "\n"))
	}
	for n, i := range all {
		want := []string{fmt.Sprint(i.ID), i.Address, i.Name, i.Role, "by", i.By, "until", i.Expires.UTC().Format(time.RFC3339), i.Mail}
		if got := strings.Join(strings.Fields(lines[n]), " "); got != strings.Join(want, " ") {
			t.Errorf("the line is %q, and --json gives %q", got, want)
		}
	}

	refused("An invitation for that name or address is open", "new", "cy@example.com", "cy", "--role", "user")
	second := linked(m.ok("invitation", "again", fmt.Sprint(all[1].ID)))
	if second == first {
		t.Error("the invitation that is sent again has the link of before")
	}
	refused("That invitation is not open any more", "again", fmt.Sprint(all[1].ID))
	m.ok("invitation", "withdraw", fmt.Sprint(all[0].ID))
	refused("That invitation is not open any more", "withdraw", fmt.Sprint(all[0].ID))
	if left := open(); len(left) != 1 || left[0].Name != "cy" {
		t.Errorf("after di is withdrawn %+v is open", left)
	}
	w.await("the second mail to cy went out", func() bool { return len(w.mail.Sent()) == 3 })
	if sent := w.mail.Sent()[2]; !strings.Contains(sent.Text, second) {
		t.Errorf("the mail does not hold the link that is printed:\n%s", sent.Text)
	}
	browser := browsertest.New(t, nil)
	page := cloudtest.SignIn(browser, w.issuer, w.server, cloudtest.Person{Subject: "sub-cy", Email: "cy@example.com"}, strings.TrimPrefix(second, w.server))
	if joined := browser.Follow(browser.Submit(page, second, nil)); joined.Status != http.StatusOK || joined.URL.Path != "/f/trial/" {
		t.Errorf("cy does not join: %d at %s\n%s", joined.Status, joined.URL, joined.Body)
	}
	if left := open(); len(left) != 0 {
		t.Errorf("after cy joined %+v is open", left)
	}
}
