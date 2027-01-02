package factory_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func newLetterbox(t *testing.T, roles string) *hosttest.Trial {
	t.Helper()
	w := hosttest.NewLetters(t)
	w.Edit("workflows/rules.toml", "[workflows]", "[requests]\nworkflow = \"letters\"\n[workflows]")
	if roles != "" {
		w.Edit("satelle.toml", hosttest.People, roles)
	}
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Take requests")
	w.ApplyNow()
	return w
}

func mailed(id, by, to string, story cloud.Story) cloud.Act {
	return cloud.Act{ID: id, By: by, What: cloud.ActMail, To: to, At: "resend-" + id, Story: &story}
}

func TestAMailBecomesARequestInTheNameOfWhoSentIt(t *testing.T) {
	testutil.Beside(t)
	w := newLetterbox(t, "")
	const text = "Dear all,\r\n  the lamp *flickers*.\r\n"
	a := mailed("act_one", "bo", cloud.MailAsks, cloud.Story{Title: "A lamp", Text: text, Source: cloud.Mail, SourceName: "bo"})
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{a, a}))
	e := w.Last()
	it, err := w.Item(e.Subject)
	hosttest.Must(t, err)
	if e.Session != "act_one" || e.Actor != "bo" || e.ActorKind != ledger.KindPerson || it.Raised.By != "bo" || it.Workflow != "letters" || it.Title != "A lamp" || it.Text != text || it.Origin != (engine.Origin{Source: "mail", Name: "bo"}) {
		t.Errorf("the mail is %+v and the request %+v", e, it)
	}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{{ID: "act_on", By: "ann", What: cloud.ActMail, To: cloud.MailOn}}))
	if e := w.Last(); e.Operation != "mail.on" || e.Actor != "ann" || e.Session != "act_on" {
		t.Errorf("that the mail was switched on is in the ledger as %+v", e)
	}
}

func TestAMailLetInIsARequestByWhoLetItInWithOnlyTheRightToManage(t *testing.T) {
	testutil.Beside(t)
	w := newLetterbox(t, "[roles]\nreader = []\neditor = [\"ask\", \"follow\", \"see\", \"change\", \"answer\"]\nkeeper = [\"manage\"]\n[people]\nann = [\"reader\", \"editor\", \"keeper\"]\nbo = [\"editor\"]\ncy = [\"keeper\"]\n")
	in := cloud.Story{Title: "A lamp", Text: "It flickers.", Source: cloud.Mail, SourceName: cloud.Outside}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{mailed("act_bo", "bo", cloud.MailLetIn, in)}))
	if e := w.Last(); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the right manage") {
		t.Errorf("somebody without the right manage lets a mail in: %+v", e)
	}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{mailed("act_cy", "cy", cloud.MailLetIn, in)}))
	e := w.Last()
	it, err := w.Item(e.Subject)
	if err != nil || e.Operation != engine.OpCreated || it.Raised.By != "cy" || it.Origin.Name != cloud.Outside || it.Text != in.Text {
		t.Errorf("a mail that was let in is %+v and the request %+v: %v", e, it, err)
	}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{mailed("act_ask", "cy", cloud.MailAsks, in)}))
	if e := w.Last(); e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the right ask") {
		t.Errorf("somebody without the right ask writes a request: %+v", e)
	}
}

func TestAnAnswerByMailIsAddedToTheRequestAlsoBeforeItsFirstMailIsInTheLedger(t *testing.T) {
	testutil.Beside(t)
	w := newLetterbox(t, "")
	first := mailed("act_first", "bo", cloud.MailAsks, cloud.Story{Title: "A lamp", Text: "It flickers.", Source: cloud.Mail, SourceName: "bo"})
	answer := mailed("act_answer", "bo", cloud.MailAnswers, cloud.Story{Text: "The one in the hall."})
	answer.Answer = first.ID
	if err := w.Obey(t.Context(), []cloud.Act{answer}); err == nil || !strings.Contains(err.Error(), "not in the ledger yet") {
		t.Errorf("an answer before its first mail says %v", err)
	}
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{first, answer, answer}))
	e := w.Last()
	stranger := mailed("act_stranger", cloud.Outside, cloud.MailAnswers, cloud.Story{Text: "Or the other."})
	stranger.About = e.Subject
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{stranger}))
	for _, act := range []string{answer.ID, stranger.ID} {
		if got := w.Carried(act); got.Operation != engine.OpMessageReceived || got.Subject != e.Subject || got.Actor != factory.Satelle.Name || got.ActorKind != factory.Satelle.Kind || got.Host != cloud.Web {
			t.Errorf("the answer %s is in the ledger as %+v", act, got)
		}
	}
	it, err := w.Item(e.Subject)
	hosttest.Must(t, err)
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
	hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{refused, late}))
	if e := w.Last(); e.Session != "act_late" || e.Operation != cloud.OpRefused || !strings.Contains(e.Evidence, "the first mail of this exchange was refused") {
		t.Errorf("an answer to a mail that was refused is %+v", e)
	}
}

func TestThePrimeGivesAMessageToTheServerOnceAndRecordsWhatBecameOfIt(t *testing.T) {
	testutil.Beside(t)
	w := newLetterbox(t, "")
	hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "a lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}}, hosttest.Ann))
	writes := func(text string) uint64 {
		t.Helper()
		n, err := w.WriteMessage("sto_1", text, hosttest.Writer)
		hosttest.Must(t, err)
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
		hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{a}))
		e := w.Last()
		if e.Session != a.ID || e.ActorKind != ledger.KindSatelle || (e.Operation == cloud.OpRefused) != (refused != "") || !strings.Contains(e.Evidence, refused) {
			t.Errorf("the act %q of message %d is settled by %+v", to, message, e)
		}
		before := e.Sequence
		if hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{a})); w.Last().Sequence != before {
			t.Errorf("the act %q of message %d is recorded again", to, message)
		}
	}
	script, server := writes("by a script"), writes("by the server")
	if taken, err := w.TakeMessage(t.Context(), "mail", factory.Satelle); err != nil || taken.ID != script {
		t.Fatalf("the script is given %+v %v", taken, err)
	}
	obeys(script, cloud.LetterGiven, "", "", "was given out already")
	obeys(server, engine.MessageSent, "", "x", "was not given out yet")
	obeys(server, cloud.LetterGiven, "", "", "")
	if taken, err := w.TakeMessage(t.Context(), "mail", factory.Satelle); err != nil || taken.Item != "" {
		t.Errorf("what the server has is given to a script: %+v %v", taken, err)
	}
	obeys(server, engine.MessageSent, "", "by the server\n\nand its end", "")
	obeys(server, engine.MessageSent, "", "again", "cannot become sent")
	obeys(server, engine.MessageBounced, "the mailbox is full", "", "")
	if m := w.Message("sto_1", server); m.State != engine.MessageBounced || m.Reason != "the mailbox is full" || !m.Stood.Equal(at) || m.Sent != "by the server\n\nand its end" {
		t.Errorf("the message is %+v", m)
	}
	if hosttest.Must(t, w.Obey(t.Context(), []cloud.Act{{ID: "act_resumed", By: "ann", What: cloud.ActMail, To: cloud.MailResumed}})); w.Last().Operation != "mail.resumed" || w.Last().Actor != "ann" {
		t.Errorf("that an address gets mail again is in the ledger as %+v", w.Last())
	}
}
