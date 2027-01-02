package pages_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/staff"
)

const membersAt = home + "members"

const lastOne = "ann is the last member with the right manage, and one always has it. Give that right to another member first."

func staffed() cloud.Crew {
	roles := []string{"keeper", "mute", "reader"}
	return cloud.Crew{
		Roles:  roles,
		Rights: map[string][]string{"keeper": staff.Rights(), "mute": nil, "reader": {"ask", "follow", "see"}},
		People: []cloud.Person{
			{Name: "ann", Role: "keeper", Rights: staff.Rights(), Address: "ann@example.com", Last: time.Now().Add(-2*time.Hour - 10*time.Second), Stays: lastOne, Roles: []string{"keeper"}},
			{Name: "bo", Role: "reader", Rights: []string{"ask", "follow"}, Address: "bo@example.com", Last: beaten, Roles: roles},
			{Name: "cy", Role: "mute", Address: "cy@example.com", Roles: roles},
		},
		Invitations: []cloud.Invitation{{ID: 7, Name: "dee", Role: "reader", By: "ann", Address: "dee@example.com", Expires: time.Date(2031, 2, 3, 4, 5, 0, 0, time.UTC)}},
	}
}

func TestMembersIsInTheMenuBelowAgentsOnlyForWhoeverManages(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.source.crew = staffed()
	const link = `<a class="to-status" href="` + membersAt + `">Members</a>`
	menu := func(path string) []string { return textsOf(viewsOf(w.page(path))) }

	w.source.rights = []string{"see", "manage"}
	views := menu(home)
	w.equal("the end of the menu", views[len(views)-4:], "Agents 1", "Sessions", "Members", "Scriptorium 8")
	w.equal("the page is marked", markedOf(w.page(membersAt)), membersAt)
	if !strings.Contains(w.page(home), link) {
		t.Error("Active does not lead to Members")
	}

	w.source.rights = slices.DeleteFunc(staff.Rights(), func(right string) bool { return right == "manage" })
	if slices.Contains(menu(home), "Members") || strings.Contains(w.page(home), link) {
		t.Error("whoever does not manage is offered Members")
	}
	if got := w.get(membersAt); got.Code != http.StatusNotFound || strings.Contains(got.Body.String(), "bo") {
		t.Errorf("whoever does not manage opens Members: %d %s", got.Code, got.Body)
	}

	w.source.rights = []string{"manage"}
	if got := w.get(home); got.Code != http.StatusFound || got.Header().Get("Location") != membersAt {
		t.Errorf("the factory leads whoever only manages to %q with %d", got.Header().Get("Location"), got.Code)
	}
	if !strings.Contains(w.page("/f/"), `href="`+membersAt+`"`) {
		t.Error("the tile does not lead whoever only manages to Members")
	}
	w.equal("the menu of whoever only manages", menu(membersAt), "Members")
	body := w.page(membersAt)
	for _, hidden := range []string{"Refresh", "Search", `href="?`, "nut", "Active"} {
		if strings.Contains(between(body, `<main`, `</main>`), hidden) {
			t.Errorf("whoever only manages is shown %q", hidden)
		}
	}
	w.has("whoever only manages", w.openedAt(membersAt, "member-bo"), "Comes in bo@example.com")

	w.source.rights = []string{"follow", "manage"}
	w.equal("the menu of whoever follows and manages", menu(membersAt), "Your requests", "Members")
	if body := w.page(home); !strings.Contains(body, "Your requests") || !strings.Contains(body, `<a href="`+membersAt+`">Members</a>`) {
		t.Error("Your requests does not lead to Members")
	}
	w.source.rights = []string{"follow"}
	if strings.Contains(w.page(home), membersAt) {
		t.Error("Your requests leads whoever does not manage to Members")
	}
}

func TestMembersListsPeopleAndOpenInvitationsWithWhatTheirRolesMayDo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew = staffed()
	const reads, keeps = "raise requests, see everything of the factory", "see everything of the factory, change stories and run the work, answer what needs a person, manage the settings and the members"
	w.equal("the rows", entriesOf(w.page(membersAt)), "member-ann", "member-bo", "member-cy", "invitation-7")
	w.shows(membersAt, "Members 3", "Title Updated")
	for key, want := range map[string]string{
		"member-ann":   "ann role :keeper may :" + keeps + " access :ann@example.com 2h 0m",
		"member-cy":    "cy role :mute may :nothing access :cy@example.com last :not recorded yet —",
		"invitation-7": "dee state :invited role :reader may :" + reads + " access :by link, until 2031-02-03 04:05 UTC —",
	} {
		if got := words(w.line(membersAt, key)); got != want {
			t.Errorf("the closed row says %q, and not %q", got, want)
		}
	}
	w.has("a member", w.openedAt(membersAt, "member-bo"), "May "+reads, "Has now raise requests, follow their own requests", "Comes in bo@example.com", "Last here "+beaten.UTC().Format("2006-01-02 15:04"), "Give this role", "Take out")
	never := w.openedAt(membersAt, "member-cy")
	w.has("a member who was never here", never, "May nothing", "Last here not recorded yet")
	if strings.Contains(never, "Has now") {
		t.Errorf("a member who has what the role gives says %s", never)
	}
	w.has("an invitation", w.openedAt(membersAt, "invitation-7"), "May "+reads, "Comes in dee@example.com, by link, until 2031-02-03 04:05 UTC", "Last here not yet", "Take back")
	w.shows(membersAt, "role :keeper may :"+keeps, "role :mute may :nothing", "role :reader may :"+reads)
	w.source.crew.Rights["reader"] = []string{"ask", "follow", "see", "contribute"}
	w.shows(membersAt, "role :keeper may :"+keeps, "role :reader may :"+reads+", change the stories they contribute to")

	if row, view := words(w.line(membersAt, "invitation-7")), w.openedAt(membersAt, "invitation-7"); strings.Contains(row, "mail :") || strings.Contains(view, "Send again") {
		t.Errorf("without mail an invitation says %q and %q", row, view)
	}
	invite := url.Values{"do": {pages.DoInvite}, "name": {"eve"}, "role": {"reader"}, "address": {"eve@example.com"}}
	w.has("the link without mail", words(w.post(offered{action: membersAt, fields: invite}).Body.String()), "Give this link to eve yourself, as no mail is sent.")
	w.source.crew.Mail = true
	for _, c := range []struct{ state, why, want string }{
		{"", "", "not mailed"},
		{"waits", "", "waits: it is about to be sent"},
		{"waits", "the factory sent 50 mails within a day", "waits: the factory sent 50 mails within a day"},
		{"sent", "", "sent"},
		{"delayed", "its server does not take it", "delayed: its server does not take it"},
		{"delivered", "", "delivered"},
		{"bounced", "no such box", "came back: no such box"},
		{"refused as spam", "its reader marked it", "refused as spam: its reader marked it"},
		{"failed", "Resend refused it", "failed: Resend refused it"},
	} {
		w.source.crew.Invitations[0].State, w.source.crew.Invitations[0].Why = c.state, c.why
		if row := words(w.line(membersAt, "invitation-7")); !strings.Contains(row, "UTC mail :"+c.want+" —") {
			t.Errorf("the row of an invitation that is %q says %q, and not %q", c.state, row, c.want)
		}
		w.has("the view of an invitation", w.openedAt(membersAt, "invitation-7"), "Mail "+c.want+" Last here", "Send again", "Take back")
	}
	w.has("the link with mail", words(w.post(offered{action: membersAt, fields: url.Values{"do": {pages.DoInvite}, "name": {"fay"}, "role": {"reader"}, "address": {"fay@example.com"}}}).Body.String()), "It is mailed to fay@example.com. You can also pass on this link yourself. It is shown only now")
	w.has("the link after Send again", words(w.post(offered{action: membersAt, fields: url.Values{"do": {pages.DoAgain}, "invitation": {"7"}}}).Body.String()), "It is mailed to dee@example.com.", "until 2031-02-03 04:05 UTC", "http://satelle.example/invitation/a-new-word")
}

func TestTheLastWhoManagesIsToldWhyTheyStay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew = staffed()
	row := w.viewed(membersAt, "member-ann")
	w.has("the last who manages", words(row), lastOne, "Give this role")
	if strings.Contains(row, `value="out"`) || strings.Count(row, "<option") != 1 || !strings.Contains(row, "<option selected>keeper</option>") {
		t.Errorf("the last who manages is offered to leave or to be lowered: %s", row)
	}
	if other := w.viewed(membersAt, "member-bo"); !strings.Contains(other, `value="out"`) || strings.Count(other, "<option") != 3 {
		t.Errorf("another member is offered %s", other)
	}
}

func TestPeopleAndServicesAreAddedChangedAndTakenOutOnAPhoneWithoutScriptsByTheKeyboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew = staffed()
	w.source.crew.People = append(w.source.crew.People, cloud.Person{Name: "monitor", Role: "reader", Rights: []string{"ask", "follow"}, Last: beaten, Roles: []string{"keeper", "reader"}, Service: true})
	long := strings.Repeat("unbroken", 12)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	c.Look(360, 800, "light", "reduce")
	c.Open(base + home)
	c.Wait("document.querySelector('.to-status')")
	readable := func(what string) {
		t.Helper()
		for _, width := range []int{360, 1440} {
			for _, scheme := range []string{"light", "dark"} {
				c.Look(width, 800, scheme, "reduce")
				c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s at %d pixels, %s: these are below 4.5:1: %q", what, width, scheme, bad)
				}
				if c.Run("[document.documentElement, ...document.querySelectorAll('.table-scroll, .panel')].filter(e => e.scrollWidth > e.clientWidth).map(e => e.localName + '.' + e.className)", &bad); len(bad) != 0 {
					t.Errorf("%s at %d pixels, %s: wider than there is room: %q", what, width, scheme, bad)
				}
			}
		}
		c.Look(360, 800, "light", "reduce")
	}
	reach := func(selector string) {
		t.Helper()
		reached := false
		for i := 0; i < 80 && !reached; i++ {
			c.Press("Tab")
			c.Run(fmt.Sprintf("document.activeElement.matches(%q) && getComputedStyle(document.activeElement).outlineStyle === 'solid'", selector), &reached)
		}
		if !reached {
			t.Fatalf("the keyboard does not reach %s, or does not show it", selector)
		}
	}
	press := func(selector, then string) {
		t.Helper()
		reach(selector)
		c.Press("Enter")
		c.Wait("document.readyState === 'complete' && " + then)
	}
	did := func(want cloud.CrewChange) {
		t.Helper()
		if n := len(w.source.changed); n == 0 || w.source.changed[n-1] != want {
			t.Errorf("it was changed by %+v, and not last by %+v", w.source.changed, want)
		}
	}

	press(".to-status[href$=members]", "document.querySelector('.invite')")
	reach(".invite [name=address]")
	c.Type("eve@example.com")
	reach(".invite [name=name]")
	c.Type("eve" + long)
	reach(".invite [name=role]")
	c.Press("ArrowDown")
	press(".invite button", "document.querySelector('#link')?.innerText.includes('/invitation/')")
	did(cloud.CrewChange{Do: pages.DoInvite, Name: "eve" + long, Role: "mute", Address: "eve@example.com"})
	readable("the link")

	press("#member-bo .title", "document.querySelector('.item-title')?.textContent === 'bo'")
	readable("the member")
	reach(".entries select")
	c.Press("ArrowUp")
	press(".entries button[value=role]", "!document.querySelector('.item-title') && document.querySelector('#member-ann') && !document.querySelector('.sure')")
	did(cloud.CrewChange{Do: pages.DoRole, Name: "bo", Role: "mute"})

	press("#member-bo .title", "document.querySelector('.item-title')?.textContent === 'bo'")
	press(".entries button[value=out]", "document.querySelector('.sure h2')?.innerText === 'Take bo out of Scriptorium?'")
	readable("the question")
	press(".sure button", "!document.querySelector('.sure') && document.querySelector('#member-ann')")
	did(cloud.CrewChange{Do: pages.DoOut, Name: "bo", Role: "reader"})

	for _, width := range []int{360, 820, 1440} {
		c.Look(width, 800, "light", "reduce")
		var kind struct {
			Text  string
			Whole bool
		}
		c.Run(`(() => { const label = [...document.querySelectorAll('#member-monitor .chip')].find(e => e.innerText.startsWith('kind:'));
			return {Text: label.innerText, Whole: innerWidth < 820 || label.checkVisibility() && label.scrollWidth <= label.clientWidth && label.getBoundingClientRect().bottom <= label.closest('.under').getBoundingClientRect().bottom}; })()`, &kind)
		if kind.Text != "kind:service" || !kind.Whole {
			t.Errorf("at %d pixels the label of a service is %+v", width, kind)
		}
	}
	c.Look(360, 800, "light", "reduce")
	const adds, row = ".panel .filters ", ".entries .panel "
	reach(adds + "[name=name]")
	c.Type("sensor" + long)
	reach(adds + "[name=role]")
	c.Press("ArrowDown")
	press(adds+"button[value=service]", "document.querySelector('#key')?.innerText === 'the-key-of-sensor"+long+"'")
	did(cloud.CrewChange{Do: pages.DoService, Name: "sensor" + long, Role: "mute"})
	readable("the key")

	press("#member-monitor .title", "document.querySelector('.item-title')?.textContent === 'monitor'")
	readable("a service")
	reach(row + "select")
	c.Press("ArrowUp")
	press(row+"button[value=role]", "!document.querySelector('.item-title') && document.querySelector('#member-ann') && !document.querySelector('.sure')")
	did(cloud.CrewChange{Do: pages.DoRole, Name: "monitor", Role: "keeper"})

	press("#member-monitor .title", "document.querySelector('.item-title')?.textContent === 'monitor'")
	press(row+"button[value=rekey]", "document.querySelector('.sure h2')?.innerText === 'Replace the key of monitor in Scriptorium?'")
	readable("the question about the key")
	press(".sure button", "document.querySelector('#key')?.innerText === 'the-key-of-monitor'")
	did(cloud.CrewChange{Do: pages.DoRekey, Name: "monitor", Role: "reader"})

	press("#member-monitor .title", "document.querySelector('.item-title')?.textContent === 'monitor'")
	press(row+"button[value=out]", "document.querySelector('.sure h2')?.innerText === 'Take monitor out of Scriptorium?'")
	press(".sure button", "!document.querySelector('.sure') && document.querySelector('#member-ann')")
	did(cloud.CrewChange{Do: pages.DoOut, Name: "monitor", Role: "reader"})
}

func TestAServiceIsAMemberWithAKeyWhoseRoleGivesItNoMoreThanToPost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew = staffed()
	posted := time.Now().Add(-2*time.Hour - 10*time.Second)
	service := cloud.Person{Name: "monitor", Role: "keeper", Rights: []string{"ask", "follow"}, Last: posted, Roles: []string{"keeper", "reader"}, Service: true}
	silent, letters := service, service
	silent.Name, silent.Last = "silent", time.Time{}
	letters.Name, letters.Address = "letters", "letters@example.com"
	w.source.crew.People = append(w.source.crew.People, service, silent, letters)
	const posts = "raise requests, follow their own requests"
	for name, last := range map[string]string{"monitor": "2h 0m", "silent": "last :not posted yet —"} {
		if got, want := words(w.line(membersAt, "member-"+name)), name+" role :keeper may :"+posts+" access :with a key kind :service "+last; got != want {
			t.Errorf("the closed row says %q, and not %q", got, want)
		}
	}
	row := w.openedAt(membersAt, "member-monitor")
	w.has("a service", row, "Kind kind :service", "May "+posts, "Comes in with a key", "Last posted "+posted.UTC().Format("2006-01-02 15:04"), "Give this role", "Take out", "Replace the key")
	w.has("a service that never posted", w.openedAt(membersAt, "member-silent"), "Last posted not posted yet")
	person := words(w.viewed(membersAt, "member-bo"))
	if strings.Contains(row, "Has now") || strings.Contains(row, "Last here") || strings.Contains(person, "Replace the key") || strings.Contains(person, "kind :service") {
		t.Errorf("a service or a person is shown what is not theirs: %s, %s", row, person)
	}
	byMail := w.openedAt(membersAt, "member-letters")
	if w.has("a service with an address", byMail, "Kind kind :service", "Comes in by mail from letters@example.com", "Last posted "+posted.UTC().Format("2006-01-02 15:04"), "Take out"); strings.Contains(byMail, "Replace the key") {
		t.Errorf("a service without a key is offered another one: %s", byMail)
	}
	if strings.Contains(w.get(membersAt).Body.String(), "Register a service") {
		t.Error("a server without mail offers to register a service by its address")
	}
	sends := func(do, name, role, sure string) *httptest.ResponseRecorder {
		t.Helper()
		return w.post(offered{action: membersAt, fields: url.Values{"do": {do}, "name": {name}, "role": {role}, "sure": {sure}}})
	}
	if got := sends(pages.DoRekey, "monitor", "", "").Body.String(); !strings.Contains(words(got), "Replace the key of monitor in Scriptorium?") || strings.Contains(got, "the-key-of-") || len(w.source.changed) != 0 {
		t.Errorf("before a key is replaced the page says %s", got)
	}
	sure := map[string]string{pages.DoRekey: "yes"}
	for do, name := range map[string]string{pages.DoService: "sensor", pages.DoRekey: "monitor"} {
		if got := sends(do, name, "keeper", sure[do]); got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" || !strings.Contains(got.Body.String(), `<code class="invitation">the-key-of-`+name+`</code>`) || !strings.Contains(got.Body.String(), "It is not shown again.") || strings.Contains(got.Body.String(), "The invitation is made") {
			t.Errorf("%s answers %d %s", do, got.Code, got.Body)
		}
	}
	if got := sends(pages.DoRole, "monitor", "keeper", ""); got.Code != http.StatusSeeOther {
		t.Errorf("a service, which cannot manage, is asked about as one who will: %d %s", got.Code, got.Body)
	}
	before := len(w.source.changed)
	if got := words(sends(pages.DoOut, "monitor", "", "").Body.String()); !strings.Contains(got, "Take monitor out of Scriptorium?") || !strings.Contains(got, "Its key ends at once") || len(w.source.changed) != before {
		t.Errorf("before a service is taken out the page says %s", got)
	}
	if got := words(sends(pages.DoOut, "letters", "", "").Body.String()); !strings.Contains(got, "Mail from its address is held") || strings.Contains(got, "Its key") {
		t.Errorf("before a service with an address is taken out the page says %s", got)
	}
}

func TestMembersListsAReaderAsOneThatOnlyReads(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.crew = staffed()
	sees := []string{"follow", "see"}
	opened := time.Now().Add(-2*time.Hour - 10*time.Second)
	w.source.crew.People = append(w.source.crew.People, cloud.Person{Name: "looker", Rights: sees, Last: opened, Service: true, Reader: true}, cloud.Person{Name: "fresh", Rights: sees, Service: true, Reader: true})
	const may = "see everything of the factory, and change nothing"
	for name, last := range map[string]string{"looker": "2h 0m", "fresh": "last :not recorded yet —"} {
		if got, want := words(w.line(membersAt, "member-"+name)), name+" role :no role may :"+may+" access :with a key kind :reader "+last; got != want {
			t.Errorf("the closed row says %q, and not %q", got, want)
		}
	}
	row := w.openedAt(membersAt, "member-looker")
	w.has("a reader", row, "Kind kind :reader", "May "+may, "Comes in with a key", "Last here "+opened.UTC().Format("2006-01-02 15:04"), "Take out", "Replace the key", "the pages opened with it end at once")
	if strings.Contains(row, "Give this role") || strings.Contains(row, "osted") {
		t.Errorf("a reader is shown what is a service's: %s", row)
	}
	sends := func(do, name string) string {
		t.Helper()
		return w.post(offered{action: membersAt, fields: url.Values{"do": {do}, "name": {name}}}).Body.String()
	}
	for do, asks := range map[string]string{pages.DoRekey: "Replace the key of looker in Scriptorium?", pages.DoOut: "Take looker out of Scriptorium?"} {
		if got := words(sends(do, "looker")); !strings.Contains(got, asks) || !strings.Contains(got, "the pages opened with it end at once") || len(w.source.changed) != 0 {
			t.Errorf("before %s the page says %s", do, got)
		}
	}
	if got := sends(pages.DoReader, "check"); !strings.Contains(got, `<code class="invitation">the-key-of-check</code>`) || !strings.Contains(got, "It is not shown again.") {
		t.Errorf("after a reader is added the page says %s", got)
	}
}

func TestMembersOffersOnlyServicesAndReadersWhereNoRoleIsDescribed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	posts := []string{"ask", "follow"}
	w.source.crew = cloud.Crew{People: []cloud.Person{
		{Name: "ann", Rights: staff.Rights(), Address: "ann@example.com", Stays: lastOne},
		{Name: "monitor", Rights: posts, Service: true},
	}}
	for key, want := range map[string]string{
		"member-ann":     "ann role :every right may :see everything",
		"member-monitor": "monitor role :no role may :raise requests, follow their own requests access :with a key kind :service",
	} {
		if got := words(w.line(membersAt, key)); !strings.HasPrefix(got, want) {
			t.Errorf("the closed row says %q, and not %q", got, want)
		}
	}
	w.shows(membersAt, "describe no role, so nobody can be invited", "It can only raise requests and read what became of its own.")
	offered := func() (texts []string) {
		t.Helper()
		body := w.page(membersAt)
		if strings.Contains(body, `value="invite"`) || strings.Contains(body, `name="role"`) {
			t.Errorf("the page offers to invite, or a role to choose:\n%s", body)
		}
		for _, o := range forms(body) {
			texts = append(texts, o.text)
		}
		return texts
	}
	w.same("a server without mail", offered(), "Name that the others see Add the service", "Name that the others see Add the reader", "Allow without a confirmation")
	w.source.crew.Mail = true
	w.same("a server with mail", offered(), "Name that the others see Add the service", "Name that the others see Add the reader", "Address Name that the others see Register", "Allow without a confirmation")
	adds := w.form(membersAt, "Add the service")
	if got := w.post(adds, "do", pages.DoService, "name", "sensor"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "the-key-of-sensor") {
		t.Errorf("the form answers %d %s", got.Code, got.Body)
	}
	if want := []cloud.CrewChange{{Do: pages.DoService, Name: "sensor"}}; !slices.Equal(w.source.changed, want) {
		t.Errorf("it was changed by %+v, and not by %+v", w.source.changed, want)
	}
}
