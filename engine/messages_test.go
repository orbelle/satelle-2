package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const answered = `start = "first"
[steps.first]
[steps.again]
[[route]]
from = ["*"]
to = "done"
`

var writer = Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{Orchestrator}}

func newLetters(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, smallFlow(t, "one", answered))
	for id, from := range map[string]Origin{"sto_1": {Source: "mail", Name: "eve@shop.example"}, "sto_2": {}} {
		w.create(id, Created{Title: id, Origin: from})
	}
	return w
}

func mail(id, text string) Message {
	return Message{From: "eve@shop.example", To: "the factory", Way: "mail", WayID: id, Text: text}
}

func (w *world) receives(id string, m Message) uint64 {
	w.t.Helper()
	n, err := w.book.ReceiveMessage(id, m, satelle)
	w.must(err)
	return n
}

func (w *world) writes(id, text string) uint64 {
	w.t.Helper()
	n, err := w.book.WriteMessage(id, text, writer)
	w.must(err)
	return n
}

func (w *world) operations(id string) (found []string) {
	for _, e := range w.store.events {
		if e.Subject == id && strings.HasPrefix(e.Operation, "message.") {
			found = append(found, strings.TrimPrefix(e.Operation, "message."))
		}
	}
	return found
}

func TestAMessageKeepsWhoWroteItToWhomWhenAndByWhichWay(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	at := w.now()
	first := w.writes("sto_1", "Which lamp?")
	w.pass(time.Minute)
	second := w.receives("sto_1", Message{From: "bob", To: "the factory", Way: "chat", WayID: "7", Text: "The one\nin the hall"})
	w.pass(time.Minute)
	third := w.writes("sto_1", "Thank you")
	want := []Message{
		{ID: first, Direction: MessageOut, From: "ann", To: "eve@shop.example", Way: "mail", At: at, Text: "Which lamp?", State: MessageWaits},
		{ID: second, Direction: MessageIn, From: "bob", To: "the factory", Way: "chat", WayID: "7", At: at.Add(time.Minute), Text: "The one\nin the hall"},
		{ID: third, Direction: MessageOut, From: "ann", To: "bob", Way: "chat", At: at.Add(2 * time.Minute), Text: "Thank you", State: MessageWaits},
	}
	if got := w.item("sto_1").Messages; !slices.Equal(got, want) {
		t.Errorf("the item holds\n%+v\nand not\n%+v", got, want)
	}
	for what, change := range map[string]func(*Message){
		"who wrote it":  func(m *Message) { m.From = " " },
		"to whom":       func(m *Message) { m.To = "a\nb" },
		"its way":       func(m *Message) { m.Way = "" },
		"the ID":        func(m *Message) { m.WayID = "" },
		"needs a text ": func(m *Message) { m.Text = "\n" },
		"zero byte":     func(m *Message) { m.Text = "a\x00b" },
	} {
		m := mail("8", "a word")
		change(&m)
		_, err := w.book.ReceiveMessage("sto_1", m, satelle)
		w.refused(err, what)
	}
	if n := len(w.item("sto_1").Messages); n != 3 {
		t.Errorf("what was refused was added: there are %d messages", n)
	}
}

func TestOnlyAPersonOrTheOrchestratorWritesToSomebodyOutside(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	for _, by := range []Actor{writer, orchestrator} {
		if _, err := w.book.WriteMessage("sto_1", "a word", by); err != nil {
			t.Errorf("%s cannot write: %v", by.Name, err)
		}
	}
	for _, by := range []Actor{{Name: "agent", Kind: ledger.KindAgent}, Client("Claude for ann", "ann"), satelle} {
		_, err := w.book.WriteMessage("sto_1", "a word", by)
		w.refused(err, "is written by a person of the factory or the orchestrator, and "+by.Name+" is neither")
	}
	_, err := w.book.WriteMessage("sto_2", "a word", writer)
	w.refused(err, "sto_2 names nobody outside to answer")
	_, err = w.book.WriteMessage("sto_1", " \n", writer)
	w.refused(err, "a text")
	w.receives("sto_2", mail("1", "a word"))
	w.writes("sto_2", "an answer")
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	w.writes("sto_1", "it is done")
	if a, b := len(w.item("sto_1").Messages), len(w.item("sto_2").Messages); a != 3 || b != 2 {
		t.Errorf("the items hold %d and %d messages", a, b)
	}
}

func TestAMessageIsGivenOutOnceToTwoMachinesAndAfterACrash(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	var written []uint64
	for range 12 {
		written = append(written, w.writes("sto_1", "a word"))
	}
	w.receives("sto_2", Message{From: "bob", To: "us", Way: "chat", WayID: "1", Text: "hello"})
	chat := w.writes("sto_2", "by another way")
	w.store.races = 3
	type given struct {
		message uint64
		err     error
	}
	out := make(chan given)
	for _, machine := range []string{"host-1", "host-2"} {
		book := w.another(machine).Book
		go func() {
			for {
				m, err := book.TakeMessage("mail", satelle)
				out <- given{m.ID, err}
				if err != nil || m.ID == 0 {
					return
				}
			}
		}()
	}
	var got []uint64
	for left := 2; left != 0; {
		g := <-out
		w.must(g.err)
		if g.message == 0 {
			left--
			continue
		}
		got = append(got, g.message)
	}
	slices.Sort(got)
	if !slices.Equal(got, written) {
		t.Fatalf("two machines were given %v, and %v were written", got, written)
	}
	if m := w.item("sto_1").Messages[0]; m.State != MessageWaits || m.Given.IsZero() || m.GivenOn == "" {
		t.Errorf("a message that was given out does not say when and where: %+v", m)
	}

	w.store.races = 0
	w.open("host-3")
	if m, err := w.book.TakeMessage("mail", satelle); err != nil || m.Item != "" || m.ID != 0 {
		t.Errorf("after a restart it is given out again: %+v %v", m, err)
	}
	w.store.dies = len(w.store.events)
	if _, err := w.book.TakeMessage("chat", satelle); !errors.Is(err, errKilled) {
		t.Fatalf("it was not killed: %v", err)
	}
	w.store.dies = 0
	w.open("host-3")
	if m, err := w.book.TakeMessage("chat", satelle); err != nil || m.Item != "sto_2" || m.ID != chat {
		t.Errorf("what was never given out is lost: %+v %v", m, err)
	}
}

func TestEachChangeOfTheStateOfAMessageIsAnEvent(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	is := func(n uint64, state, reason string) {
		t.Helper()
		it := w.item("sto_1")
		if m := it.message(n); m.State != state || m.Reason != reason {
			t.Errorf("message %d is %q for %q, and not %q for %q", n, m.State, m.Reason, state, reason)
		}
	}
	first, second, third := w.writes("sto_1", "one"), w.writes("sto_1", "two"), w.writes("sto_1", "three")
	is(first, MessageWaits, "")
	w.refused(w.book.MessageSent(first, "", satelle), "was not given out yet")
	w.refused(w.book.MessageDelivered(first, satelle), "is waits, and cannot become delivered")
	for range 2 {
		_, err := w.book.TakeMessage("mail", satelle)
		w.must(err)
	}
	for range 2 {
		w.must(w.book.MessageSent(first, "m-1", satelle))
	}
	is(first, MessageSent, "")
	for range 2 {
		w.must(w.book.MessageDelivered(first, satelle))
	}
	is(first, MessageDelivered, "")
	w.refused(w.book.MessageFailed(first, "late", satelle), "is delivered, and cannot become failed")
	w.must(w.book.MessageSent(second, "", satelle))
	w.refused(w.book.MessageFailed(second, " ", satelle), "needs a reason")
	w.must(w.book.MessageFailed(second, "no such address", satelle))
	is(second, MessageFailed, "no such address")
	w.refused(w.book.MessageSent(second, "", satelle), "is failed, and cannot become sent")
	w.must(w.book.MessageFailed(third, "nobody carries it", satelle))
	if m, err := w.book.TakeMessage("mail", satelle); err != nil || m.Item != "" {
		t.Errorf("a message that failed is given out: %+v %v", m, err)
	}
	in := w.receives("sto_1", mail("1", "a word"))
	w.refused(w.book.MessageFailed(in, "why", satelle), "came in")
	w.refused(w.book.MessageFailed(999, "why", satelle), "there is no message 999")
	want := []string{"written", "written", "written", "given", "given", "sent", "delivered", "sent", "failed", "failed", "received"}
	if got := w.operations("sto_1"); !slices.Equal(got, want) {
		t.Errorf("the ledger holds %q and not %q", got, want)
	}
	if m := w.item("sto_1").Messages[0]; m.WayID != "m-1" {
		t.Errorf("the ID that its way gave it is %q", m.WayID)
	}

	at := w.now()
	becomes := func(n uint64, state, reason, sent string) error {
		at = at.Add(time.Minute)
		return w.book.MessageBecomes(n, state, at, reason, sent, satelle)
	}
	fourth := w.writes("sto_1", "four")
	w.refused(becomes(fourth, MessageWaits, "too many", ""), "was not given out yet")
	w.must(w.book.GiveMessage(fourth, "four", satelle))
	w.refused(w.book.GiveMessage(fourth, "four", satelle), "was given out already")
	w.refused(becomes(fourth, MessageDelayed, "", ""), "is waits, and cannot become delayed")
	w.refused(becomes(fourth, MessageWaits, " ", ""), "needs a reason")
	w.refused(becomes(fourth, "lost", "why", ""), "cannot become \"lost\"")
	w.must(becomes(fourth, MessageWaits, "too many", ""))
	is(fourth, MessageWaits, "too many")
	w.must(becomes(fourth, MessageSent, "", "four, by a program"))
	is(fourth, MessageSent, "")
	w.refused(becomes(fourth, MessageSent, "", "again"), "is sent, and cannot become sent")
	w.must(becomes(fourth, MessageWaits, "the quota is reached", ""))
	w.must(becomes(fourth, MessageSent, "", "four, by a program"))
	w.must(becomes(fourth, MessageDelayed, "the server is away", ""))
	w.must(becomes(fourth, MessageDelayed, "the server is still away", ""))
	is(fourth, MessageDelayed, "the server is still away")
	w.must(becomes(fourth, MessageDelivered, "", ""))
	is(fourth, MessageDelivered, "")
	w.refused(becomes(fourth, MessageBounced, "the mailbox is full", ""), "is delivered, and cannot become bounced")
	w.must(becomes(fourth, MessageSpam, "it was marked", ""))
	is(fourth, MessageSpam, "it was marked")
	it := w.item("sto_1")
	if m := it.message(fourth); m.Sent != "four, by a program" || m.Text != "four" || !m.Stood.Equal(at) {
		t.Errorf("what became of it is %+v", m)
	}
	fifth := w.writes("sto_1", "five")
	w.must(w.book.GiveMessage(fifth, "five", satelle))
	w.must(becomes(fifth, MessageSent, "", "five"))
	w.must(becomes(fifth, MessageBounced, "the mailbox is full", ""))
	is(fifth, MessageBounced, "the mailbox is full")
	want = append(want, "written", "given", "waits", "sent", "waits", "sent", "delayed", "delayed", "delivered", "spam", "written", "given", "sent", "bounced")
	if got := w.operations("sto_1"); !slices.Equal(got, want) {
		t.Errorf("the ledger holds %q and not %q", got, want)
	}
}

func TestAMessageThatComesAgainIsNotAddedAgain(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	first := w.receives("sto_1", mail("1", "a word"))
	before := len(w.store.events)
	w.open("host-2")
	if again := w.receives("sto_1", mail("1", "a word, sent again")); again != first || len(w.store.events) != before {
		t.Errorf("message %d came as %d, and %d events were added", first, again, len(w.store.events)-before)
	}
	other := mail("1", "by another way")
	other.Way = "chat"
	w.receives("sto_1", other)
	w.receives("sto_2", mail("1", "to another item"))
	if a, b := len(w.item("sto_1").Messages), len(w.item("sto_2").Messages); a != 2 || b != 1 {
		t.Errorf("the items hold %d and %d messages", a, b)
	}
}

func TestAMessageBringsAClosedRequestToTheStepThatTheWorkflowNames(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	next := smallFlow(t, "two", "message = \"again\"\n"+answered)
	next.Waiting = &Waiting{Min: 1, Max: 1, Last: Duration(time.Hour), Window: Duration(time.Hour)}
	w.applies(next)
	w.refused(w.book.Create("sto_3", Created{Title: "one too many"}, owner), "no new story is taken")

	w.receives("sto_2", mail("1", "to an open one"))
	if it := w.item("sto_2"); it.Step != "first" || it.New() != 1 {
		t.Errorf("an open item is at %s with %d new messages", it.Step, it.New())
	}
	for range 2 {
		w.receives("sto_1", mail("1", "it flickers again"))
	}
	it := w.item("sto_1")
	if it.Ended || it.Step != "again" || it.Version != next.Version() || it.Last.Cause != CauseMessage || it.New() != 0 {
		t.Errorf("the request is at %s of %s, moved by %q, with %d new messages", it.Step, it.Version, it.Last.Cause, it.New())
	}
	if len(w.moves("sto_1")) != 2 || !strings.Contains(it.Last.Reason, "eve@shop.example") {
		t.Errorf("it moved\n%s", w.history("sto_1"))
	}
}

func TestAMessageToAClosedRequestLeavesItThereAsNewWithoutThatStep(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	w.must(w.book.Move("sto_1", "done", "", "", owner))
	is := func(news int) {
		t.Helper()
		if it := w.item("sto_1"); !it.Ended || it.Step != "done" || it.New() != news {
			t.Errorf("the request is at %s with %d new messages, and not %d", it.Step, it.New(), news)
		}
	}
	w.receives("sto_1", mail("1", "thank you"))
	w.receives("sto_1", mail("2", "one more thing"))
	is(2)
	w.writes("sto_1", "what is it?")
	is(0)
	w.receives("sto_1", mail("3", "a second lamp"))
	is(1)
}

func TestAMemberWritesOnlyToARequestThatTheyMayFollow(t *testing.T) {
	t.Parallel()
	w := talked(t, 1, 1)
	w.wishes("req_1", "cy")
	w.wishes("req_2", "ann")
	word := func(id string) Message {
		return Message{From: "somebody else", To: "the factory", Way: "chat", WayID: id, Text: "a word"}
	}
	w.must(w.book.Hear("req_1", word("1"), w.person("cy"), satelle))
	w.must(w.book.Hear("req_1", word("2"), w.person("di"), satelle))
	w.refused(w.book.Hear("req_2", word("3"), w.person("cy"), satelle), "needs the right see")
	w.refused(w.book.Hear("req_1", word("3"), w.person("eve"), satelle), "needs the right ask")
	w.refused(w.book.Hear("req_1", word("1"), w.person("cy"), satelle), "holds this message already")
	var from []string
	for _, m := range w.item("req_1").Messages {
		from = append(from, m.Direction+" "+m.From)
	}
	if want := []string{MessageIn + " cy", MessageIn + " di"}; !slices.Equal(from, want) || len(w.item("req_2").Messages) != 0 {
		t.Errorf("the request holds %q, and not %q", from, want)
	}
}

func TestACarriedMessageIsGivenAndSentTogetherAndOnlyOnce(t *testing.T) {
	t.Parallel()
	w := newLetters(t)
	came := w.receives("sto_1", mail("1", "a word"))
	sent, failed, taken := w.writes("sto_1", "one"), w.writes("sto_1", "two"), w.writes("sto_1", "three")
	w.must(w.book.MessageCarried(sent, "C1:7", "", satelle))
	w.must(w.book.MessageCarried(failed, "", "nobody is there", satelle))
	m, err := w.book.TakeMessage("mail", satelle)
	w.must(err)
	if m.ID != taken {
		t.Errorf("message %d is given out, and not %d, which nothing carried", m.ID, taken)
	}
	for _, message := range []uint64{sent, failed, taken} {
		w.refused(w.book.MessageCarried(message, "C1:8", "", satelle), "was given out or settled before")
	}
	w.refused(w.book.MessageCarried(came, "C1:8", "", satelle), "came in")
	w.refused(w.book.MessageCarried(999, "C1:8", "", satelle), "there is no message 999")
	all := w.item("sto_1").Messages
	if one, two := all[1], all[2]; one.State != MessageSent || one.WayID != "C1:7" || one.Given.IsZero() || two.State != MessageFailed || two.Reason != "nobody is there" {
		t.Errorf("the carried messages are %+v and %+v", one, two)
	}
	if got, want := w.operations("sto_1"), []string{"received", "written", "written", "written", "given", "sent", "failed", "given"}; !slices.Equal(got, want) {
		t.Errorf("the ledger holds %q, and not %q", got, want)
	}
}

func TestAMessageReachesTheServiceThatRaisedTheRequestAlsoAfterItsEnd(t *testing.T) {
	t.Parallel()
	set := smallFlow(t, "one", answered)
	set.Requests = &Requests{Workflow: "small"}
	w := newWorld(t, set)
	w.alerts("sto_1", Alert{Title: "The disk is full", Text: "95 %", Mark: "disk"}, monitor)
	w.alerts("sto_2", Alert{Title: "Which lamp?", Text: "The one in the hall?", Mark: "lamp", Question: true}, monitor)
	reaches := func(text string) {
		t.Helper()
		for _, id := range []string{"sto_1", "sto_2"} {
			n := w.writes(id, text)
			it := w.item(id)
			if m := it.message(n); m == nil || m.To != "monitor" || m.Way != WayService || m.Text != text || m.State != MessageWaits {
				t.Errorf("%q to whoever raised %s is %+v", text, id, m)
			}
		}
	}
	reaches("while it is open")
	for _, id := range []string{"sto_1", "sto_2"} {
		w.must(w.book.Move(id, "done", "", "", owner))
	}
	reaches("after its end")
	w.book = w.keptAndRestored()
	reaches("from a kept state")
	if n := len(w.item("sto_2").Messages); n != 3 {
		t.Errorf("the ended request holds %d messages", n)
	}
	_, err := w.book.WriteMessage("sto_9", "a word", writer)
	w.refused(err, "there is no item sto_9")
}
