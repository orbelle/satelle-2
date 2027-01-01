package web_test

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	fileField = `<input type="file"`
	atReply   = "/f/north/needs?open=sto_1"
)

var (
	question = engine.Call{Kind: engine.CallDo, Title: "Show the door", Reason: "Only a person sees it.", Steps: []string{"Look"}}
	theTell  = regexp.MustCompile(`<form class="reply message" method="post" enctype="multipart/form-data" action="(/f/north/acts/act_[0-9a-f]+)"`)
	theReply = regexp.MustCompile(`<form class="reply" method="post"[^>]* action="(/f/north/acts/act_[0-9a-f]+)"`)
)

func (f *factory) asksFor(id string) {
	f.t.Helper()
	if _, err := f.book.Ask(id, question, engine.Client("an AI client", "ann")); err != nil {
		f.t.Fatal(err)
	}
	f.send()
}

func (f *factory) keepsFiles(s *cloudtest.Stage, server string) {
	f.t.Helper()
	at := f.at
	at.Hub = server
	if n, err := at.Beat(f.t.Context(), f.name, cloud.Beat{AnswerAttachments: true}); err != nil || !n.Prime {
		f.t.Fatalf("the machine is not prime: %+v %v", n, err)
	}
	cloudtest.Exec(f.t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() + interval '1 day'")
}

func newFiles(t *testing.T) *counter {
	t.Helper()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	return takesFiles(t, s, s.StartServer(cloudtest.Ann, "").URL, "")
}

func newFilesAtHub(t *testing.T) *counter {
	t.Helper()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	hub := s.StartHub().URL
	return takesFiles(t, s, s.StartServer(cloudtest.Ann, hub).URL, hub)
}

func takesFiles(t *testing.T, s *cloudtest.Stage, server, hub string) *counter {
	t.Helper()
	hub = cmp.Or(hub, server)
	c := counterAt(t, s, server, hub)
	c.factory.asksFor("sto_1")
	c.factory.keepsFiles(s, hub)
	return c
}

func (c *counter) reply() (page *browsertest.Page, action string) {
	c.t.Helper()
	page = c.browser.Follow(c.browser.Open(c.server + atReply))
	m := theReply.FindStringSubmatch(page.Body)
	if m == nil || !strings.Contains(page.Body, fileField) {
		c.t.Fatalf("the action offers no files:\n%s", page.Body)
	}
	return page, m[1]
}

func messageOf(t *testing.T, b *browsertest.Browser, server string) (page *browsertest.Page, action string) {
	t.Helper()
	page = b.Open(server + "/f/north/stories/sto_1")
	m := theTell.FindStringSubmatch(page.Body)
	if m == nil || !strings.Contains(page.Body, fileField) {
		t.Fatalf("the message offers no files:\n%s", page.Body)
	}
	return page, m[1]
}

var isDone = url.Values{"reason": {"it hangs askew"}, "answer": {engine.ReplyDone}}

func (c *counter) uploads(page *browsertest.Page, action string, files ...browsertest.File) *browsertest.Page {
	c.t.Helper()
	return c.browser.Upload(page, action, pages.FilesField, isDone, files...)
}

func (c *counter) sentNothing(what string, got *browsertest.Page, status int, says string) {
	c.t.Helper()
	if got.Status != status || !strings.Contains(got.Body, says) || c.stored() != 0 {
		c.t.Errorf("%s is answered %d, and %d acts are stored:\n%s", what, got.Status, c.stored(), got.Body)
	}
}

func file(name, kind, content string) browsertest.File {
	return browsertest.File{Name: name, Type: kind, Content: strings.NewReader(content)}
}

func drawing(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func long(name string, size int64) browsertest.File {
	return browsertest.File{Name: name, Type: "application/zip", Content: io.LimitReader(zeros{}, size)}
}

func TestAnAnswerAndItsFilesAreTakenTogetherOrNotAtAll(t *testing.T) {
	t.Parallel()
	c := newFiles(t)
	page, action := c.reply()
	story, tell := messageOf(t, c.browser, c.server)
	picture := drawing(t)
	send := func() *browsertest.Page {
		return c.uploads(page, action, file("door.png", "image/png", picture), file("notes.txt", "text/plain", "askew"), file("notes.txt", "text/plain", "again"))
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.hosts SET attachments = false")
	c.sentNothing("an answer with files while no machine takes them", send(), http.StatusConflict, "No machine that takes files leads this factory now")
	c.sentNothing("a message with a file while no machine takes them", c.browser.Upload(story, tell, pages.FilesField, url.Values{"reason": {"see it"}}, file("door.png", "image/png", picture)), http.StatusConflict, "No machine that takes files leads this factory now")
	if held := c.Store.Held(); len(held) != 0 {
		t.Errorf("%d files of an answer or a message that was refused are kept", len(held))
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.hosts SET attachments = true")
	c.Store.Fail(func(method string, held int) bool { return method == http.MethodPut && held == 1 })
	c.sentNothing("an answer whose second file is not kept", send(), http.StatusBadGateway, "The place that keeps the files does not answer")
	c.Store.Fail(nil)
	stranger := c.SignIn(c.server, cloudtest.Ann)
	theirs := stranger.Follow(stranger.Open(c.server + atReply))
	wrong := *page
	wrong.Body = strings.ReplaceAll(page.Body, page.Field("form"), theirs.Field("form"))
	c.sentNothing("a form of another session", c.uploads(&wrong, action, file("door.png", "image/png", picture)), http.StatusForbidden, "did not come from a page of this server")

	if sent := send(); sent.Status != http.StatusSeeOther || c.stored() != 1 {
		t.Fatalf("the answer is met with %d, and %d acts are stored:\n%s", sent.Status, c.stored(), sent.Body)
	}
	shown := c.browser.Open(c.server + action)
	for i, want := range []struct{ name, content string }{{"door.png", picture}, {"notes.txt", "askew"}, {"notes (2).txt", "again"}} {
		got := c.browser.Open(fmt.Sprintf("%s%s/%s/%d", c.server, action, pages.AtFiles, i+1))
		if got.Status != http.StatusOK || got.Body != want.content || !strings.Contains(got.Header.Get("Content-Disposition"), want.name) || !strings.Contains(shown.Body, want.name) {
			t.Errorf("%s comes back as %d %v with %d bytes", want.name, got.Status, got.Header, len(got.Body))
		}
	}
}

func TestTooManyOrTooLargeFilesAreRefusedWithTheLimit(t *testing.T) {
	t.Parallel()
	c := newFiles(t)
	page, action := c.reply()
	var many []browsertest.File
	add := func(n int) {
		many = nil
		for i := range n {
			many = append(many, file(fmt.Sprintf("%d.txt", i), "text/plain", "x"))
		}
	}
	add(cloud.AttachmentsMost + 1)
	c.sentNothing("one file too many", c.uploads(page, action, many...), http.StatusRequestEntityTooLarge, "At most 10 files")
	c.sentNothing("a file that is too large", c.uploads(page, action, long("large.zip", cloud.AttachmentMost+1)), http.StatusRequestEntityTooLarge, "is larger than 10 MiB")
	if held := c.Store.Held(); len(held) != 0 {
		t.Errorf("%d files that were refused are kept", len(held))
	}
	add(cloud.AttachmentsMost - 1)
	if sent := c.uploads(page, action, append(many, long("whole.zip", cloud.AttachmentMost))...); sent.Status != http.StatusSeeOther || c.stored() != 1 {
		t.Errorf("as many and as large as may be is answered %d, and %d acts are stored:\n%s", sent.Status, c.stored(), sent.Body)
	}
}

type stalled struct {
	read chan<- struct{}
	over <-chan struct{}
}

func (s stalled) Read([]byte) (int, error) {
	s.read <- struct{}{}
	<-s.over
	return 0, io.EOF
}

func TestSlowUploadsLeaveThePagesTheirTurn(t *testing.T) {
	t.Parallel()
	const uploadsAtOnce, pagesAtOnce = 4, 8
	c := newFiles(t)
	page, action := c.reply()
	if sent := c.uploads(page, action, file("door.png", "image/png", drawing(t))); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	over, reading, uploading := make(chan struct{}), make(chan struct{}, pagesAtOnce), make(chan struct{}, uploadsAtOnce)
	c.Store.Fail(func(string, int) bool {
		select {
		case reading <- struct{}{}:
		default:
		}
		<-over
		return true
	})
	var all sync.WaitGroup
	end := sync.OnceFunc(func() {
		close(over)
		all.Wait()
	})
	defer end()
	for range pagesAtOnce {
		all.Go(func() { c.browser.Open(c.server + action + "/" + pages.AtFiles + "/1") })
	}
	for range uploadsAtOnce {
		slow := io.MultiReader(io.LimitReader(zeros{}, cloud.AttachmentMost), stalled{uploading, over})
		all.Go(func() {
			c.uploads(page, action, browsertest.File{Name: "slow.bin", Type: "application/zip", Content: slow})
		})
	}
	<-reading
	for range uploadsAtOnce {
		<-uploading
	}
	if one := c.uploads(page, action); one.Status != http.StatusServiceUnavailable || one.Header.Get("Retry-After") == "" || !strings.Contains(one.Body, "The server is busy") {
		t.Errorf("one upload too many is answered %d %v:\n%s", one.Status, one.Header, one.Body)
	}
	for range pagesAtOnce {
		if got := c.browser.Open(c.server + "/f/north/stories/sto_1"); got.Status != http.StatusOK {
			t.Errorf("while files are slow a page is answered %d", got.Status)
		}
	}
	end()
}

func TestAFileCannotRunAScriptInThePageOfTheServer(t *testing.T) {
	t.Parallel()
	c := newFiles(t)
	page, action := c.reply()
	const script = "<!doctype html><script>alert(document.cookie)</script>"
	drawn := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	sent := c.uploads(page, action, file("page.html", "text/html", script), file("drawn.svg", "image/svg+xml", drawn), file("said.png", "image/png", script), file(`a"><script>.png`, "text/html", drawing(t)))
	if sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	if shown := c.browser.Open(c.server + action); strings.Contains(shown.Body, `a"><script>`) || strings.Count(shown.Body, "<img ") != 1 {
		t.Errorf("the page shows the names or the files as they came:\n%s", shown.Body)
	}
	for i, want := range []struct{ how, kind string }{{"attachment", "application/octet-stream"}, {"attachment", "application/octet-stream"}, {"attachment", "application/octet-stream"}, {"inline", "image/png"}} {
		got := c.browser.Open(fmt.Sprintf("%s%s/%s/%d", c.server, action, pages.AtFiles, i+1)).Header
		how, _, _ := strings.Cut(got.Get("Content-Disposition"), ";")
		if how != want.how || got.Get("Content-Type") != want.kind || got.Get("X-Content-Type-Options") != "nosniff" ||
			!slices.Equal(got.Values("Content-Security-Policy"), []string{"default-src 'none'; sandbox"}) || got.Get("Cache-Control") != "private, no-store" {
			t.Errorf("file %d is given with %v", i+1, got)
		}
	}
}

func TestWhoeverMayNotSeeTheStoryGetsAPageThatDoesNotExist(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	c := newClub(t, s)
	c.north.asksFor("sto_1")
	c.north.keepsFiles(s, c.server)
	south := c.founded("south")
	south.asksFor("sto_1")
	page := c.ann.Follow(c.ann.Open(c.server + atReply))
	m := theReply.FindStringSubmatch(page.Body)
	if m == nil {
		t.Fatalf("the action has no form:\n%s", page.Body)
	}
	if sent := c.ann.Upload(page, m[1], pages.FilesField, isDone, file("door.png", "image/png", drawing(t))); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	story, tell := messageOf(t, c.ann, c.server)
	picture := drawing(t)
	if sent := c.ann.Upload(story, tell, pages.FilesField, url.Values{"reason": {"see it"}}, file("door.png", "image/png", picture)); sent.Status != http.StatusSeeOther {
		t.Fatalf("the message is met with %d:\n%s", sent.Status, sent.Body)
	}
	at, told := m[1]+"/"+pages.AtFiles+"/1", tell+"/"+pages.AtFiles+"/1"
	none := func(who string, b *browsertest.Browser, path string) {
		t.Helper()
		got, nothing := b.Open(c.server+path), b.Open(c.server+"/nothing")
		if got.Status != http.StatusNotFound || got.Status != nothing.Status || got.Body != nothing.Body {
			t.Errorf("%s gets %d at %s, and %d for what does not exist", who, got.Status, path, nothing.Status)
		}
	}
	members := map[string]*browsertest.Browser{}
	for role := range ranks {
		members[role] = c.member(nameFor(role), role)
	}
	guarded := func(when, at string) {
		t.Helper()
		for role, b := range members {
			if !has(role, "see") {
				none(role+" "+when, b, at)
				continue
			}
			if got := b.Open(c.server + at); got.Status != http.StatusOK || got.Body != picture {
				t.Errorf("%s may see the story, and %s gets %d", role, when, got.Status)
			}
		}
		none("whoever is not signed in "+when, browsertest.New(t, nil), at)
		none("ann in another factory "+when, c.ann, strings.Replace(at, "north", "south", 1))
	}
	guarded("with an answer", at)
	guarded("with a message that waits", told)
	sum := sha256.Sum256([]byte(picture))
	by := patron
	by.Place, by.Act, by.Roles = cloud.Web, path.Base(tell), []string{"patron", engine.Orchestrator}
	n, err := c.north.book.TellWith("sto_1", "see it", []ledger.Attachment{{Name: "door.png", Type: "image/png", Size: int64(len(picture)), SHA256: hex.EncodeToString(sum[:])}}, by)
	c.north.must(err)
	by.Act = ""
	c.north.must(c.north.book.AnswerWish(n, "It is seen", by))
	c.north.send()
	if shown := c.ann.Open(c.server + "/f/north/stories/sto_1"); !strings.Contains(shown.Body, "It is seen") || !strings.Contains(shown.Body, `src="`+told+`"`) {
		t.Errorf("the answered message does not show its picture:\n%s", shown.Body)
	}
	guarded("with a message that was answered", told)
	none("ann with a number that is not there", c.ann, path.Dir(at)+"/2")
	none("ann with no number", c.ann, path.Dir(at)+"/x")
	none("ann with another act", c.ann, "/f/north/acts/act_"+strings.Repeat("0", 32)+"/"+pages.AtFiles+"/1")
	if now := c.ann.Open(c.server + m[1]); strings.Contains(now.Body, s.Store.Endpoint) || strings.Contains(now.Body, s.Store.Bucket) {
		t.Errorf("the page names the store:\n%s", now.Body)
	}
}

func TestWhoeverSeesOnlyTheirOwnRequestsGetsTheFilesOfThoseAndNoOthers(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	c := newClub(t, s)
	withoutOldState(t, c.Owner)
	cy, bo := c.member("cy", "user"), c.member("bo", "user")
	c.carriesOut()
	c.north.keepsFiles(s, c.hub)
	lamp := drawing(t)
	form, settings := "/f/north/acts/act_"+strings.Repeat("1", 32), cy.Open(c.server+"/settings")
	settings.Body = `<form method="post" action="` + form + `"><input type="hidden" name="form" value="` + settings.Field("form") + `"></form>`
	posted := url.Values{"what": {cloud.ActRequest}, "seed": {"one"}, "text": {"The lamp flickers"}}
	if sent := cy.Upload(settings, form, pages.FilesField, posted, file("lamp.png", "image/png", lamp)); sent.Status != http.StatusForbidden || len(c.Store.Held()) != 0 {
		t.Errorf("a request that is posted with a file is answered %d, and the store holds %d:\n%s", sent.Status, len(c.Store.Held()), sent.Body)
	}
	page, tell := messageOf(t, c.ann, c.server)
	if sent := c.ann.Upload(page, tell, pages.FilesField, url.Values{"reason": {"The lamp flickers"}}, file("lamp.png", "image/png", lamp)); sent.Status != http.StatusSeeOther {
		t.Fatalf("the message is met with %d:\n%s", sent.Status, sent.Body)
	}
	held := slices.Collect(maps.Keys(c.Store.Held()))
	if len(held) != 1 {
		t.Fatalf("the store keeps %v", held)
	}
	with := []ledger.Attachment{{Name: "lamp.png", Type: "image/png", Size: int64(len(lamp)), SHA256: path.Base(held[0])}}
	if got, err := c.at.Attachment(t.Context(), "north", with[0]); err != nil || string(got) != lamp {
		t.Errorf("a machine at the hub reads %d bytes of the file: %v", len(got), err)
	}
	act := func(n int) string { return fmt.Sprintf("act_%032x", n) }
	by := func(name, id string) engine.Actor {
		return engine.Actor{Name: name, Kind: ledger.KindPerson, Place: cloud.Web, Act: id}
	}
	requests := func(id, name, act string) {
		t.Helper()
		_, _, err := c.north.book.Request(id, engine.Created{Title: "A lamp", Text: "The lamp flickers", Attachments: with}, by(name, act))
		c.north.must(err)
	}
	cloudtest.Exec(t, c.Owner, fmt.Sprintf(`INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, '%s', account, 'cy', 'sto_cy', '{"what":"request","story":{"text":"The lamp flickers"}}' FROM cloud.factories`, act(4)))
	requests("sto_cy", "cy", act(4))
	requests("sto_ann", "ann", act(1))
	_, err := c.north.book.TellWith("sto_cy", "See here", with, by("ann", act(2)))
	c.north.must(err)
	action, err := c.north.book.Ask("sto_cy", question, engine.Client("an AI client", "ann"))
	c.north.must(err)
	c.north.must(c.north.book.ReplyWith(action, engine.ReplyDone, "", with, by("ann", act(3))))
	c.north.send()
	cloudtest.Exec(t, c.Owner, `INSERT INTO cloud.acts (factory, id, account, principal, subject, act, event) SELECT f.id, e.event::json->>'Session', f.account, 'ann', e.event::json->>'Subject', '{"what":"tell"}', e.sequence
		FROM cloud.events e JOIN cloud.factories f ON f.id = e.factory WHERE f.name = 'north' AND e.event::json->>'Session' LIKE 'act_%' ON CONFLICT (factory, id) DO UPDATE SET event = excluded.event`)

	gets := func(who string, b *browsertest.Browser, at string, want bool) {
		t.Helper()
		got, nothing := b.Open(c.server+at), b.Open(c.server+"/nothing")
		if want && (got.Status != http.StatusOK || got.Body != lamp) || !want && (got.Status != http.StatusNotFound || got.Body != nothing.Body) {
			t.Errorf("%s gets %d with %d bytes at %s", who, got.Status, len(got.Body), at)
		}
	}
	at := func(act string) string { return "/f/north/acts/" + act + "/" + pages.AtFiles + "/1" }
	first := at(act(4))
	if story := cy.Open(c.server + "/f/north/stories/sto_cy"); !strings.Contains(story.Body, `<img src="`+first+`"`) {
		t.Errorf("the request of cy does not show the picture:\n%s", story.Body)
	}
	if sent := cy.Open(c.server + "/f/north/acts/" + act(4)); sent.Status != http.StatusOK || !strings.Contains(sent.Body, "The lamp flickers") {
		t.Errorf("cy reads what they sent with %d:\n%s", sent.Status, sent.Body)
	}
	gets("cy", cy, first, true)
	gets("bo, who did not ask,", bo, first, false)
	gets("ann, who sees the factory,", c.ann, first, true)
	gets("cy with a number that is not there", cy, path.Dir(first)+"/2", false)
	for what, n := range map[string]int{"the request of ann": 1, "a message": 2, "an answer": 3} {
		gets("cy, at the file of "+what+",", cy, at(act(n)), false)
		gets("ann, at the file of "+what+",", c.ann, at(act(n)), true)
	}

	presses := func(b *browsertest.Browser, at string) *browsertest.Page {
		settings := b.Open(c.server + "/settings")
		return b.Post(settings, at+"/away", url.Values{"form": {settings.Field("form")}})
	}
	if got := presses(bo, first); got.Status != http.StatusNotFound {
		t.Errorf("bo, who did not ask, takes the picture of cy away and is answered %d", got.Status)
	}
	for what, n := range map[string]int{"the request of ann": 1, "a message": 2, "an answer": 3} {
		if got := presses(cy, at(act(n))); got.Status != http.StatusNotFound {
			t.Errorf("cy takes away the file of %s and is answered %d", what, got.Status)
		}
	}
	gets("cy, before it was taken away,", cy, first, true)
	story := cy.Follow(cy.Submit(cy.Open(c.server+"/f/north/stories/sto_cy"), first+"/away", nil))
	if story.Status != http.StatusOK || !strings.Contains(story.Body, "The lamp flickers") || !strings.Contains(story.Body, "taken away by cy at ") {
		t.Errorf("after cy took it away the request is answered %d:\n%s", story.Status, story.Body)
	}
	gets("cy, who took it away,", cy, first, false)
	gets("ann, after cy took it away,", c.ann, first, false)
}

func TestOnlyAMachineOfTheFactoryReadsItsContent(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(*testing.T) *counter{"at the server": newFiles, "at the hub": newFilesAtHub} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := start(t)
			page, action := c.reply()
			if sent := c.uploads(page, action, file("notes.txt", "text/plain", "askew"), file("gone.txt", "text/plain", "taken")); sent.Status != http.StatusSeeOther {
				t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
			}
			story, tell := messageOf(t, c.browser, c.server)
			if sent := c.browser.Upload(story, tell, pages.FilesField, url.Values{"reason": {"see it"}}, file("told.txt", "text/plain", "told")); sent.Status != http.StatusSeeOther {
				t.Fatalf("the message is met with %d:\n%s", sent.Status, sent.Body)
			}
			kept := map[string]ledger.Attachment{}
			for key, content := range c.Store.Held() {
				kept[string(content)] = ledger.Attachment{Size: int64(len(content)), SHA256: path.Base(key)}
			}
			for _, content := range []string{"askew", "told", "taken"} {
				if got, err := c.factory.at.Attachment(t.Context(), "north", kept[content]); err != nil || string(got) != content {
					t.Errorf("a machine of the factory reads %q and not %q: %v", got, content, err)
				}
			}
			c.Store.Fail(func(method string, _ int) bool { return method == http.MethodDelete })
			c.takesAway(action + "/" + pages.AtFiles + "/2")
			if held := c.Store.Held(); len(held) != 3 {
				t.Fatalf("the store that deletes nothing holds %d", len(held))
			}
			joined(t, c.factory.at, "south")
			m := maker{t: t, server: c.server, browser: c.browser, at: c.factory.at}
			private, _ := m.key("ci", "south")
			another := m.signIn(private)
			another.Hub = c.factory.at.Hub
			want := kept["askew"]
			const noFactory, noContent = "no such factory has joined", "the server holds no such content"
			for name, r := range map[string]struct {
				at      client.SignIn
				factory string
				asked   ledger.Attachment
				status  int
				says    string
			}{
				"another factory":              {c.factory.at, "south", want, http.StatusNotFound, noContent},
				"a factory that is not there":  {c.factory.at, "west", want, http.StatusNotFound, noFactory},
				"a machine of another factory": {another, "north", want, http.StatusForbidden, "for the factory south only"},
				"a machine without a sign-in":  {client.SignIn{Server: c.server, Hub: c.factory.at.Hub, Token: "x"}, "north", want, http.StatusUnauthorized, "is no longer good"},
				"content that is not there":    {c.factory.at, "north", ledger.Attachment{SHA256: strings.Repeat("0a", 32)}, http.StatusNotFound, noContent},
				"what is not a hash":           {c.factory.at, "north", ledger.Attachment{SHA256: "..%2F1%2F" + want.SHA256}, http.StatusNotFound, noContent},
				"what was taken away":          {c.factory.at, "north", kept["taken"], http.StatusNotFound, noContent},
			} {
				got, err := r.at.Attachment(t.Context(), r.factory, r.asked)
				var refused cloud.Fault
				if !errors.As(err, &refused) || refused.Status != r.status || !strings.Contains(refused.Text, r.says) {
					t.Errorf("%s: %q %v", name, got, err)
				}
			}
		})
	}
}

func (c *counter) none(when, path string, all map[string]*browsertest.Browser) {
	c.t.Helper()
	for who, b := range all {
		if got, nothing := b.Open(c.server+path), b.Open(c.server+"/nothing"); got.Status != http.StatusNotFound || got.Status != nothing.Status || got.Body != nothing.Body {
			c.t.Errorf("%s %s gets %d at %s", when, who, got.Status, path)
		}
	}
}

func (c *counter) handedOut(when, sum string) {
	c.t.Helper()
	got, err := c.factory.at.Attachment(c.t.Context(), "north", ledger.Attachment{SHA256: sum})
	var refused cloud.Fault
	if !errors.As(err, &refused) || refused.Status != http.StatusNotFound || !strings.HasSuffix(refused.Text, "says: the server holds no such content") {
		c.t.Errorf("%s a machine gets %q %v", when, got, err)
	}
}

func (c *counter) takesAway(at string) *browsertest.Page {
	c.t.Helper()
	page := c.browser.Follow(c.browser.Submit(c.browser.Open(c.server+"/f/north/stories/sto_1"), at+"/away", nil))
	if page.Status != http.StatusOK || !strings.Contains(page.Body, "taken away by ann at ") || !strings.Contains(page.Body, "it hangs askew") {
		c.t.Fatalf("after the yes the page is answered %d:\n%s", page.Status, page.Body)
	}
	return page
}

func TestAnAttachmentThatWasTakenAwayIsGoneAtOnceWithNoMachine(t *testing.T) {
	t.Parallel()
	c := newFiles(t)
	page, action := c.reply()
	if sent := c.uploads(page, action, file("door.png", "image/png", drawing(t)), file("notes.txt", "text/plain", "askew")); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	sums := map[string]string{}
	for key, content := range c.Store.Held() {
		sums[string(content)] = path.Base(key)
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.primes SET until = clock_timestamp()")
	all := map[string]*browsertest.Browser{"whoever sent it": c.browser, "whoever is not signed in": browsertest.New(t, nil)}
	at := action + "/" + pages.AtFiles + "/"
	if now := c.takesAway(at + "1"); !strings.Contains(now.Body, "No machine has recorded it yet.") || strings.Contains(now.Body, "The store has not deleted") {
		t.Errorf("the page says:\n%s", now.Body)
	}
	if held := c.Store.Held(); len(held) != 1 || len(sums) != 2 {
		t.Errorf("the store holds %d of %d", len(held), len(sums))
	}
	c.none("once it is gone", at+"1", all)
	c.handedOut("once it is gone", sums[drawing(t)])

	c.Store.Fail(func(method string, _ int) bool { return method == http.MethodDelete })
	c.takesAway(at + "2")
	if held := c.Store.Held(); len(held) != 1 {
		t.Errorf("the store that deletes nothing holds %d", len(held))
	}
	c.none("while the store still has it", at+"2", all)
	c.handedOut("while the store still has it", sums["askew"])
}

func TestTheServerRefusesToTakeAwayWhatIsNotTheirs(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	c := newClub(t, s)
	c.north.asksFor("sto_1")
	c.north.keepsFiles(s, c.server)
	page := c.ann.Follow(c.ann.Open(c.server + atReply))
	m := theReply.FindStringSubmatch(page.Body)
	if m == nil {
		t.Fatalf("the action has no form:\n%s", page.Body)
	}
	if sent := c.ann.Upload(page, m[1], pages.FilesField, isDone, file("door.png", "image/png", drawing(t))); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	at := m[1] + "/" + pages.AtFiles + "/1"
	presses := func(b *browsertest.Browser, form string) int {
		return b.Post(b.Open(c.server+"/settings"), at+"/away", url.Values{"form": {form}}).Status
	}
	token := func(b *browsertest.Browser) string { return b.Open(c.server + "/settings").Field("form") }
	may := map[string]*browsertest.Browser{}
	for role := range ranks {
		b := c.member(nameFor(role), role)
		want := http.StatusForbidden
		switch {
		case !has(role, "see"):
			want = http.StatusNotFound
		case has(role, "change"):
			may[role] = b
			continue
		}
		if got := presses(b, token(b)); got != want {
			t.Errorf("%s is answered %d, and not %d", role, got, want)
		}
	}
	if got := presses(c.ann, "another"); got != http.StatusForbidden {
		t.Errorf("a form of another page is answered %d", got)
	}
	if got := c.ann.Open(c.server + at); len(s.Store.Held()) != 1 || got.Status != http.StatusOK || got.Body != drawing(t) {
		t.Errorf("after they were refused %d are held, and the picture is answered %d", len(s.Store.Held()), got.Status)
	}
	if len(may) == 0 {
		t.Fatal("no role sees the story and may change it")
	}
	for role, b := range may {
		if got := presses(b, token(b)); got != http.StatusSeeOther || len(s.Store.Held()) != 0 {
			t.Errorf("%s may change, and is answered %d with %d held", role, got, len(s.Store.Held()))
		}
	}
}

func TestContentThatTheStoreKeptIsDeletedLaterAlsoAfterARestart(t *testing.T) {
	t.Parallel()
	const undeleted = "The store has not deleted its content yet. The server tries again until it is gone."
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	first := s.StartServer(cloudtest.Ann, "")
	c := counterAt(t, s, first.URL, first.URL)
	c.factory.asksFor("sto_1")
	c.factory.keepsFiles(s, first.URL)
	page, action := c.reply()
	if sent := c.uploads(page, action, file("notes.txt", "text/plain", "askew")); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	s.Store.Fail(func(method string, _ int) bool { return method == http.MethodDelete })
	if now := c.takesAway(action + "/" + pages.AtFiles + "/1"); !strings.Contains(now.Body, undeleted) || len(s.Store.Held()) != 1 {
		t.Errorf("the store holds %d, and the page says:\n%s", len(s.Store.Held()), now.Body)
	}
	s.Stop()
	first.Close()
	s.Store.Fail(nil)
	server := s.StartServer(cloudtest.Ann, "").URL
	b := s.SignIn(server, cloudtest.Ann)
	story := ""
	testutil.Await(t, "the content is deleted and the page says so", func() bool {
		story = b.Open(server + "/f/north/stories/sto_1").Body
		return len(s.Store.Held()) == 0 && strings.Contains(story, "taken away by ann at ") && !strings.Contains(story, undeleted)
	}, func() string { return s.Log.String() + story })
	if log := s.Log.String(); !strings.Contains(log, "is not deleted yet") || strings.Contains(log, s.Store.Secret) {
		t.Errorf("the log says:\n%s", log)
	}
}

func TestAServerWithoutAStoreOffersNoFiles(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "").URL
	c := counterAt(t, s, server, server)
	c.factory.asksFor("sto_1")
	c.factory.keepsFiles(s, server)
	hosts, err := c.factory.at.Hosts(t.Context(), "north")
	if err != nil || len(hosts) != 1 || hosts[0].Attachments {
		t.Errorf("the machine is listed as %+v %v", hosts, err)
	}
	page := c.browser.Follow(c.browser.Open(server + atReply))
	m := theReply.FindStringSubmatch(page.Body)
	if m == nil || strings.Contains(page.Body, fileField) || strings.Contains(page.Body, "multipart") {
		t.Fatalf("the form is\n%s", page.Body)
	}
	if sent := c.uploads(page, m[1], file("a.txt", "text/plain", "x")); sent.Status != http.StatusForbidden || c.stored() != 0 {
		t.Errorf("files that were not asked for are answered %d, and %d acts are stored", sent.Status, c.stored())
	}
	if sent := c.browser.Submit(page, m[1], isDone); sent.Status != http.StatusSeeOther || c.stored() != 1 {
		t.Errorf("an answer without files is met with %d, and %d acts are stored", sent.Status, c.stored())
	}
}

func TestAPictureOfAnAnswerFitsANarrowScreenAndOpensLarger(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Store = blobtest.New(t)
	server := s.StartServer(cloudtest.Ann, "").URL
	c := counterAt(t, s, server, server)
	c.factory.asksFor("sto_1")
	c.factory.keepsFiles(s, server)
	page, action := c.reply()
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 1200, 900))); err != nil {
		t.Fatal(err)
	}
	if sent := c.uploads(page, action, file("the door.png", "image/png", wide.String()), file(strings.Repeat("a-long-name", 12)+".txt", "text/plain", "x")); sent.Status != http.StatusSeeOther {
		t.Fatalf("the answer is met with %d:\n%s", sent.Status, sent.Body)
	}
	b := chromium(t, s, server, "/f/north/stories/sto_1")
	for _, scheme := range []string{"light", "dark"} {
		b.Look(360, 740, scheme, "reduce")
		b.Open(server + "/f/north/stories/sto_1")
		b.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		b.Wait("(e => (e.scrollIntoView(), e.complete && e.naturalWidth === 1200))(document.querySelector('.came img'))")
		b.Run("document.querySelectorAll('.came details').forEach(e => { e.open = true; })", nil)
		var over, faint []string
		b.Run("[...document.querySelectorAll('.came, .came *')].filter(e => e.getBoundingClientRect().right > innerWidth).map(e => e.outerHTML)", &over)
		b.Run(fmt.Sprintf(browsertest.Unreadable, ".came, .came *"), &faint)
		if len(over) != 0 || len(faint) != 0 {
			t.Errorf("at 360 pixels, %s: too wide are %q, and not readable are %q", scheme, over, faint)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			b.Shoot(filepath.Join(dir, "came-"+scheme+".png"))
		}
	}
	b.Run("document.querySelector('.came a').focus()", nil)
	b.Press("Enter")
	b.Wait("location.pathname.endsWith('/" + pages.AtFiles + "/1') && document.images[0].naturalWidth === 1200")
}
