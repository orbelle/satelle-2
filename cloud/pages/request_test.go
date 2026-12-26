package pages_test

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const wordsOf = `.write textarea[name=text]`

var aRaise = regexp.MustCompile(`(?s)<h2>Raise a request</h2>\s*<form class="write" method="post"[^>]* action="([^"]*)">(.*?)</form>`)

var raisers = map[string]string{"di": asked, "cy": home}

func peopled(set *engine.Set) {
	drafting(set)
	set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "user": {"ask", "follow"}, "member": {"ask", "see"}, "reader": {"see"}, "follower": {"follow"}}
	set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}, "di": {"member"}, "ed": {"reader"}, "flo": {"follower"}}
}

func requesting(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.apply(peopled)
	w.source.staffed = true
	return w
}

func (w *world) raising(path string) (o offered, there bool) {
	w.t.Helper()
	m := aRaise.FindStringSubmatch(w.page(path))
	if m == nil {
		return offered{home + "acts/" + idOf(1), url.Values{"what": {cloud.ActRequest}}, ""}, false
	}
	o = offered{html.UnescapeString(m[1]), url.Values{}, m[2]}
	for _, f := range aHidden.FindAllStringSubmatch(m[2], -1) {
		o.fields.Set(f[1], html.UnescapeString(f[2]))
	}
	return o, true
}

func TestARequestIsRaisedFromTheInboxAndFromYourRequestsWithItsWordsAsTheyAre(t *testing.T) {
	t.Parallel()
	for person, path := range raisers {
		w := requesting(t)
		w.source.person = person
		o, there := w.raising(path)
		if !there {
			t.Fatalf("%s has no form:\n%s", path, w.page(path))
		}
		var typed []string
		for _, m := range regexp.MustCompile(`<(?:input|textarea|select)[^>]*>`).FindAllString(o.text, -1) {
			if !strings.Contains(m, `type="hidden"`) {
				typed = append(typed, between(m, `name="`, `"`))
			}
		}
		w.equal("the fields of "+path, typed, "text")

		sends := func(text string) cloud.Act {
			t.Helper()
			sent := w.post(o, "text", text)
			a := w.last()
			if sent.Code != http.StatusSeeOther || sent.Header().Get("Location") != home+"acts/"+a.ID {
				t.Fatalf("the request is met with %d and leads to %s", sent.Code, sent.Header().Get("Location"))
			}
			return a
		}
		a := sends("\r\n  The lamp *flickers*\r\nin the hall.\r\n")
		if want := (cloud.Act{ID: a.ID, By: a.By, Made: a.Made, What: cloud.ActRequest, Story: &cloud.Story{Text: "\n  The lamp *flickers*\nin the hall.\n"}}); !reflect.DeepEqual(a, want) {
			t.Errorf("from %s this is sent: %+v with %+v", path, a, a.Story)
		}
		w.source.acts[0].By = person
		w.shows(home+"acts/"+a.ID, "new request The lamp *flickers*")
		if again := sends("\r\n  The lamp *flickers*\r\nin the hall.\r\n"); again.ID != a.ID || len(w.source.acts) != 1 {
			t.Errorf("the form that is sent twice makes %d requests", len(w.source.acts))
		}
		if other := sends("A mat"); other.Story.Text != "A mat" || len(w.source.acts) != 2 {
			t.Errorf("the form with other words makes %d requests, the last with %+v", len(w.source.acts), other.Story)
		}
		if o, _ = w.raising(path); sends("A mat").ID == w.source.acts[1].ID || len(w.source.acts) != 3 {
			t.Errorf("the same words in a new form make no request of their own: %d are there", len(w.source.acts))
		}
	}
}

func TestTheFormOfARequestIsThereOnlyForWhoMayAskAndWhereRequestsAreTaken(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.source.person = "di"
	o, _ := w.raising(asked)
	paths := map[string]string{"di": asked, "cy": home, "ed": asked, "flo": home}
	may := []string{"cy", "di"}
	offers := func(when string, want ...string) {
		t.Helper()
		for person, path := range paths {
			w.source.person = person
			if _, there := w.raising(path); there != slices.Contains(want, person) {
				t.Errorf("%s the form is there for %s: %t", when, person, there)
			}
		}
	}
	refused := func(person, text string, code int, says string) {
		t.Helper()
		w.source.person = person
		if got := w.post(o, "text", text); got.Code != code || !strings.Contains(got.Body.String(), says) || len(w.source.acts) != 0 {
			t.Errorf("%s sends %q and is answered %d, with %d acts stored: %s", person, text, got.Code, len(w.source.acts), got.Body)
		}
	}
	offers("in a factory that takes requests", may...)
	refused("ed", "A lamp", http.StatusForbidden, "the right ask")
	refused("flo", "A lamp", http.StatusForbidden, "the right ask")
	refused("di", " \r\n ", http.StatusBadRequest, "A request needs words")
	w.apply(func(set *engine.Set) {
		peopled(set)
		set.Inbox = nil
	})
	offers("in a factory that takes requests and has no inbox", may...)
	w.apply(func(set *engine.Set) {
		peopled(set)
		set.Requests = nil
	})
	offers("in a factory that takes no requests")
	refused("di", "A lamp", http.StatusBadRequest, "names no workflow for requests")
	refused("cy", "A lamp", http.StatusBadRequest, "names no workflow for requests")
}

func (w *world) brings(id, act string, from engine.Origin, files ...ledger.Attachment) (event uint64) {
	w.t.Helper()
	_, _, err := w.book.Request(id, engine.Created{Title: "A lamp", Text: "It flickers.", Origin: from, Revision: engine.Revision{ID: "rev-" + id}, Attachments: files},
		engine.Actor{Name: "cy", Kind: ledger.KindPerson, Place: cloud.Web, Act: act})
	w.must(err)
	return uint64(len(w.source.events["fac_1"]))
}

func TestARequestShowsWhatCameWithItBesideItsText(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.keeps()
	both := []ledger.Attachment{came("the door.png", "image/png", 3<<10), came("notes.txt", "text/plain", 7)}
	event := w.brings("ask_1", idOf(1), engine.Origin{}, both...)
	w.brings("ask_2", idOf(2), engine.Origin{Source: cloud.Mail, Name: "cy"}, both...)
	_, err := w.book.TellWith("ask_1", "And this.", []ledger.Attachment{came("later.txt", "text/plain", 7)}, engine.Actor{Name: "cy", Kind: ledger.KindPerson, Place: cloud.Web, Act: idOf(3)})
	w.must(err)

	beside := func(who, path, from, to, act string) {
		t.Helper()
		_, part, _ := strings.Cut(w.page(path), from)
		part, _, _ = strings.Cut(part, to)
		w.arrived(who, part, act)
		if at := strings.Index(part, "It flickers."); at < 0 || at > strings.Index(part, `alt="the door.png"`) || strings.Contains(part, "later.txt") {
			t.Errorf("%s does not find the files of the request alone after its words:\n%s", who, part)
		}
	}
	first, second := listed+"/ask_1", listed+"/ask_2"
	for person, may := range map[string]bool{"cy": true, "ann": true, "di": false, "ed": false} {
		for path, act := range map[string]string{first: idOf(1), second: idOf(2)} {
			if body := w.readBy(person, path); strings.Contains(body, `action="`+awayAt(act, 1)+`"`) != may {
				t.Errorf("%s is offered at %s to take a file of the request away: %t\n%s", person, path, !may, body)
			}
		}
	}
	w.source.person = ""
	beside("whoever sees the request", first, "<h2>Text</h2>", "</section>", idOf(1))
	beside("whoever opens it from the inbox", w.itemOf(asked, "ask_1"), "<h2>Text</h2>", "</section>", idOf(1))
	beside("whoever reads the exchange", second, "<h2>Exchange</h2>", "</article>", idOf(2))
	w.source.person = "cy"
	beside("whoever asked", first, "<h1>", "<footer", idOf(1))
	beside("whoever asked by mail", second, "<h2>Exchange</h2>", "</article>", idOf(2))

	w.must(w.book.Detach("ask_1", event, "the door.png", engine.Actor{Name: "cy", Kind: ledger.KindPerson}))
	for _, person := range []string{"cy", "ann"} {
		w.source.person = person
		body := w.page(first)
		if strings.Contains(body, idOf(1)+"/attachments/1") || !strings.Contains(body, idOf(1)+"/attachments/2") {
			t.Errorf("%s is led to what was taken away, or not to what is left:\n%s", person, body)
		}
		w.has(person, words(body), "the door.png 3 KiB, taken away by cy at ")
	}
}

func (s *sheet) raises(path string) {
	s.w.t.Helper()
	s.Open(s.base + path)
	s.Wait("document.readyState === 'complete' && location.pathname === '" + path + "' && document.querySelector('" + wordsOf + "')")
}

func (s *sheet) arrives(person, text string, files map[string][]byte) {
	s.w.t.Helper()
	s.Wait("location.pathname.includes('/acts/') && !document.querySelector('.write')")
	posts, all := s.sent()
	if posts != 1 || len(all) != 1 || !slices.Equal(all[0].fields["text"], []string{text}) || !reflect.DeepEqual(all[0].files, files) ||
		len(s.w.source.acts) != 1 || len(s.w.source.acts[0].Attachments) != len(files) {
		s.w.t.Errorf("%s: the request was posted %d times as %v, and stored as %+v", person, posts, all, s.w.source.acts)
	}
}

func TestPicturesAndFilesAreAddedToARequestAsToAnAnswer(t *testing.T) {
	t.Parallel()
	for person, path := range raisers {
		w := requesting(t)
		w.keeps()
		w.source.person = person
		s := w.sheet()
		s.raises(path)
		picture, size := dots(t, 40), sizeOf(dots(t, 40))
		s.Click(wordsOf)
		s.Copy(map[string][]byte{"image/png": picture})
		s.Paste()
		s.Wait("document.querySelector('.added canvas:not([hidden])')")
		s.Copy(map[string][]byte{"text/plain": []byte("as shown"), "image/png": picture})
		s.Paste()
		s.Wait("document.querySelector('" + wordsOf + "').value === 'as shown'")
		s.Choose(picked, onDisk(t, "notes.txt", []byte("dry ink")), onDisk(t, "huge.bin", make([]byte, cloud.AttachmentMost+1)))
		s.Wait(heard + " === 'Added notes.txt. 2 of 10. Not added, larger than 10 MiB: huge.bin.'")
		s.Drop(".write label", onDisk(t, "shot.png", picture))
		s.Wait(lineText + ".length === 3")
		var pasted []byte
		s.Run("document.querySelector('"+picked+"').files[0].arrayBuffer().then(content => btoa(String.fromCharCode(...new Uint8Array(content))))", &pasted)
		s.lists("after a paste, a choice and a drop", "image.png"+sizeOf(pasted)+"Take out", "notes.txt7 bytesTake out", "shot.png"+size+"Take out")
		s.Click(".added li:nth-child(2) button")
		s.Wait(lineText + ".length === 2")
		files := map[string][]byte{"image.png": pasted, "shot.png": picture}
		var paths []string
		for n := range cloud.AttachmentsMost - 1 {
			name := fmt.Sprintf("%02d.txt", n+1)
			paths = append(paths, onDisk(t, name, []byte("x")))
			if n < cloud.AttachmentsMost-2 {
				files[name] = []byte("x")
			}
		}
		s.Choose(picked, paths...)
		s.Wait(heard + ".endsWith('10 of 10. Not added, more than 10 files: 09.txt.')")
		if posts, _ := s.sent(); posts != 0 {
			t.Errorf("before the request was sent, the server was posted to %d times", posts)
		}
		s.Click(".write button[type=submit]")
		s.arrives(person, "as shown", files)
	}
}

func TestWhatWasTypedIntoARequestStaysWhenTheInboxIsRefreshed(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.keeps()
	s := w.sheet()
	s.raises(asked)
	s.Click(wordsOf)
	s.Type("The lamp")
	s.Choose(picked, onDisk(t, "notes.txt", []byte("dry ink")))
	s.Wait(lineText + ".length === 1")
	s.Run("document.activeElement.blur()", nil)
	w.brings("ask_new", idOf(9), engine.Origin{})
	s.Click("#refresh button")
	s.Wait("document.querySelector('.entries a[href*=ask_new]')")
	s.lists("after a refresh", "notes.txt7 bytesTake out")
	var forms int
	if s.Run("document.querySelectorAll('.write').length", &forms); forms != 1 {
		t.Errorf("after a refresh there are %d forms", forms)
	}
	s.Click(".write button[type=submit]")
	s.arrives("whoever sees the inbox", "The lamp", map[string][]byte{"notes.txt": []byte("dry ink")})
}

func TestARequestIsWrittenAndSentWithTheKeyboardWithoutScriptsAndAt360Pixels(t *testing.T) {
	t.Parallel()
	for person, path := range raisers {
		w := requesting(t)
		w.keeps()
		w.source.person = person
		s := w.sheet()
		long := strings.Repeat("a-long-name-", 12) + ".txt"
		for _, scheme := range []string{"light", "dark"} {
			s.Look(360, 740, scheme, "reduce")
			s.raises(path)
			s.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			s.Run("document.querySelector('"+wordsOf+"').focus()", nil)
			s.Type("as shown")
			s.Press("Tab")
			s.Wait("document.activeElement.matches('" + picked + "')")
			s.Choose(picked, onDisk(t, long, []byte("x")), onDisk(t, "notes.txt", []byte("dry ink")))
			s.Wait(lineText + ".length === 2")
			if all := s.Heard(); !slices.ContainsFunc(all, func(h browsertest.Heard) bool {
				return h.Role == "textbox" && h.Name == "What you want, in your own words"
			}) {
				t.Errorf("a screen reader hears %+v", all)
			}
			var wide, faint []string
			s.Run("[...document.querySelectorAll('.write, .write *')].filter(e => e.getBoundingClientRect().right > innerWidth).map(e => e.outerHTML).concat(document.documentElement.scrollWidth > innerWidth ? ['the page'] : [])", &wide)
			s.Run(fmt.Sprintf(browsertest.Unreadable, ".write, .write *"), &faint)
			if len(wide) != 0 || len(faint) != 0 {
				t.Errorf("%s at 360 pixels, %s: too wide are %q, and not readable are %q", path, scheme, wide, faint)
			}
			s.Press("Tab")
			s.Wait("document.activeElement.getAttribute('aria-label') === 'Take out " + long + "'")
			s.Press("Enter")
			s.Wait(lineText + ".length === 1 && document.activeElement.getAttribute('aria-label') === 'Take out notes.txt'")
		}
		s.Press("Tab")
		s.Wait("document.activeElement.matches('.write button[type=submit]')")
		s.Press("Enter")
		s.arrives(person, "as shown", map[string][]byte{"notes.txt": []byte("dry ink")})

		s.Scripts(false)
		s.raises(path)
		s.Click(wordsOf)
		s.Type("with no script")
		s.Choose(picked, onDisk(t, "shot.png", dots(t, 40)))
		s.Click(".write button[type=submit]")
		s.Wait("location.pathname.includes('/acts/')")
		if _, all := s.sent(); len(all) != 2 || all[1].fields["text"][0] != "with no script" || !bytes.Equal(all[1].files["shot.png"], dots(t, 40)) {
			t.Errorf("without scripts the request came as %+v", all)
		}
	}
}
