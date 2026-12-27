package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) inOrder(text string, parts ...string) {
	w.t.Helper()
	rest := text
	for _, part := range parts {
		_, after, found := strings.Cut(rest, part)
		if !found {
			w.t.Fatalf("%q is not in its place in:\n%s", part, text)
		}
		rest = after
	}
}

func between(text, from, to string) string {
	_, rest, _ := strings.Cut(text, from)
	part, _, _ := strings.Cut(rest, to)
	return part
}

func newWishes(t *testing.T) (w *world, session []string) {
	t.Helper()
	w = newWorld(t)
	w.write(w.path("workflows/wish.toml"), "name = \"wish\"\nstart = \"wished\"\n[steps.wished]\n[steps.granted]\nend = true\n[[route]]\nfrom = [\"wished\"]\nto = \"granted\"\n")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"wish\"\nworkflow = \"wish\"\n\n[depends]")
	w.commit(w.factory, "Wishes")
	w.ok("apply")
	return w, append(slices.Clone(w.env), "CLAUDECODE=1")
}

func TestStatusListsTheUnansweredMessagesOldestFirstWithTheirStory(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	open, ended := w.story("Still open", "a text"), w.story("Long over", "a text", `category = "wish"`)
	w.ok("move", ended, "granted", "not needed")
	if out := w.ok("status"); strings.Contains(out, "messages to the orchestrator") {
		t.Errorf("without a message status says\n%s", out)
	}
	first := w.ok("message", "tell", ended, "Bring it back")
	second := w.ok("message", "tell", open, "Hold it\nfor a day\x1b[2J")
	third := w.ok("message", "tell", ended, "Or not")
	person := w.env
	w.env = session
	for _, id := range []string{open, ended} {
		w.ok("message", "tell", id, "Mind the margin")
	}
	w.env = person
	out := w.ok("status")
	list := between(out, "\nmessages to the orchestrator\n", "\n\n")
	w.inOrder(list, first+" ", ended, "granted", "Long over", "Bring it back", second+" ", open, "Still open", "Hold it for a day", third+" ", "Or not")
	if strings.Contains(list, "Mind the margin") {
		t.Errorf("a note of the orchestrator waits for the orchestrator:\n%s", list)
	}
	if strings.Contains(out, "\x1b") {
		t.Error("a message sends the terminal a control character")
	}
	s := w.status()
	if len(s.Wishes) != 3 || s.Wishes[0].Item != ended || s.Wishes[0].Text != "Bring it back" || s.Wishes[1].Item != open || s.Wishes[1].Title != "Still open" {
		t.Errorf("as JSON it lists %+v", s.Wishes)
	}
	w.env = session
	w.ok("message", "answer", first, "It is back")
	w.ok("message", "decline", second, "--affects", "the release", "It is under way")
	list = between(w.ok("status"), "\nmessages to the orchestrator\n", "\n\n")
	if !strings.Contains(list, "Or not") || strings.Contains(list, "Bring it back") || strings.Contains(list, "Hold it") {
		t.Errorf("after an answer and a refusal it lists\n%s", list)
	}
}

func TestTheLedgerLeadsFromAMessageToWhatWasDoneForIt(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	wished, other := w.story("Wished", "a text", `category = "wish"`), w.story("Other", "a text")
	message := w.ok("message", "tell", wished, "Cancel it")
	refused := w.ok("message", "tell", wished, "And the other")
	w.env = session
	w.ok("hold", other, "--for", message, "it", "waits", "for", "the", "same")
	w.ok("move", wished, "granted", "--for", message, "as", "asked")
	w.ok("message", "answer", message, "It is cancelled, and the other waits")
	w.inOrder(w.ok("log", wished), "message.told", "Cancel it", "claude", "moved to granted for message "+message, "as asked",
		"claude", "message.answered "+message, "It is cancelled, and the other waits")
	w.inOrder(w.ok("log", other), "claude", "paused for message "+message, "it waits for the same")
	w.ok("message", "decline", refused, "--affects", wished, "one is enough")
	w.refused("was declined by claude", "unhold", other, "--for", refused)
	w.refused("there is no message 1 to the orchestrator", "unhold", other, "--for", "1")
	w.refused("satelle COMMAND", "unhold", other, "--for", "soon")
	if s := w.status(); !only(s.OnHold, other) {
		t.Errorf("what was refused took the hold off: %+v", s.OnHold)
	}
}

func TestTheOrchestratorDeclinesAMessageWithWhatElseItWouldAffect(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	id := w.story("Wished", "a text")
	message := w.ok("message", "tell", id, "Cancel it")
	w.env = session
	w.refused("satelle COMMAND", "message", "decline", message, "It", "is", "needed", "now")
	w.refused("one line", "message", "decline", message, "--affects", "a\nb", "It is needed")
	w.ok("message", "decline", message, "--affects", "sto_7 waits for it", "It", "is", "needed")
	w.inOrder(w.ok("log", id), "message.declined "+message, "It is needed", "what else would be affected: sto_7 waits for it")
	w.inOrder(between(w.ok("story", "show", id), "\nmessages to the orchestrator\n", "\nledger\n"), message+" ", "declined", "Cancel it",
		"declined ", "by claude", "It is needed", "what else would be affected: sto_7 waits for it")
}

func TestAStoryShowsItsMessagesAndAnswersInOrder(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	person := w.env
	id := w.story("Wished", "a text")
	tell := w.command("message", "tell", id)
	tell.Stdin = strings.NewReader("Hold it\nfor a day\n")
	out, err := tell.Output()
	w.must(err)
	first := strings.TrimSpace(string(out))
	w.env = session
	w.ok("message", "answer", first, "It is held")
	w.refused("was answered by claude, and a new message can follow it", "message", "answer", first, "Again")
	w.env = person
	second := w.ok("message", "tell", id, "One more day")
	w.inOrder(between(w.ok("story", "show", id), "\nmessages to the orchestrator\n", "\nledger\n"), first+" ", "answered", "      Hold it\n      for a day\n",
		"answered ", "by claude", "It is held", second+" ", "open", "One more day")
	var said shown
	w.json(&said, "story", "show", id)
	if len(said.Wishes) != 2 || said.Wishes[0].Answer != "It is held" || said.Wishes[1].State != engine.WishOpen {
		t.Errorf("as JSON it has %+v", said.Wishes)
	}
}

func TestAStoryShowsANoteOfTheOrchestratorWithItsWriterAndTime(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	id := w.story("Wished", "a text")
	message := w.ok("message", "tell", id, "Hold it")
	w.env = session
	note := w.ok("message", "tell", id, "Mind the margin")
	var said shown
	w.json(&said, "story", "show", id)
	if len(said.Wishes) != 2 || said.Wishes[1].State != engine.WishNote {
		t.Fatalf("as JSON it has %+v", said.Wishes)
	}
	out := w.ok("story", "show", id)
	notes := between(out, "\nnotes of the orchestrator for the agent\n", "\n\n")
	if want := "  " + note + "  " + clock(said.Wishes[1].At) + "  from claude\n      Mind the margin"; notes != want {
		t.Errorf("the notes are\n%s\nand not\n%s", notes, want)
	}
	asked := between(out, "\nmessages to the orchestrator\n", "\nledger\n")
	w.inOrder(asked, message+" ", "open", "Hold it")
	if strings.Contains(asked, "Mind the margin") {
		t.Errorf("the note is among the messages to the orchestrator:\n%s", asked)
	}
}

func TestAStoryShowsWhatAReviewCouldNotCheckUntilItIsAnswered(t *testing.T) {
	t.Parallel()
	w, session := newWishes(t)
	id := w.story("Long over", "a text", `category = "wish"`)
	w.ok("move", id, "granted", "it is there")
	f, err := host.Open(w.factory)
	w.must(err)
	reviewer := engine.Actor{Name: "reviewer", Kind: ledger.KindAgent}
	for kind, text := range map[string]string{engine.FindingFound: "AC1 has no test", engine.FindingUnchecked: "no disk to try it on"} {
		w.must(f.Book.Note(engine.OpFinding, id, engine.Finding{Kind: kind, Text: text, Agent: "reviewer", Gate: "plan-review"}, reviewer))
	}
	w.must(f.Close())
	section := func() string {
		return between(w.ok("story", "show", id), "\ncould not be checked\n", "\n\n")
	}
	var said shown
	w.json(&said, "story", "show", id)
	if len(said.Unchecked) != 1 || said.Unchecked[0].State != engine.EntryOpen {
		t.Fatalf("as JSON it has %+v", said.Unchecked)
	}
	number := fmt.Sprint(said.Unchecked[0].ID)
	open := section()
	w.inOrder(open, number+" ", "at gate plan-review by reviewer", "no disk to try it on", "open")
	if strings.Contains(open, "AC1 has no test") {
		t.Errorf("what was found is among what could not be checked:\n%s", open)
	}
	w.env = session
	w.refused("satelle COMMAND", "finding", "settle", "soon", "it holds")
	w.ok("finding", "settle", number, "it holds on a disk")
	answered := section()
	w.inOrder(answered, number+" ", "no disk to try it on", "answered ", "by claude", "it holds on a disk")
	if strings.Contains(answered, "open") {
		t.Errorf("an answered entry is still open:\n%s", answered)
	}
	said = shown{}
	w.json(&said, "story", "show", id)
	if len(said.Unchecked) != 1 || said.Unchecked[0].State != engine.EntryAnswered || said.Unchecked[0].Answer != "it holds on a disk" || said.Unchecked[0].By != "claude" || said.Step != "granted" {
		t.Errorf("as JSON it is at %s with %+v", said.Step, said.Unchecked)
	}
	w.inOrder(w.ok("log", id), "claude", "answered entry "+number, "it holds on a disk")
}
