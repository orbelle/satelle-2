package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	slackAt = "/f/north/slack"
	wishes  = "CWISHES"
	named   = "<@" + slacktest.Bot + "> "
)

func newChat(t *testing.T) *club {
	t.Helper()
	s := cloudtest.New(t)
	s.Slack = slacktest.New(t)
	c := newClub(t, s)
	s.Slack.Channel(wishes, true)
	return c
}

func (c *club) connects(b *browsertest.Browser, factory string) *browsertest.Page {
	c.t.Helper()
	page := b.Open(c.server + "/f/" + factory + "/slack")
	link, there := page.Link("Connect a Slack workspace")
	if !there {
		if link, there = page.Link("Connect the workspace again"); !there {
			c.t.Fatalf("the page offers no workspace: %d\n%s", page.Status, page.Body)
		}
	}
	return b.Follow(b.Open(link.String()))
}

func (c *club) asksSlack(b *browsertest.Browser, factory string, values url.Values) *browsertest.Page {
	c.t.Helper()
	page := b.Open(c.server + "/settings")
	values.Set("form", page.Field("form"))
	return b.Follow(b.Post(page, "/f/"+factory+"/slack", values))
}

func (c *club) listens(channel string) *browsertest.Page {
	c.t.Helper()
	return c.asksSlack(c.ann, "north", url.Values{"do": {"listen"}, "channel": {channel}})
}

func (c *club) opens() {
	c.t.Helper()
	c.connects(c.ann, "north")
	if page := c.listens(slacktest.Permalink(wishes, "1.1")); page.Status != http.StatusOK || !strings.Contains(page.Body, "#cwishes") {
		c.t.Fatalf("the factory does not listen: %d\n%s", page.Status, page.Body)
	}
}

func (c *club) joinsSlack(name, role string) (id string) {
	c.t.Helper()
	c.member(name, role)
	id = "U" + strings.ToUpper(name)
	c.Slack.Joins(id, slacktest.Person{Email: " " + strings.ToUpper(personOf(name).Email)})
	return id
}

func (c *club) says(person, thread, text string) (ts string) {
	c.t.Helper()
	return c.Slack.Says(c.server, wishes, person, thread, text)
}

func (c *club) until(what string, done func() bool) {
	c.t.Helper()
	testutil.Until(c.t, 10*time.Millisecond, what, func() bool { c.carriesOut(); return done() }, func() string {
		return fmt.Sprintf("%q\n%s", c.Slack.Posts(wishes, ""), c.Log.String())
	})
}

func (c *club) finds(thread, text string) (post string) {
	c.t.Helper()
	c.until("the thread says "+text, func() bool {
		posts := c.Slack.Posts(wishes, thread)
		i := slices.IndexFunc(posts, func(p string) bool { return strings.Contains(p, text) })
		if i >= 0 {
			post = posts[i]
		}
		return i >= 0
	})
	return post
}

func (c *club) items() (all []*engine.Item) {
	c.north.book.View(func(_ engine.Applied, state engine.State) {
		for _, it := range state.Items {
			if it.Origin.Source == cloud.Slack {
				all = append(all, it)
			}
		}
	})
	return all
}

func (c *club) raised(person, text string) (request, thread string) {
	c.t.Helper()
	thread = c.says(person, "", named+text)
	post := c.finds(thread, "This is the request ")
	request = strings.TrimSuffix(strings.Fields(post)[4], ".")
	if link := slacktest.LinkIn(post); link != c.server+"/f/north/stories/"+request {
		c.t.Errorf("the answer leads to %s", link)
	}
	return request, thread
}

func (c *club) heldBy(request string) (all []engine.Message) {
	c.north.book.View(func(_ engine.Applied, state engine.State) { all = slices.Clone(state.Items[request].Messages) })
	return all
}

func (c *club) writes(request, text string) {
	c.t.Helper()
	var by engine.Actor
	c.north.book.View(func(applied engine.Applied, _ engine.State) { by, _ = applied.Person("ann") })
	if _, err := c.north.book.WriteMessage(request, text, by); err != nil {
		c.t.Fatal(err)
	}
	c.north.send()
}

func times(posts []string, text string) (n int) {
	for _, p := range posts {
		if strings.HasPrefix(p, text+"\n") {
			n++
		}
	}
	return n
}

func TestWhoeverManagesConnectsAWorkspaceAndNamesItsChannels(t *testing.T) {
	t.Parallel()
	without := newClub(t, cloudtest.New(t))
	for path, page := range map[string]*browsertest.Page{
		slackAt:                  without.ann.Open(without.server + slackAt),
		cloud.SlackEventsPath:    without.ann.Open(without.server + cloud.SlackEventsPath),
		cloud.SlackConnectedPath: without.ann.Open(without.server + cloud.SlackConnectedPath),
	} {
		if page.Status != http.StatusNotFound {
			t.Errorf("a server with no app at Slack answers %s with %d", path, page.Status)
		}
	}
	if page := without.ann.Open(without.server + "/f/north/members"); strings.Contains(page.Body, "Slack") {
		t.Error("a server with no app at Slack names it on Members")
	}

	c := newChat(t)
	withoutOldState(t, c.Owner)
	seer, manager := c.member("bo", "seer"), c.member("mo", "manager")
	c.sameAsNone(seer, "seer", slackAt)
	if page := c.asksSlack(seer, "north", url.Values{"do": {"disconnect"}}); page.Status != http.StatusNotFound {
		t.Errorf("who does not manage is answered %d", page.Status)
	}
	if page, there := c.ann.Open(c.server + "/f/north/members").Link("Requests from Slack"); !there || page.Path != slackAt {
		t.Errorf("Members leads to %v", page)
	}
	link, _ := manager.Open(c.server + slackAt).Link("Connect a Slack workspace")
	if scope := link.Query().Get("scope"); scope != strings.Join(slack.Scopes, ",") {
		t.Errorf("Slack is asked for %s", scope)
	}
	if page := c.ann.Follow(c.ann.Open(link.String())); page.Status != http.StatusBadRequest || !strings.Contains(page.Body, "not started in this browser") {
		t.Errorf("a connection that another person started is answered %d\n%s", page.Status, page.Body)
	}
	if page := c.connects(manager, "north"); page.Status != http.StatusOK || !strings.Contains(page.Body, "The workspace "+slacktest.Workspace) {
		t.Fatalf("whoever manages does not connect it: %d\n%s", page.Status, page.Body)
	}
	c.Slack.Channel("COTHER", false)
	for channel, says := range map[string]string{"wishes": "neither the link nor the ID", "COTHER": "The app is not in that channel", "CNONE": "The app is not in that channel"} {
		if page := c.listens(channel); page.Status != http.StatusConflict || !strings.Contains(page.Body, says) {
			t.Errorf("the channel %s is answered %d\n%s", channel, page.Status, page.Body)
		}
	}
	if page := c.listens(wishes); !strings.Contains(page.Body, "#cwishes") {
		t.Errorf("the channel is not listed: %d\n%s", page.Status, page.Body)
	}
	if page := c.ann.Open(c.server + slackAt + "/channel-" + wishes); page.Status != http.StatusOK || !strings.Contains(page.Body, "#cwishes") {
		t.Errorf("the page of the channel answers %d\n%s", page.Status, page.Body)
	}
	c.founded("south")
	c.connects(c.ann, "south")
	if page := c.asksSlack(c.ann, "south", url.Values{"do": {"listen"}, "channel": {wishes}}); page.Status != http.StatusConflict || !strings.Contains(page.Body, "a channel belongs to one factory") {
		t.Errorf("a second factory in the channel is answered %d\n%s", page.Status, page.Body)
	}
	if page := c.asksSlack(c.ann, "north", url.Values{"do": {"leave"}, "channel": {wishes}}); strings.Contains(page.Body, "#cwishes") {
		t.Error("the channel is listed after it was left")
	}
	seen := c.ann.Open(c.server+slackAt).Body + c.ann.Open(c.server+"/f/north/members").Body
	if page := c.asksSlack(manager, "north", url.Values{"do": {"disconnect"}}); !strings.Contains(page.Body, "Connect a Slack workspace") {
		t.Errorf("after it is disconnected the page says %d\n%s", page.Status, page.Body)
	}
	c.carriesOut()
	var changes []string
	for _, e := range c.north.kept {
		if e.Operation == cloud.OpSlack {
			changes = append(changes, e.Actor+" "+e.Evidence)
		}
		seen += e.Evidence
	}
	for i, want := range [][]string{{"mo", "connected", "Acme"}, {"ann", "listens", "cwishes"}, {"ann", "leaves", "cwishes"}, {"mo", "disconnected", "Acme"}} {
		if len(changes) != 4 || slices.ContainsFunc(want, func(word string) bool { return !strings.Contains(changes[i], word) }) {
			t.Fatalf("the ledger holds the changes %q", changes)
		}
	}
	for _, key := range c.Slack.Keys() {
		if strings.Contains(seen+c.Log.String(), key) {
			t.Errorf("the key %s is on a page, in the ledger or in the log", key)
		}
	}
}

func TestAMentionRaisesARequestAndItsThreadBelongsToIt(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	bo := c.joinsSlack("bo", "user")
	c.says(bo, "", "nobody is named here")
	request, thread := c.raised(bo, "I want a bell\nfor the &lt;door&gt;")
	all := c.items()
	if len(all) != 1 {
		t.Fatalf("%d requests were raised", len(all))
	}
	if it := all[0]; it.ID != request || it.Title != "I want a bell" || it.Text != "I want a bell\nfor the <door>" || it.Origin != (engine.Origin{Source: "slack", Name: "bo", Link: slacktest.Permalink(wishes, thread)}) || !it.RaisedBy("bo") {
		t.Errorf("the request is %+v", it)
	}
	c.writes(request, "Which door? <!channel>")
	post := c.finds(thread, "Which door?")
	if strings.Contains(post, "<!") || slacktest.LinkIn(post) != c.server+"/f/north/stories/"+request {
		t.Errorf("the answer is posted as %q", post)
	}
	c.until("the answer is recorded as sent", func() bool {
		m := c.heldBy(request)
		return len(m) == 1 && m[0].State == engine.MessageSent && strings.HasPrefix(m[0].WayID, wishes+":")
	})
	ts := c.says(bo, thread, "The one in the hall")
	c.until("what was written in the thread is a message", func() bool { return len(c.heldBy(request)) == 2 })
	if m := c.heldBy(request)[1]; m.Direction != engine.MessageIn || m.From != "bo" || m.Way != "slack" || m.WayID != wishes+":"+ts || m.Text != "The one in the hall" {
		t.Errorf("the message is %+v", m)
	}
	if posts := c.Slack.Posts(wishes, ""); len(posts) != 2 {
		t.Errorf("the channel holds %q", posts)
	}
	if page := c.ann.Follow(c.ann.Open(c.server + "/f/north/inbox?open=" + request)); !strings.Contains(page.Body, slacktest.Permalink(wishes, thread)) {
		t.Errorf("the inbox does not lead to the message in Slack:\n%s", page.Body)
	}
}

func TestASlackPersonHasTheRightsOfTheMemberWithTheirConfirmedAddress(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	bo, only, sees, asker, admin := c.joinsSlack("bo", "user"), c.joinsSlack("fay", "follower"), c.joinsSlack("sue", "seer"), c.joinsSlack("al", "asker"), c.joinsSlack("ada", "admin")
	for person, name := range map[string]string{only: "fay", sees: "sue"} {
		thread := c.says(person, "", named+"I want a lamp")
		if post := c.finds(thread, "needs the right ask"); !strings.Contains(post, name+" does not have it") || slacktest.LinkIn(post) != c.server+"/f/north/" {
			t.Errorf("%s is answered %q", name, post)
		}
	}
	request, thread := c.raised(bo, "I want a bell")
	c.says(sees, thread, "me too")
	c.finds(thread, "needs the right ask in the factory north, and sue does not have it")
	c.says(asker, thread, "me too")
	c.finds(thread, "needs the right see in the factory north, and al does not have it")
	c.says(admin, thread, "a loud one")
	c.until("whoever sees the request writes to it", func() bool { return len(c.heldBy(request)) == 1 })
	if m := c.heldBy(request)[0]; m.From != "ada" {
		t.Errorf("the message is from %s", m.From)
	}
	c.gives(url.Values{"do": {"role"}, "name": {"bo"}, "role": {"follower"}})
	c.says(bo, thread, "and red")
	c.finds(thread, "and bo does not have it")
	c.gives(url.Values{"do": {"register"}, "address": {"pager@example.com"}, "name": {"pager"}, "role": {"user"}})
	c.gives(url.Values{"do": {"out"}, "name": {"pager"}, "sure": {"yes"}})
	if page := c.asks(c.ann, "north", url.Values{"do": {"service"}, "name": {"pager"}, "role": {"user"}}); page.Status != http.StatusOK {
		t.Fatalf("a service with a key is answered %d\n%s", page.Status, page.Body)
	}
	c.Slack.Joins("UPAGER", slacktest.Person{Email: "pager@example.com"})
	c.finds(c.says("UPAGER", "", named+"I want a siren"), "No member of the factory north has the confirmed address")
	if held := c.heldBy(request); len(c.items()) != 1 || len(held) != 1 {
		t.Errorf("there are %d requests, and this one holds %+v", len(c.items()), held)
	}
}

func TestAPersonWithoutAMemberIsToldOnceHowToBeLetIn(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	c.member("bo", "user")
	people := map[string]slacktest.Person{
		"UNOBODY":  {Email: personOf("zed").Email},
		"UGUESS":   {Email: personOf("bo").Email, Unconfirmed: true},
		"UGUEST":   {Email: personOf("bo").Email, Team: "T0OTHER"},
		"UROBOT":   {Email: personOf("bo").Email, Bot: true},
		"UDELETED": {Email: personOf("bo").Email, Deleted: true},
		"UHIDDEN":  {},
	}
	for id, p := range people {
		c.Slack.Joins(id, p)
	}
	people["UUNKNOWN"] = slacktest.Person{}
	for id := range people {
		first := c.says(id, "", named+"I want a bell")
		if post := c.finds(first, "invite you with that address"); strings.Contains(post, "@example.com") {
			t.Errorf("%s is shown an address: %q", id, post)
		}
		c.says(id, "", named+"I want a bell")
		c.says(id, first, "hello?")
	}
	c.member("zed", "user")
	c.raised("UNOBODY", "I want a lamp")
	if posts := c.Slack.Posts(wishes, ""); len(posts) != len(people)+1 || len(c.items()) != 1 {
		t.Errorf("%d requests were raised, and the channel holds %q", len(c.items()), posts)
	}
}

func TestWhoeverRaisedTheRequestTalksInItsThreadAndActsStayOnThePage(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	set := *c.north.set()
	set.Requests = &engine.Requests{Workflow: "essay", Talk: &engine.Talk{Agent: "scribe", Skill: "advise", Turns: 2, Talks: 1}}
	c.north.applies(&set)
	bo, ada := c.joinsSlack("bo", "user"), c.joinsSlack("ada", "admin")
	request, thread := c.raised(bo, "I want a bell")
	talk := func() (said engine.Talked) {
		c.north.book.View(func(_ engine.Applied, state engine.State) { said = state.Items[request].Talk })
		return said
	}
	machine := engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle}
	word := func(text string) (turn uint64) {
		t.Helper()
		c.says(bo, thread, named+text)
		c.until("the agent has the word "+text, func() bool { return talk().Open != 0 })
		turn, err := c.north.book.TalkBegin(request, talk().Open, "ses-1", "scribe", machine)
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	if err := c.north.book.TalkAnswer(request, word("how loud can it be?"), "As loud as you want.", []engine.NewStory{{Created: engine.Created{Title: "A loud bell", Text: "It rings."}}}, machine); err != nil {
		t.Fatal(err)
	}
	c.north.send()
	page := c.server + "/f/north/stories/" + request
	if post := c.finds(thread, "As loud as you want."); !strings.Contains(post, "• A loud bell") || !strings.Contains(post, "raised on the page") || slacktest.LinkIn(post) != page {
		t.Errorf("the agent's answer is posted as %q", post)
	}
	if err := c.north.book.TalkFail(request, word("and red?"), "it broke", machine); err != nil {
		t.Fatal(err)
	}
	c.north.send()
	c.finds(thread, "The agent could not answer: it broke")
	c.says(bo, thread, named+"once more")
	if post := c.finds(thread, "The agent did not get this: "); !strings.Contains(post, "2 words") {
		t.Errorf("a word above the limit is answered %q", post)
	}
	c.says(ada, thread, named+"raise the draft and close it")
	if post := c.finds(thread, "In Slack only bo, who raised it, talks with its agent"); slacktest.LinkIn(post) != page {
		t.Errorf("whoever may change the request is answered %q", post)
	}
	c.until("all words are messages too", func() bool { return len(c.heldBy(request)) == 4 })
	for _, e := range c.north.kept {
		if e.Subject == request && e.Operation == engine.OpMoved {
			t.Errorf("words in Slack did %s", e.Operation)
		}
	}
	if len(talk().Lines) != 4 || len(c.items()) != 1 {
		t.Errorf("the talk holds %+v, and there are %d requests", talk().Lines, len(c.items()))
	}
}

func TestAMessageThatSlackSendsAgainIsTakenOnce(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	bo := c.joinsSlack("bo", "user")
	now := time.Now()
	stamp := func(at time.Time) string { return strconv.FormatInt(at.Unix(), 10) }
	body := slacktest.Event(wishes, bo, "", "1.000001", named+"I want a bell")
	other := slacktest.Event(wishes, bo, "", "1.000002", named+"I want a bell")
	for what, one := range map[string]struct{ stamp, signature string }{
		"not signed":            {stamp(now), ""},
		"signed by another":     {stamp(now), slack.Sign("another", stamp(now), []byte(body))},
		"signed for other text": {stamp(now), slack.Sign(slacktest.SigningSecret, stamp(now), []byte(other))},
		"signed an hour ago":    {stamp(now.Add(-time.Hour)), slack.Sign(slacktest.SigningSecret, stamp(now.Add(-time.Hour)), []byte(body))},
	} {
		if status, _ := c.Slack.Delivers(c.server, body, one.stamp, one.signature); status != http.StatusUnauthorized {
			t.Errorf("what is %s is answered %d", what, status)
		}
	}
	challenge := `{"type":"url_verification","challenge":"a-word"}`
	if status, answer := c.Slack.Delivers(c.server, challenge, stamp(now), slack.Sign(slacktest.SigningSecret, stamp(now), []byte(challenge))); status != http.StatusOK || answer != "a-word" {
		t.Errorf("the first question of Slack is answered %d %q", status, answer)
	}
	c.Slack.Sends(c.server, slacktest.Event("CELSE", bo, "", "1.000003", named+"I want a bell"))
	c.Slack.Sends(c.server, body)
	c.Slack.Sends(c.server, body)
	c.finds("1.000001", "This is the request ")
	request := c.items()[0].ID
	c.Slack.Sends(c.server, body)
	word := slacktest.Event(wishes, bo, "1.000001", "2.000001", "a loud one")
	c.Slack.Sends(c.server, word)
	c.until("the word is a message", func() bool { return len(c.heldBy(request)) == 1 })
	c.Slack.Sends(c.server, word)
	c.raised(bo, "the last one")
	if len(c.items()) != 2 || len(c.heldBy(request)) != 1 || len(c.Slack.Posts(wishes, "")) != 2 {
		t.Errorf("there are %d requests, the first holds %+v, and the channel %q", len(c.items()), c.heldBy(request), c.Slack.Posts(wishes, ""))
	}
}

func TestAnswersWaitWhileSlackIsAwayAndArriveOnce(t *testing.T) {
	t.Parallel()
	c := newChat(t)
	c.opens()
	bo := c.joinsSlack("bo", "user")
	request, thread := c.raised(bo, "I want a bell")
	var sent []string
	writes := func(text string) {
		t.Helper()
		sent = append(sent, text)
		c.writes(request, text)
	}
	arrives := func() {
		t.Helper()
		c.finds(thread, sent[len(sent)-1])
	}
	shows := func(text string) {
		t.Helper()
		c.until("the page says "+text, func() bool { return strings.Contains(c.ann.Open(c.server+slackAt).Body, text) })
	}
	for _, how := range []string{slacktest.Away, slacktest.Limited, "internal_error"} {
		c.Slack.Fails(how)
		writes("while it is " + how)
		shows("1 waiting to be posted")
		shows("since <time")
		if times(c.Slack.Posts(wishes, thread), sent[len(sent)-1]) != 0 {
			t.Errorf("it is posted while Slack is %s", how)
		}
		c.Slack.Fails("")
		arrives()
	}
	c.Slack.Fails(slacktest.Cut)
	writes("its answer is lost")
	arrives()
	writes("after the lost one")
	arrives()

	c.Slack.Fails(slacktest.Away)
	writes("before the server stops")
	shows("1 waiting to be posted")
	c.Carriers[0].Close()
	c.StartServer(cloudtest.Ann, c.hub)
	c.StartServer(cloudtest.Ann, c.hub)
	c.Slack.Fails("")
	arrives()
	for n := range 5 {
		writes(fmt.Sprintf("with two copies %d", n))
	}
	arrives()

	c.Slack.Revoke()
	writes("after the key was revoked")
	shows("until the workspace is connected again")
	c.connects(c.ann, "north")
	arrives()
	c.until("all are recorded as sent", func() bool {
		return !slices.ContainsFunc(c.heldBy(request), func(m engine.Message) bool { return m.State != engine.MessageSent })
	})
	posts := c.Slack.Posts(wishes, thread)
	if len(posts) != len(sent)+1 {
		t.Errorf("the thread holds %d posts, and not %d: %q", len(posts), len(sent)+1, posts)
	}
	for i, text := range sent {
		if times(posts, text) != 1 || !strings.HasPrefix(posts[min(i+1, len(posts)-1)], text) {
			t.Errorf("%q is in the thread %d times, or not in its order", text, times(posts, text))
		}
	}
}
