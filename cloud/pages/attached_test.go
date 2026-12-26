package pages_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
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

func awayAt(act string, n int) string {
	return home + "acts/" + act + "/attachments/" + fmt.Sprint(n) + "/away"
}

func (w *world) takesAway(name, act string, n int) *httptest.ResponseRecorder {
	w.t.Helper()
	w.source.person = name
	return w.post(offered{awayAt(act, n), url.Values{"form": {"token"}}, ""})
}

func TestOnlyWhoSentAnAttachmentOrMayChangeCanTakeItAway(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.staffed = true
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "judge": {"see", "answer"}, "changer": {"see", "change"}, "viewer": {"see"}, "user": {"ask", "follow"}}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"judge"}, "cy": {"judge"}, "di": {"changer"}, "eve": {"viewer"}, "gus": {"user"}}
	})
	n := w.asks("sto_1", choosing)
	w.keeps()
	a := cloud.Act{ID: idOf(1), By: "bo", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: []ledger.Attachment{came("the door.png", "image/png", 3), came("notes.txt", "text/plain", 7)}}
	w.source.acts = []cloud.Act{a}
	const story = listed + "/sto_1"
	check := func(when string) {
		t.Helper()
		for name, may := range map[string]bool{"bo": true, "di": true, "ann": true, "cy": false, "eve": false} {
			body := w.readBy(name, story)
			if !strings.Contains(body, `alt="the door.png"`) || strings.Contains(body, `action="`+awayAt(a.ID, 1)+`"`) != may {
				t.Errorf("%s %s sees no picture, or is offered to take it away: %t\n%s", when, name, !may, body)
			}
		}
		for name, status := range map[string]int{"cy": http.StatusForbidden, "eve": http.StatusForbidden, "gus": http.StatusNotFound} {
			if got := w.takesAway(name, a.ID, 1); got.Code != status || len(w.source.detaches) != 0 {
				t.Errorf("%s %s takes it away and is answered %d, with %+v", when, name, got.Code, w.source.detaches)
			}
		}
	}
	check("before a machine took it")
	w.must(w.book.ReplyWith(n, "1", a.Reason, a.Attachments, engine.Actor{Name: "bo", Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
	event := uint64(len(w.source.events["fac_1"]))
	w.source.acts[0].Event = event
	check("in the history")
	for range 2 {
		if got := w.takesAway("bo", a.ID, 1); got.Code != http.StatusSeeOther || got.Header().Get("Location") != story {
			t.Errorf("bo is answered %d %s: %s", got.Code, got.Header().Get("Location"), got.Body)
		}
	}
	want := cloud.Act{ID: cloud.DetachOf(a.ID, 1), What: cloud.ActDetach, About: "sto_1", For: event, At: "the door.png"}
	if len(w.source.detaches) != 1 || !reflect.DeepEqual(w.source.detaches[0], want) || !want.Whole() {
		t.Errorf("what is sent is %+v", w.source.detaches)
	}
	if body := w.readBy("bo", story); strings.Contains(body, "attachments/1") || !strings.Contains(body, awayAt(a.ID, 2)) {
		t.Errorf("what was taken away is offered, or what is left is not:\n%s", body)
	}
	for _, n := range []int{0, 3} {
		if got := w.takesAway("ann", a.ID, n); got.Code != http.StatusNotFound {
			t.Errorf("attachment %d, which is not there, is answered %d", n, got.Code)
		}
	}
}

func TestThePageSaysWhoTookAnAttachmentAwayAndWhetherItIsRecorded(t *testing.T) {
	t.Parallel()
	const (
		unrecorded = "No machine has recorded it yet."
		undeleted  = "The store has not deleted its content yet. The server tries again until it is gone."
		refusal    = "The machine that leads the factory refused to record it: it cannot be."
	)
	w := newWorld(t)
	n := w.asks("sto_1", choosing)
	w.keeps()
	a := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActReply, About: "sto_1", For: n, Answer: "1", Reason: "it hangs askew", Made: time.Now(), Attachments: []ledger.Attachment{came("the door.png", "image/png", 3), came("notes.txt", "text/plain", 7)}}
	w.source.acts = []cloud.Act{a}
	at := time.Date(2026, 12, 27, 8, 5, 0, 0, time.UTC)
	w.source.detached = []cloud.Detached{{Act: a.ID, N: 1, By: "bo", At: at}, {Act: a.ID, N: 2, By: "bo", At: at, Gone: true}}
	says := func(when string, want ...string) {
		t.Helper()
		for _, path := range []string{listed + "/sto_1", home + "acts/" + a.ID} {
			body := words(w.page(path))
			w.has(path, body, "it hangs askew", "the door.png 3 bytes, taken away by bo at 2026-12-27 08:05 UTC", "notes.txt 7 bytes, taken away by bo at 2026-12-27 08:05 UTC")
			for _, note := range []string{unrecorded, undeleted, refusal} {
				got := strings.Count(body, note)
				if wanted := slices.Index(want, note) >= 0; (got > 0) != wanted {
					t.Errorf("%s %s says %d times %q:\n%s", when, path, got, note, body)
				}
			}
		}
	}
	says("before a machine took the answer", unrecorded, undeleted)
	w.source.detached[0].Gone = true
	says("once the content is gone", unrecorded)

	w.must(w.book.ReplyWith(n, "1", a.Reason, a.Attachments, as(a)))
	event := uint64(len(w.source.events["fac_1"]))
	w.source.acts[0].Event = event
	says("once the answer is recorded", unrecorded)
	w.must(w.book.Detach("sto_1", event, "the door.png", as(cloud.Act{ID: cloud.DetachOf(a.ID, 1)})))
	refused := func(id string) {
		t.Helper()
		w.must(w.book.Note(cloud.OpRefused, "sto_1", map[string]string{"Reason": "it cannot be"}, as(cloud.Act{ID: id})))
	}
	refused(cloud.DetachOf(a.ID, 2))
	says("once one is recorded and one refused", refusal)

	a.ID = idOf(2)
	refused(a.ID)
	a.Event = uint64(len(w.source.events["fac_1"]))
	w.source.acts = []cloud.Act{a}
	w.source.detached = []cloud.Detached{{Act: a.ID, N: 1, By: "bo", At: at, Gone: true}, {Act: a.ID, N: 2, By: "bo", At: at, Gone: true}}
	says("with an answer that the ledger never took")
}
