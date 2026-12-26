package pages_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func came(name, kind string, size int64) ledger.Attachment {
	return ledger.Attachment{Name: name, Type: kind, Size: size, SHA256: strings.Repeat("0a", 32)}
}

func (w *world) arrived(when, body, act string) {
	w.t.Helper()
	at := home + "acts/" + act + "/attachments/"
	for _, want := range []string{
		`<a href="` + at + `1"><img src="` + at + `1" alt="the door.png" loading="lazy"></a> <small>the door.png, 3 KiB</small>`,
		`<a href="` + at + `2" download>notes.txt</a> <small>7 bytes</small>`,
	} {
		if !strings.Contains(body, want) {
			w.t.Errorf("%s the page does not hold %s:\n%s", when, want, body)
		}
	}
}

func TestAnAnswerShowsWhatCameWithIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	w.keeps()
	both := []ledger.Attachment{came("the door.png", "image/png", 3<<10), came("notes.txt", "text/plain", 7)}
	n := w.called("sto_1")
	a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: both}
	w.source.acts = []cloud.Act{a}
	w.arrived("before a machine took it,", w.page(home+"acts/"+a.ID), a.ID)
	w.must(w.book.ReplyWith(n, "1", a.Reason, both, as(a)))
	event := uint64(len(w.source.events["fac_1"]))
	w.source.acts[0].Event = event
	story, answer := listed+"/sto_1", home+"acts/"+a.ID
	w.arrived("in the history", w.page(story), a.ID)
	w.arrived("on its own page", w.page(answer), a.ID)
	if body := w.page(story); strings.Index(body, a.Reason) > strings.Index(body, `alt="the door.png"`) {
		t.Errorf("what came does not stand after the words of the answer:\n%s", body)
	}

	w.must(w.book.Detach("sto_1", event, "the door.png", keeper))
	for _, path := range []string{story, answer} {
		body := w.page(path)
		if strings.Contains(body, "attachments/1") || !strings.Contains(body, "attachments/2") {
			t.Errorf("%s leads to what was taken away, or not to what is left:\n%s", path, body)
		}
		w.has(path, words(body), "the door.png 3 KiB, taken away by ann at ")
	}
	w.source.rights = slices.DeleteFunc(staff.Rights(), func(right string) bool { return right == engine.RightSee })
	if got := w.get(answer); got.Code == http.StatusOK && strings.Contains(got.Body.String(), "/attachments/") {
		t.Errorf("whoever may not see stories is led to a file:\n%s", got.Body)
	}
}

func TestAnOpenedAnswerShowsItsWordsAndWhatCameWithIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	n := w.asks("sto_1", choosing)
	w.keeps()
	a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: []ledger.Attachment{came("the door.png", "image/png", 3<<10), came("notes.txt", "text/plain", 7)}}
	w.source.acts = []cloud.Act{a}
	body := w.page(needs + "?open=" + a.ID)
	w.arrived("in the opened answer", body, a.ID)
	w.has("the opened answer", words(body), a.Reason)
}

func TestAFormOffersFilesOnlyWhenTheyCanArrive(t *testing.T) {
	t.Parallel()
	w := requesting(t)
	w.asks("sto_1", choosing)
	w.source.beat(cloud.Host{ID: 1, Machine: "attic", Prime: true, Seen: time.Now(), Attachments: true})
	path, story := opens(needs, "s-sto_1"), listed+"/sto_1"
	offers := func(when string, want bool) {
		t.Helper()
		body := w.page(path)
		if strings.Contains(body, `type="file"`) != want || strings.Contains(body, `enctype="multipart/form-data"`) != want || !strings.Contains(body, `<form class="reply" method="post"`) {
			t.Errorf("%s the form offers files: %t:\n%s", when, !want, body)
		}
		message := aTell.FindString(w.page(story))
		if message == "" || strings.Contains(message, `type="file"`) != want || strings.Contains(message, `enctype="multipart/form-data"`) != want {
			t.Errorf("%s the form of a message offers files: %t:\n%s", when, !want, message)
		}
		for person, at := range raisers {
			w.source.person = person
			o, there := w.raising(at)
			body := w.page(at)
			if !there || strings.Contains(body, `type="file"`) != want || strings.Contains(body, `enctype="multipart/form-data"`) != want {
				t.Errorf("%s the form of a request offers files to %s: %t:\n%s", when, person, !want, body)
			}
			if got := w.post(o, "text", "A lamp"); got.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
				t.Errorf("%s a request of words is met with %d, and %d are stored", when, got.Code, len(w.source.acts))
			}
			w.source.person, w.source.acts = "", nil
		}
		if want {
			return
		}
		got := w.post(w.field(story), "reason", "Hold it")
		if got.Code != http.StatusSeeOther || got.Header().Get("Location") != story+"#messages" || len(w.source.acts) != 1 || w.last().What != cloud.ActTell || w.last().Reason != "Hold it" || len(w.last().Attachments) != 0 {
			t.Errorf("%s a message of words is met with %d, and stored are %+v", when, got.Code, w.source.acts)
		}
		w.source.acts = nil
	}
	offers("without a store", false)
	w.keeps()
	offers("with a store and a prime that keeps files", true)
	for when, hosts := range map[string][]cloud.Host{
		"while no machine is prime":           {{ID: 1, Machine: "attic", Seen: time.Now(), Attachments: true}},
		"while the prime does not know files": {{ID: 1, Machine: "attic", Prime: true, Seen: time.Now()}, {ID: 2, Machine: "cellar", Seen: time.Now(), Attachments: true}},
		"while the factory has no machine":    nil,
	} {
		w.source.beat(hosts...)
		offers(when, false)
	}
	w.keeps()
	w.source.files = []ledger.Attachment{came("a.png", "image/png", 3)}
	w.source.unkept = fmt.Errorf("the store is full")
	o := offered{action: strings.SplitN(strings.SplitN(w.page(path), `enctype="multipart/form-data" action="`, 2)[1], `"`, 2)[0]}
	o.fields = map[string][]string{"form": {"token"}, "what": {cloud.ActReply}, "about": {"sto_1"}, "for": {fmt.Sprint(w.called("sto_1"))}, "answer": {"back"}, "reason": {"why"}}
	if got := w.post(o); got.Code == http.StatusSeeOther || len(w.source.acts) != 0 {
		t.Errorf("with a file that is not kept the answer is met with %d, and %d are stored", got.Code, len(w.source.acts))
	}
	if got := w.post(w.field(story), "reason", "See it"); got.Code == http.StatusSeeOther || len(w.source.acts) != 0 {
		t.Errorf("with a file that is not kept the message is met with %d, and %d are stored", got.Code, len(w.source.acts))
	}
	o, _ = w.raising(asked)
	if got := w.post(o, "text", "A lamp"); got.Code == http.StatusSeeOther || len(w.source.acts) != 0 {
		t.Errorf("with a file that is not kept the request is met with %d, and %d are stored", got.Code, len(w.source.acts))
	}
}

func (w *world) called(id string) (action uint64) {
	w.book.View(func(_ engine.Applied, s engine.State) { action = s.Items[id].Call.ID })
	return action
}
