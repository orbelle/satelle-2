package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/staff"
)

type club struct {
	*cloudtest.Stage
	t           *testing.T
	hub, server string
	ann         *browsertest.Browser
	at          client.SignIn
	north       *factory
}

var ranks = map[string][]string{
	"asker": {"ask"}, "follower": {"follow"}, "seer": {"see"}, "contributor": {"contribute"}, "changer": {"change"}, "answerer": {"answer"}, "manager": {"manage"}, "admin": staff.Rights(),
}

func ranked(set *engine.Set) {
	set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}}
	for role, rights := range ranks {
		set.Roles[role] = rights
	}
	set.People = map[string][]string{"ann": {"patron", "admin"}}
	set.Requests = &engine.Requests{Workflow: "essay"}
	set.Inbox = &engine.Inbox{Workflow: "essay", Status: []engine.InboxStatus{{Name: "open", Steps: []string{"idea", "inking", "shelf", "limbo"}, New: true}, {Name: "over", Steps: []string{"printed", "binned"}}}}
}

func newClub(t *testing.T, s *cloudtest.Stage) *club {
	t.Helper()
	c := &club{Stage: s, t: t, hub: s.StartHub().URL}
	c.server = s.StartServer(cloudtest.Ann, c.hub).URL
	c.ann = s.SignIn(c.server, cloudtest.Ann)
	c.at = signedIn(t, c.server, c.hub, c.ann)
	c.north = c.founded("north")
	return c
}

func (c *club) founded(name string) *factory {
	c.t.Helper()
	f := joined(c.t, c.at, name, ranked)
	f.story("sto_1", "Ode to rain")
	f.send()
	return f
}

func nameFor(role string) string { return "a-" + role }

func personOf(name string) cloudtest.Person {
	return cloudtest.Person{Subject: "sub-" + name, Email: name + "@example.com", Principal: name}
}

func (c *club) asks(b *browsertest.Browser, factory string, values url.Values) *browsertest.Page {
	c.t.Helper()
	page := b.Open(c.server + "/settings")
	form := url.Values{"form": {page.Field("form")}}
	for name, value := range values {
		form[name] = value
	}
	return b.Post(page, "/f/"+factory+"/members", form)
}

func (c *club) invites(name, role string) (link string) {
	c.t.Helper()
	page := c.asks(c.ann, "north", url.Values{"do": {"invite"}, "address": {personOf(name).Email}, "name": {name}, "role": {role}, "sure": {"yes"}})
	link = regexp.MustCompile(regexp.QuoteMeta(c.server) + `/invitation/[^<"\s]+`).FindString(page.Body)
	if page.Status != http.StatusOK || link == "" {
		c.t.Fatalf("no invitation is made: %d\n%s", page.Status, page.Body)
	}
	return link
}

func (c *club) signsIn(name, to string) (*browsertest.Browser, *browsertest.Page) {
	c.t.Helper()
	b := browsertest.New(c.t, nil)
	return b, cloudtest.SignIn(b, c.Issuer, c.server, personOf(name), to)
}

func (c *club) member(name, role string) *browsertest.Browser {
	c.t.Helper()
	link := c.invites(name, role)
	b, page := c.signsIn(name, strings.TrimPrefix(link, c.server))
	if done := b.Submit(page, link, nil); done.Status != http.StatusSeeOther || done.Header.Get("Location") != "/f/north/" {
		c.t.Fatalf("%s does not join: %d\n%s", name, done.Status, done.Body)
	}
	return b
}

func (c *club) gives(values url.Values) {
	c.t.Helper()
	values.Set("sure", "yes")
	if done := c.asks(c.ann, "north", values); done.Status != http.StatusSeeOther {
		c.t.Fatalf("%v is answered %d:\n%s", values, done.Status, done.Body)
	}
}

func has(role string, any ...string) bool {
	return slices.ContainsFunc(any, func(right string) bool { return staff.Gives(ranks[role], right) })
}

func TestOnlyAConfirmedAddressJoinsByItsLink(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	made := c.asks(c.ann, "north", url.Values{"do": {"invite"}, "address": {personOf("bo").Email}, "name": {"bo"}, "role": {"user"}})
	link := regexp.MustCompile(`<code id="link">([^<]+)</code> <button type="button" data-copy="link" hidden>Copy</button>`).FindStringSubmatch(made.Body)
	if made.Status != http.StatusOK || link == nil || made.Header.Get("Cache-Control") != "no-store" || strings.Contains(made.Body, `id="refresh"`) {
		t.Fatalf("the link is not shown to be copied, or not kept from a cache and a refresh: %d %v\n%s", made.Status, made.Header, made.Body)
	}
	path := strings.TrimPrefix(link[1], c.server)
	if again := c.ann.Open(c.server + "/f/north/members"); !strings.Contains(again.Body, ">bo</a>") || strings.Contains(again.Body, path) {
		t.Errorf("the page that is opened again does not list bo, or shows the link again:\n%s", again.Body)
	}

	bo := personOf("bo")
	c.Issuer.SignIn(oidctest.Identity{Subject: bo.Subject, Email: bo.Email})
	b := browsertest.New(t, nil)
	if page := b.Follow(b.Open(c.server + "/auth/login?to=" + url.QueryEscape(path))); page.Status != http.StatusForbidden {
		t.Errorf("an address that the provider has not confirmed signs in: %d\n%s", page.Status, page.Body)
	}
	if _, page := c.signsIn("stranger", path); page.Status != http.StatusForbidden {
		t.Errorf("a stranger with the link signs in: %d\n%s", page.Status, page.Body)
	}
	c.invites("dee", "user")
	dee, opened := c.signsIn("dee", path)
	taken := dee.Post(dee.Open(c.server+"/settings"), path, url.Values{"form": {dee.Open(c.server + "/settings").Field("form")}})
	for what, page := range map[string]*browsertest.Page{"opens": opened, "accepts": taken} {
		if page.Status != http.StatusNotFound || !strings.Contains(page.Body, "This invitation is not good for you") || strings.Contains(page.Body, bo.Email) {
			t.Errorf("another person who %s the link is answered %d:\n%s", what, page.Status, page.Body)
		}
	}

	person, page := c.signsIn("bo", path)
	if page.Status != http.StatusOK || !strings.Contains(page.Body, "ann invites you to the factory <strong>north</strong> as <strong>user</strong>") {
		t.Fatalf("whoever is invited is shown %d:\n%s", page.Status, page.Body)
	}
	if got := person.Open(c.server + "/f/north/"); got.Status != http.StatusNotFound {
		t.Errorf("opening the link joined them: %d", got.Status)
	}
	if done := person.Submit(page, path, nil); done.Status != http.StatusSeeOther {
		t.Fatalf("whoever is invited does not join: %d\n%s", done.Status, done.Body)
	}
	if got := person.Open(c.server + "/f/north/"); got.Status != http.StatusOK {
		t.Errorf("whoever joined does not open the factory: %d", got.Status)
	}
	if again := person.Submit(page, path, nil); again.Status != http.StatusNotFound {
		t.Errorf("the link works again: %d", again.Status)
	}
}

func TestOnlyWhoeverManagesReadsTheAddressesOfMembers(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.member("bo", "user")
	c.invites("dee", "user")
	hidden := []string{cloudtest.Ann.Email, personOf("bo").Email, personOf("dee").Email}
	invitation := regexp.MustCompile(`id="(invitation-\d+)"`).FindStringSubmatch(c.ann.Open(c.server + "/f/north/members").Body)
	if invitation == nil {
		t.Fatal("the invitation of dee is not listed")
	}
	for role := range ranks {
		b := c.member(nameFor(role), role)
		seen := ""
		for _, path := range []string{"/f/", "/f/north/", "/f/north/now", "/f/north/agents", "/f/north/machines", "/f/north/stories/sto_1", "/f/north/members", "/f/north/members/" + invitation[1], "/events?factory=north"} {
			seen += b.Open(c.server + path).Body
		}
		for _, address := range hidden {
			if strings.Contains(seen, address) != has(role, "manage") {
				t.Errorf("%s: that they read %s is %v", role, address, !has(role, "manage"))
			}
		}
		if row := b.Open(c.server + "/f/north/members/member-bo").Body; has(role, "manage") && (!strings.Contains(row, `>bo</h1>`) || !strings.Contains(row, "<span>"+personOf("bo").Email+"</span>")) {
			t.Errorf("%s does not read who bo is", role)
		}
	}
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var changes, addresses int
	if err := conn.QueryRow(t.Context(), "SELECT count(*), count(*) FILTER (WHERE to_jsonb(a)::text LIKE '%@example.com%') FROM cloud.acts a").Scan(&changes, &addresses); err != nil {
		t.Fatal(err)
	}
	if changes == 0 || addresses != 0 {
		t.Errorf("%d of the %d changes that go to the ledger hold an address", addresses, changes)
	}
}

func (c *club) troubled(factory string, at client.SignIn, b *browsertest.Browser, server ...string) (id string) {
	c.t.Helper()
	if _, err := at.Beat(c.t.Context(), factory, cloud.Beat{Version: "1", Offer: json.RawMessage(`{"items":1,"lacks":{"tool quill":"it is not installed"}}`)}); err != nil {
		c.t.Fatal(err)
	}
	for end := time.Now().Add(time.Minute); id == ""; time.Sleep(100 * time.Millisecond) {
		if m := issued.FindStringSubmatch(b.Open(append(server, c.server)[0] + "/f/" + factory + "/").Body); m != nil {
			id = m[2]
		}
		if time.Now().After(end) {
			c.t.Fatalf("the trouble of %s never becomes an issue", factory)
		}
	}
	return id
}

var viewsOf = []string{"now", "needs", "running", "stopped", "hold", "waiting", "machines", "agents", "inbox", "stories", "stories?q=rain", "stories/sto_1", "changes", "queues/monday", "performance", "members", "issues"}

func (c *club) sameAsNone(b *browsertest.Browser, who, path string) {
	c.t.Helper()
	got, none := b.Open(c.server+path), b.Open(c.server+strings.NewReplacer("north", "nowhere", "south", "nowhere", "west", "nowhere").Replace(path))
	if got.Status != http.StatusNotFound || got.Status != none.Status || got.Body != none.Body {
		c.t.Errorf("%s: %s answers %d, and what does not exist %d", who, path, got.Status, none.Status)
	}
}

func TestEachRightOpensOnlyItsPagesAndTools(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	id := c.troubled("north", c.at, c.ann)
	for role := range ranks {
		b := c.member(nameFor(role), role)
		opens := func(path string, rights ...string) {
			t.Helper()
			if !has(role, rights...) {
				c.sameAsNone(b, role, path)
				return
			}
			got := b.Open(c.server + path)
			if got.Status == http.StatusFound {
				got = b.Open(c.server + got.Header.Get("Location"))
			}
			if got.Status != http.StatusOK {
				t.Errorf("%s: %s answers %d", role, path, got.Status)
			}
		}
		opens("/f/north/", "see", "follow", "manage")
		opens("/events?factory=north", "see")
		for _, path := range viewsOf {
			rights := []string{"see"}
			if path == "members" {
				rights = []string{"manage"}
			}
			opens("/f/north/"+path, rights...)
		}
		opens("/f/north/issues/"+id, "see")
		opens("/f/north/stories?q="+id, "see")

		invite := url.Values{"do": {"invite"}, "address": {"x-" + role + "@example.com"}, "name": {"x-" + role}, "role": {"user"}}
		got, none := c.asks(b, "north", invite), c.asks(b, "nowhere", invite)
		if has(role, "manage") {
			if got.Status != http.StatusOK {
				t.Errorf("%s invites nobody: %d\n%s", role, got.Status, got.Body)
			}
		} else if got.Status != http.StatusNotFound || got.Body != none.Body {
			t.Errorf("%s invites, and is answered %d:\n%s", role, got.Status, got.Body)
		}
		settings := b.Open(c.server + "/settings")
		clears := func(factory string) *browsertest.Page {
			return b.Post(settings, "/f/"+factory+"/issues/"+id+"/clear", url.Values{"form": {settings.Field("form")}, "level": {"1"}})
		}
		if got, none := clears("north"), clears("nowhere"); has(role, "see") && got.Status != http.StatusSeeOther || !has(role, "see") && (got.Status != http.StatusNotFound || got.Body != none.Body) {
			t.Errorf("%s clears an issue, and is answered %d:\n%s", role, got.Status, got.Body)
		}
		start := url.Values{"form": {settings.Field("form")}, "what": {"start"}, "about": {"monday"}}
		if got := b.Post(settings, "/f/north/acts/act_"+strings.Repeat("1", 32), start); (got.Status == http.StatusForbidden && strings.Contains(got.Body, "This needs the right change")) == has(role, "change") {
			t.Errorf("%s starts a queue, and is answered %d", role, got.Status)
		}
		raise := url.Values{"form": {settings.Field("form")}, "what": {"raise"}, "about": {"sto_1"}, "for": {"3"}, "to": {"sto_2"}}
		if got := b.Post(settings, "/f/north/acts/act_"+strings.Repeat("2", 32), raise); (got.Status == http.StatusForbidden && strings.Contains(got.Body, "This needs the right change") || got.Status == http.StatusNotFound) == has(role, "change") {
			t.Errorf("%s raises a draft, and is answered %d", role, got.Status)
		}

		session := connected(t, c.Stage, c.server, b)
		call := func(tool string, more ...string) (string, bool) {
			t.Helper()
			args := map[string]any{"key": role}
			for name, value := range callsOf[tool] {
				args[name] = value
			}
			for name, value := range changesOf[tool] {
				args[name] = value
			}
			args["factory"] = "north"
			if tool == "factories" {
				args = map[string]any{}
			} else if callsOf[tool] != nil {
				delete(args, "key")
			}
			for i := 0; i < len(more); i += 2 {
				args[more[i]] = more[i+1]
			}
			return called(t, session, tool, args)
		}
		for tool, rights := range map[string][]string{"factories": staff.Rights(), "overview": {"see"}, "releases": {"see"}, "machines": {"see"}, "stories": {"see", "follow"}, "story": {"see"}, "text": {"see"}, "form": {"see", "ask", "change"}} {
			got, fault := call(tool)
			asks := object{}
			if tool != "factories" {
				asks = viaRead(tool, callsOf[tool])
			}
			if by, refused := called(t, session, "read", asks); refused != fault || fault && by != got {
				t.Errorf("%s: read answers for the tool %s %s, and the tool %s", role, tool, by, got)
			}
			if has(role, rights...) {
				if fault {
					t.Errorf("%s: the tool %s answers %s", role, tool, got)
				}
				continue
			}
			none, _ := call(tool, "factory", "nowhere")
			if has(role, "follow") && (tool == "story" || tool == "text") {
				none, _ = call(tool, "story", "none")
			}
			if !fault || got != none {
				t.Errorf("%s: the tool %s answers %s, and of what does not exist %s", role, tool, got, none)
			}
		}
		for part, rights := range map[string][]string{"stories": {"see", "follow"}, "runs": {"see"}, "events": {"see"}, "machines": {"see"}, "issues": {"see"}} {
			if got, fault := called(t, session, "read", object{"parts": object{part: object{}}}); fault == has(role, rights...) || fault && !strings.Contains(got, "This needs the right see") {
				t.Errorf("%s: the part %s answers %s", role, part, got)
			}
		}
		for tool, right := range map[string]string{"raise": "ask", "request": "ask", "change": "change", "move": "change", "answer": "change", "start": "change", "schedule": "change"} {
			got, fault := call(tool)
			may := has(role, right, "change")
			if !fault || strings.Contains(got, "This needs the right "+right) == may || may && !strings.Contains(got, "has not let this client change north") {
				t.Errorf("%s: the tool %s answers %s", role, tool, got)
			}
			args := maps.Clone(changesOf[tool])
			args["factory"], args["key"] = "north", role
			if by, _ := called(t, session, "do", viaDo(tool, args)); by != got {
				t.Errorf("%s: do answers for the act %s %s, and the tool %s", role, tool, by, got)
			}
		}
	}
}

func TestAMemberOfOneFactoryGetsNothingOfAnotherWhateverTheirRight(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	bob := personOf("bob")
	hub := s.StartHub().URL
	bobs := s.StartServer(bob, hub).URL
	c := newClub(t, s)
	c.founded("south")
	west := joined(t, signedIn(t, bobs, hub, s.SignIn(bobs, bob)), "west", ranked)
	west.story("sto_1", "Ode to snow")
	west.send()
	of := map[string]string{"south": c.troubled("south", c.at, c.ann), "west": c.troubled("west", west.at, s.SignIn(bobs, bob), bobs)}

	for role := range ranks {
		b := c.member(nameFor(role), role)
		machine := signedIn(t, c.server, c.hub, b)
		for _, other := range []string{"south", "west"} {
			session, second := connected(t, s, c.server, b), connected(t, s, c.server, b)
			for _, path := range append([]string{"", "issues/" + of[other], "stories?q=" + of[other]}, viewsOf...) {
				c.sameAsNone(b, role, "/f/"+other+"/"+path)
			}
			c.sameAsNone(b, role, "/events?factory="+other)
			invite := url.Values{"do": {"invite"}, "address": {"x@example.com"}, "name": {"x"}, "role": {"admin"}}
			if got, none := c.asks(b, other, invite), c.asks(b, "nowhere", invite); got.Status != http.StatusNotFound || got.Body != none.Body {
				t.Errorf("%s invites to %s, and is answered %d:\n%s", role, other, got.Status, got.Body)
			}
			settings := b.Open(c.server + "/settings")
			clears := func(factory string) *browsertest.Page {
				return b.Post(settings, "/f/"+factory+"/issues/"+of[other]+"/clear", url.Values{"form": {settings.Field("form")}, "level": {"1"}})
			}
			if got, none := clears(other), clears("nowhere"); got.Status != http.StatusNotFound || got.Body != none.Body {
				t.Errorf("%s clears an issue of %s, and is answered %d:\n%s", role, other, got.Status, got.Body)
			}
			for _, calls := range []map[string]map[string]any{callsOf, changesOf} {
				for tool, given := range calls {
					if tool == "factories" {
						continue
					}
					ask := func(factory string) (string, bool) {
						args := map[string]any{"factory": factory}
						if changesOf[tool] != nil && tool != "take_back" {
							args["key"] = "one"
						}
						for name, value := range given {
							if name != "factory" {
								args[name] = value
							}
						}
						asks, by := viaRead(tool, args), "read"
						if changesOf[tool] != nil {
							asks, by = viaDo(tool, args), "do"
						}
						text, fault := called(t, session, tool, args)
						if same, _ := called(t, second, by, asks); same != text {
							t.Errorf("%s: %s answers of %s: %s, and the tool %s: %s", role, by, factory, same, tool, text)
						}
						return text, fault
					}
					got, fault := ask(other)
					if none, _ := ask("nowhere"); !fault || got != none {
						t.Errorf("%s: the tool %s answers of %s: %s, and of what does not exist: %s", role, tool, other, got, none)
					}
				}
			}
			if _, err := machine.Events(t.Context(), other, 0); client.Status(err) != http.StatusNotFound {
				t.Errorf("%s: a machine reads %s: %v", role, other, err)
			}
			if _, err := machine.Hosts(t.Context(), other); client.Status(err) != http.StatusNotFound {
				t.Errorf("%s: a machine reads the machines of %s: %v", role, other, err)
			}
		}
		list, _ := called(t, connected(t, s, c.server, b), "factories", map[string]any{})
		lists := b.Open(c.server+"/f/").Body + opened(t, b, c.server+"/clients", "client").Body + list
		if !strings.Contains(lists, "north") || strings.Contains(lists, "south") || strings.Contains(lists, "west") {
			t.Errorf("%s is listed:\n%s", role, lists)
		}
	}
}

func TestTakingOutAndGivingManageHappenOnlyAfterASecondQuestionWithTheName(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.member("bo", "user")
	const members = "/f/north/members"
	rows := func() string {
		body := c.ann.Open(c.server + members).Body
		return strings.Join(regexp.MustCompile(`href="[^"]*/(?:member|invitation)-[^"]*"[^>]*>[^<]*<|<td class="role"[^>]*>[^<]*<`).FindAllString(body, -1), "")
	}
	for _, act := range []struct {
		asks   string
		values url.Values
		after  string
	}{
		{"Invite cy to manage north?", url.Values{"do": {"invite"}, "address": {personOf("cy").Email}, "name": {"cy"}, "role": {"admin"}}, ">cy<"},
		{"Let bo manage north?", url.Values{"do": {"role"}, "name": {"bo"}, "role": {"manager"}}, `>bo<<td class="role" data-label="role">manager<`},
		{"", url.Values{"do": {"role"}, "name": {"bo"}, "role": {"seer"}}, `>bo<<td class="role" data-label="role">seer<`},
		{"", url.Values{"do": {"invite"}, "address": {personOf("dee").Email}, "name": {"dee"}, "role": {"user"}}, ">dee<"},
		{"Take bo out of north?", url.Values{"do": {"out"}, "name": {"bo"}}, ""},
	} {
		before := rows()
		page := c.asks(c.ann, "north", act.values)
		if act.asks != "" {
			if page.Status != http.StatusOK || !strings.Contains(page.Body, "<h2>"+act.asks+"</h2>") || strings.Contains(page.Body, `id="refresh"`) {
				t.Fatalf("%v is answered %d, and not with %q:\n%s", act.values, page.Status, act.asks, page.Body)
			}
			if now := rows(); now != before {
				t.Errorf("%v changed the members before the answer: %s", act.values, now)
			}
			page = c.ann.Submit(page, members, url.Values{"do": act.values["do"]})
		}
		if page.Status != http.StatusOK && page.Status != http.StatusSeeOther {
			t.Fatalf("%v is answered %d:\n%s", act.values, page.Status, page.Body)
		}
		if now := rows(); now == before || !strings.Contains(now, act.after) || act.after == "" && strings.Contains(now, ">bo<") {
			t.Errorf("after %v the members are %s", act.values, now)
		}
	}
	id := regexp.MustCompile(`/invitation-(\d+)[^"]*"[^>]*>dee<`).FindStringSubmatch(c.ann.Open(c.server + members).Body)
	if id == nil {
		t.Fatal("the invitation of dee is not listed")
	}
	if done := c.asks(c.ann, "north", url.Values{"do": {"withdraw"}, "invitation": {id[1]}}); done.Status != http.StatusSeeOther || strings.Contains(rows(), ">dee<") {
		t.Errorf("the invitation is not taken back at once: %d", done.Status)
	}
}

func TestAClearedIssueIsGoneForThatMemberOnEachDeviceAndStaysForTheOthers(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	bo := c.member("bo", "seer")
	phone := c.SignIn(c.server, cloudtest.Ann)
	naming, err := c.at.Beat(t.Context(), "north", cloud.Beat{Version: "1", Offer: json.RawMessage(`{"items":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	other := signedIn(t, c.server, c.hub, c.ann)
	if _, err := other.Beat(t.Context(), "north", cloud.Beat{Version: "1", Offer: json.RawMessage(`{"items":1,"lacks":{"tool quill":"it is not installed"}}`)}); err != nil {
		t.Fatal(err)
	}
	const home = "/f/north/"
	row := regexp.MustCompile(`(?s)<tr class="row" id="issue-lacks-\d+">.*?</tr>`)
	shows := func(b *browsertest.Browser) string { return row.FindString(b.Open(c.server + home).Body) }
	asked := func() string {
		page := phone.Open(c.server + home + "changes?less=1")
		if page.Status != http.StatusOK {
			t.Fatalf("an asking is answered %d", page.Status)
		}
		return regexp.MustCompile(`"mark":"[^"]+"`).FindString(page.Body)
	}
	stored := func() (n int) {
		t.Helper()
		conn, err := pgx.Connect(t.Context(), c.Owner)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(context.Background())
		if err := conn.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM cloud.events) + (SELECT count(*) FROM cloud.acts)").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	page := c.ann.Open(c.server + home)
	for end := time.Now().Add(time.Minute); !row.MatchString(page.Body) && time.Now().Before(end); page = c.ann.Open(c.server + home) {
		time.Sleep(100 * time.Millisecond)
	}
	key := issued.FindStringSubmatch(page.Body)
	if key == nil {
		t.Fatalf("the prime is %+v, and the issue is not there:\n%s", naming, page.Body)
	}
	page = c.ann.Follow(c.ann.Open(c.server + home + "?open=" + key[1]))
	action := regexp.MustCompile(`action="(/f/north/issues/[^"]+)"`).FindStringSubmatch(page.Body)
	if action == nil || shows(bo) == "" || shows(phone) == "" {
		t.Fatalf("the prime is %+v, and the issue is not there with its button:\n%s", naming, page.Body)
	}
	mark, before := asked(), stored()
	left := c.ann.Follow(c.ann.Submit(page, action[1], nil))
	if left.Status != http.StatusOK || left.URL.Path != home+"now" || row.MatchString(left.Body) {
		t.Errorf("the answer to the clear is %s with %d, and holds %q", left.URL, left.Status, row.FindString(left.Body))
	}
	if got := shows(phone); got != "" {
		t.Errorf("on another device it is there still: %s", got)
	}
	if shows(bo) == "" {
		t.Error("it is gone for another member")
	}
	if !strings.Contains(bo.Follow(bo.Open(c.server+home+"?open="+key[1])).Body, "cleared by ann") {
		t.Error("another member does not see who cleared it")
	}
	if after := stored(); after != before {
		t.Errorf("a clear made %d events and acts", after-before)
	}
	for deadline := time.Now().Add(time.Minute); asked() == mark; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an open page on another device is not told to fetch itself")
		}
	}
}

func TestMembersSaysWhenAPersonOrTheirAIClientWasLastInThisFactory(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.founded("south")
	b := c.member("bo", "admin")
	last := func() string {
		t.Helper()
		body := c.ann.Open(c.server + "/f/north/members").Body
		_, row, found := strings.Cut(body, `id="member-bo"`)
		row, _, _ = strings.Cut(row, "</tr>")
		if !found {
			t.Fatalf("bo is not listed:\n%s", body)
		}
		if at := regexp.MustCompile(`<time data-ago[^>]*>([^<]*)</time>`).FindStringSubmatch(row); at != nil {
			return at[1]
		}
		return regexp.MustCompile(`<td class="updated">([^<]*)<`).FindStringSubmatch(row)[1]
	}
	open := func(path string, header ...string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.server+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(b.Cookie(c.server, "satelle-session"))
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		answer, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		answer.Body.Close()
		if answer.StatusCode != http.StatusOK {
			t.Fatalf("%s answers %d", path, answer.StatusCode)
		}
	}
	const unseen = "not recorded yet"
	if got := last(); got != unseen {
		t.Errorf("bo has opened nothing, and was last here %q", got)
	}
	open("/f/north/")
	aged := func() {
		t.Helper()
		cloudtest.Exec(t, c.Owner, "UPDATE cloud.visits SET at = at - interval '2 hours'")
		if got := last(); !strings.HasPrefix(got, "2h ") {
			t.Fatalf("a visit two hours ago is shown as %q", got)
		}
	}
	renewed := func(by string) {
		t.Helper()
		if got := last(); strings.Contains(got, "h ") || got == unseen {
			t.Errorf("after %s bo was last here %q", by, got)
		}
	}
	aged()
	open("/f/north/", "Satelle-Refresh", "1")
	open("/f/north/changes")
	c.asks(b, "south", url.Values{})
	b.Open(c.server + "/f/")
	if got := last(); !strings.HasPrefix(got, "2h ") {
		t.Errorf("a tab that refreshes itself, or a visit elsewhere, is a visit: %q", got)
	}
	open("/f/north/agents")
	renewed("opening a page")
	session := connected(t, c.Stage, c.server, b)
	aged()
	called(t, session, "overview", map[string]any{"factory": "north"})
	renewed("a call of the AI client")
	c.gives(url.Values{"do": {"out"}, "name": {"bo"}})
	link := c.invites("bo", "admin")
	b, page := c.signsIn("bo", strings.TrimPrefix(link, c.server))
	if done := b.Submit(page, link, nil); done.Status != http.StatusSeeOther {
		t.Fatalf("bo does not join again: %d", done.Status)
	}
	if got := last(); got != unseen {
		t.Errorf("bo was taken out and joined again, and was last here %q", got)
	}
}

func TestAChangeOfAMemberHoldsForTheNextRequest(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	b := c.member("dee", "admin")
	machine := signedIn(t, c.server, c.hub, b)
	if _, err := machine.Join(t.Context(), "north", c.north.kept[0], ""); err != nil {
		t.Fatal(err)
	}
	m := maker{t: t, server: c.server, browser: b, at: machine}
	private, _ := m.key("ci", "north")
	keyed := m.signIn(private)
	_, access, _ := granted(t, c.server, b)
	calls := func(tool, args string) string {
		t.Helper()
		status, _, body := rpc(t, c.server, access, "tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s,%s}`, tool, args, newest), append(modern("tools/call"), "Mcp-Name", tool)...)
		return fmt.Sprint(status, " ", body)
	}
	raise := func(key string) string { return calls("raise", `{"factory":"north","key":"`+key+`","title":"Ode"}`) }
	link := regexp.MustCompile(`http://[^\s"\\]+/clients/change[^\s"\\]*`).FindString(strings.ReplaceAll(raise("first"), `\u0026`, "&"))
	if link == "" {
		t.Fatalf("the client is not told where it is let in: %s", raise("first"))
	}
	if done := b.Submit(b.Open(link), "/clients/change", url.Values{"decision": {"allow"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the client is not let in: %d\n%s", done.Status, done.Body)
	}
	const overview, faulty = `{"factory":"north"}`, `"isError":true`
	holds := func(when string, whole, follows bool) {
		t.Helper()
		for path, want := range map[string]bool{"/f/north/now": whole, "/f/north/changes": whole, "/f/north/members": whole, "/f/north/": follows} {
			if got := b.Open(c.server + path); (got.Status == http.StatusOK) != want {
				t.Errorf("%s the open session is answered %d at %s", when, got.Status, path)
			}
		}
		for name, said := range map[string]string{"whole": calls("overview", overview), "own": calls("stories", overview), "raise": raise(when)} {
			want := follows
			if name == "whole" {
				want = whole
			}
			if good := strings.HasPrefix(said, "200 ") && !strings.Contains(said, faulty); good != want {
				t.Errorf("%s the AI client is answered %s", when, said)
			}
		}
		for name, signIn := range map[string]client.SignIn{"machine": machine, "key": keyed} {
			_, err := signIn.Events(t.Context(), "north", 0)
			if (err == nil) != whole {
				t.Errorf("%s the %s is answered %v", when, name, err)
			}
		}
	}
	holds("as admin", true, true)
	c.gives(url.Values{"do": {"role"}, "name": {"dee"}, "role": {"user"}})
	holds("as user", false, true)
	c.gives(url.Values{"do": {"role"}, "name": {"dee"}, "role": {"admin"}})
	holds("as admin again", true, true)
	c.gives(url.Values{"do": {"out"}, "name": {"dee"}})
	holds("taken out", false, false)
}
