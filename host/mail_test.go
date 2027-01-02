package host

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func newLetterbox(t *testing.T, roles string) *trial {
	t.Helper()
	w := newLetters(t)
	w.edit("workflows/rules.toml", "[workflows]", "[requests]\nworkflow = \"letters\"\n[workflows]")
	if roles != "" {
		w.edit("satelle.toml", people, roles)
	}
	git(t, w.Root, "commit", "--quiet", "-am", "Take requests")
	w.apply()
	return w
}

func mailed(id, by, to string, story cloud.Story) cloud.Act {
	return cloud.Act{ID: id, By: by, What: cloud.ActMail, To: to, At: "resend-" + id, Story: &story}
}

func (w *trial) last() ledger.Event {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	return events[len(events)-1]
}

func TestAMailBecomesARequestInTheNameOfWhoSentIt(t *testing.T) {
	t.Parallel()
	w := newLetterbox(t, "")
	const text = "Dear all,\r\n  the lamp *flickers*.\r\n"
	a := mailed("act_one", "bo", cloud.MailAsks, cloud.Story{Title: "A lamp", Text: text, Source: cloud.Mail, SourceName: "bo"})
	must(t, w.obey(t.Context(), []cloud.Act{a, a}))
	e := w.last()
	it, err := w.item(e.Subject)
	must(t, err)
	if e.Session != "act_one" || e.Actor != "bo" || e.ActorKind != ledger.KindPerson || it.Raised.By != "bo" || it.Workflow != "letters" || it.Title != "A lamp" || it.Text != text || it.Origin != (engine.Origin{Source: "mail", Name: "bo"}) {
		t.Errorf("the mail is %+v and the request %+v", e, it)
	}
	must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_on", By: "ann", What: cloud.ActMail, To: cloud.MailOn}}))
	if e := w.last(); e.Operation != "mail.on" || e.Actor != "ann" || e.Session != "act_on" {
		t.Errorf("that the mail was switched on is in the ledger as %+v", e)
	}
}

func TestAMailLetInIsARequestByWhoLetItInWithOnlyTheRightToManage(t *testing.T) {
	t.Parallel()
	w := newLetterbox(t, "[roles]\nreader = []\neditor = [\"ask\", \"follow\", \"see\", \"change\", \"answer\"]\nkeeper = [\"manage\"]\n[people]\nann = [\"reader\", \"editor\", \"keeper\"]\nbo = [\"editor\"]\ncy = [\"keeper\"]\n")
	in := cloud.Story{Title: "A lamp", Text: "It flickers.", Source: cloud.Mail, SourceName: cloud.Outside}
	must(t, w.obey(t.Context(), []cloud.Act{mailed("act_bo", "bo", cloud.MailLetIn, in)}))
	if e := w.last(); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the right manage") {
		t.Errorf("somebody without the right manage lets a mail in: %+v", e)
	}
	must(t, w.obey(t.Context(), []cloud.Act{mailed("act_cy", "cy", cloud.MailLetIn, in)}))
	e := w.last()
	it, err := w.item(e.Subject)
	if err != nil || e.Operation != engine.OpCreated || it.Raised.By != "cy" || it.Origin.Name != cloud.Outside || it.Text != in.Text {
		t.Errorf("a mail that was let in is %+v and the request %+v: %v", e, it, err)
	}
	must(t, w.obey(t.Context(), []cloud.Act{mailed("act_ask", "cy", cloud.MailAsks, in)}))
	if e := w.last(); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the right ask") {
		t.Errorf("somebody without the right ask writes a request: %+v", e)
	}
}

func TestAnAnswerByMailIsAddedToTheRequestAlsoBeforeItsFirstMailIsInTheLedger(t *testing.T) {
	t.Parallel()
	w := newLetterbox(t, "")
	first := mailed("act_first", "bo", cloud.MailAsks, cloud.Story{Title: "A lamp", Text: "It flickers.", Source: cloud.Mail, SourceName: "bo"})
	answer := mailed("act_answer", "bo", cloud.MailAnswers, cloud.Story{Text: "The one in the hall."})
	answer.Answer = first.ID
	if err := w.obey(t.Context(), []cloud.Act{answer}); err == nil || !strings.Contains(err.Error(), "not in the ledger yet") {
		t.Errorf("an answer before its first mail says %v", err)
	}
	must(t, w.obey(t.Context(), []cloud.Act{first, answer, answer}))
	e := w.last()
	stranger := mailed("act_stranger", cloud.Outside, cloud.MailAnswers, cloud.Story{Text: "Or the other."})
	stranger.About = e.Subject
	must(t, w.obey(t.Context(), []cloud.Act{stranger}))
	for _, act := range []string{answer.ID, stranger.ID} {
		if got := w.carried(act); got.Operation != engine.OpMessageReceived || got.Subject != e.Subject || got.Actor != satelle.Name || got.ActorKind != satelle.Kind || got.Host != cloud.Web {
			t.Errorf("the answer %s is in the ledger as %+v", act, got)
		}
	}
	it, err := w.item(e.Subject)
	must(t, err)
	if len(it.Messages) != 2 || it.Title != "A lamp" {
		t.Fatalf("the request is %+v", it)
	}
	for i, want := range []engine.Message{{From: "bo", WayID: "resend-act_answer", Text: "The one in the hall."}, {From: cloud.Outside, WayID: "resend-act_stranger", Text: "Or the other."}} {
		if m := it.Messages[i]; m.Direction != engine.MessageIn || m.Way != cloud.Mail || m.From != want.From || m.WayID != want.WayID || m.Text != want.Text {
			t.Errorf("message %d is %+v", i, m)
		}
	}
	refused := mailed("act_nobody", "eve", cloud.MailAsks, cloud.Story{Text: "x"})
	late := mailed("act_late", "eve", cloud.MailAnswers, cloud.Story{Text: "y"})
	late.Answer = refused.ID
	must(t, w.obey(t.Context(), []cloud.Act{refused, late}))
	if e := w.last(); e.Session != "act_late" || e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the first mail of this exchange was refused") {
		t.Errorf("an answer to a mail that was refused is %+v", e)
	}
}

func TestThePrimeGivesAMessageToTheServerOnceAndRecordsWhatBecameOfIt(t *testing.T) {
	t.Parallel()
	w := newLetterbox(t, "")
	must(t, w.Book.Create("sto_1", engine.Created{Title: "a lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}}, ann))
	writes := func(text string) uint64 {
		t.Helper()
		n, err := w.WriteMessage("sto_1", text, writer)
		must(t, err)
		return n
	}
	at := time.Now().UTC().Truncate(time.Second)
	acts := 0
	obeys := func(message uint64, to, reason, words, refused string) {
		t.Helper()
		acts++
		a := cloud.Act{ID: fmt.Sprint("act_letter_", acts), What: cloud.ActLetter, About: "sto_1", To: to, For: message, At: at.Format(time.RFC3339Nano), Reason: reason}
		if words != "" {
			a.Story = &cloud.Story{Text: words}
		}
		must(t, w.obey(t.Context(), []cloud.Act{a}))
		e := w.last()
		if e.Session != a.ID || e.ActorKind != ledger.KindSatelle || (e.Operation == cloud.OpRefused) != (refused != "") || !strings.Contains(e.Evidence, refused) {
			t.Errorf("the act %q of message %d is settled by %+v", to, message, e)
		}
		before := e.Sequence
		if must(t, w.obey(t.Context(), []cloud.Act{a})); w.last().Sequence != before {
			t.Errorf("the act %q of message %d is recorded again", to, message)
		}
	}
	script, server := writes("by a script"), writes("by the server")
	if taken, err := w.TakeMessage(t.Context(), "mail", satelle); err != nil || taken.ID != script {
		t.Fatalf("the script is given %+v %v", taken, err)
	}
	obeys(script, cloud.LetterGiven, "", "", "was given out already")
	obeys(server, engine.MessageSent, "", "x", "was not given out yet")
	obeys(server, cloud.LetterGiven, "", "", "")
	if taken, err := w.TakeMessage(t.Context(), "mail", satelle); err != nil || taken.Item != "" {
		t.Errorf("what the server has is given to a script: %+v %v", taken, err)
	}
	obeys(server, engine.MessageSent, "", "by the server\n\nand its end", "")
	obeys(server, engine.MessageSent, "", "again", "cannot become sent")
	obeys(server, engine.MessageBounced, "the mailbox is full", "", "")
	if m := w.message("sto_1", server); m.State != engine.MessageBounced || m.Reason != "the mailbox is full" || !m.Stood.Equal(at) || m.Sent != "by the server\n\nand its end" {
		t.Errorf("the message is %+v", m)
	}
	if must(t, w.obey(t.Context(), []cloud.Act{{ID: "act_resumed", By: "ann", What: cloud.ActMail, To: cloud.MailResumed}})); w.last().Operation != "mail.resumed" || w.last().Actor != "ann" {
		t.Errorf("that an address gets mail again is in the ledger as %+v", w.last())
	}
}
