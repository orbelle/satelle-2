package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAPersonAnswersARequestAndReadsWhatWasSaid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("workflows/wish.toml"), "name = \"wish\"\nstart = \"wished\"\n[steps.wished]\n[steps.granted]\nend = true\n[[route]]\nfrom = [\"wished\"]\nto = \"granted\"\n")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"wish\"\nworkflow = \"wish\"\n\n[depends]")
	w.commit(w.factory, "Wishes")
	w.ok("apply")
	id := w.story("A lamp", "The lamp flickers.", `category = "wish"`)
	w.refused("names nobody outside to answer", "message", "write", id, "Which lamp?")

	receive := func(way string, rest ...string) string {
		t.Helper()
		return w.ok(append([]string{"message", "receive", id, "--way", "mail", "--id", way, "--from", "eve@shop.example"}, rest...)...)
	}
	first := receive("m-1", "The one\nin the hall\x1b[2J")
	if again := receive("m-1", "The one"); again != first {
		t.Errorf("the same message is %s and then %s", first, again)
	}
	write := w.command("message", "write", id)
	write.Stdin = strings.NewReader("Is it old?\n")
	out, err := write.Output()
	w.must(err)
	answer := strings.TrimSpace(string(out))
	lost := w.ok("message", "write", id, "Are you there?")

	var taken engine.Taken
	w.must(json.Unmarshal([]byte(w.ok("message", "take", "mail")), &taken))
	if taken.Item != id || strconv.FormatUint(taken.ID, 10) != answer || taken.To != "eve@shop.example" || taken.Text != "Is it old?\n" {
		t.Errorf("this was given out: %+v", taken)
	}
	w.ok("message", "sent", answer, "--id", "m-2")
	w.ok("message", "delivered", answer)
	w.ok("message", "take", "mail")
	w.ok("message", "failed", lost, "no", "such", "address")
	if out := w.ok("message", "take", "mail"); out != "" {
		t.Errorf("a third message is given out: %s", out)
	}
	w.ok("move", id, "granted")
	last := receive("m-3", "--to", "house@shop.example", "Thank you")

	inOrder := func(what, text string, parts ...string) {
		t.Helper()
		rest := text
		for _, part := range parts {
			_, after, found := strings.Cut(rest, part)
			if !found {
				t.Fatalf("%s does not hold %q in its place:\n%s", what, part, text)
			}
			rest = after
		}
	}
	show := w.ok("story", "show", id)
	_, messages, _ := strings.Cut(show, "\nmessages\n")
	messages, _, _ = strings.Cut(messages, "\nledger\n")
	inOrder("story show", messages, first+" ", "in from eve@shop.example to trial by mail", "The one", "in the hall",
		answer+" ", "to eve@shop.example by mail, delivered", "Is it old?",
		lost+" ", "failed: no such address", "Are you there?", last+" ", "in from eve@shop.example to house@shop.example by mail", "Thank you")
	log := w.ok("log", id)
	inOrder("log", log, "message.received by mail from eve@shop.example to trial", "The one", "message.written by mail from ", "to eve@shop.example", "Is it old?",
		"message.written", "Are you there?", "message.given "+answer, "message.sent "+answer, "message.delivered "+answer,
		"message.given "+lost, "message.failed "+lost, "no such address", "message.received", "Thank you")
	if strings.Contains(show+log, "\x1b") {
		t.Error("a message sends the terminal a control character")
	}

	var said shown
	w.json(&said, "story", "show", id)
	if len(said.Messages) != 4 || said.Messages[1].State != engine.MessageDelivered || said.Messages[1].WayID != "m-2" || said.Messages[3].Text != "Thank you" {
		t.Errorf("as JSON it has %+v", said.Messages)
	}
	if got := w.items()[id]; got.NewMessages != 1 || !got.Ended {
		t.Errorf("the closed request is listed as %+v", got)
	}
	inOrder("story ls", w.ok("story", "ls"), id, "new messages: 1")
	inOrder("status", w.ok("status"), "\nnew messages\n", id, "1 new, the last from eve@shop.example by mail")
	w.ok("message", "write", id, "You are welcome")
	if s := w.status(); len(s.Messages) != 0 {
		t.Errorf("an answered message is still new: %+v", s.Messages)
	}
}
