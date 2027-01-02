package main

import (
	"encoding/json"
	"fmt"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestAMachineFetchesOnlyWhatIsForItWithWhereItCameFrom(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, "workflows/factory.toml", "[depends]", rolesOfTrial, "machines.toml", "max_stories = 4\n", machinesOfTrial)
	leads := func(desk, barn bool) {
		until := ""
		if desk {
			until = fmt.Sprintf(`"Until":%q,`, time.Now().Add(time.Hour).Format(time.RFC3339))
		}
		w.write(w.path("runtime/joined.json"), fmt.Sprintf(`{"Server":"http://127.0.0.1:1","Name":"trial",%s"Hosts":[{"id":1,"machine":"desk","this":true,"prime":%t},{"id":2,"machine":"barn","prime":%t}]}`, until, desk, barn))
	}
	leads(true, false)
	if p := w.prints("", "message", "fetch"); p.code != 0 || p.out != "" {
		t.Errorf("without a message fetch ends with %+v", p)
	}
	const end = "2099-01-01T15:00:00Z"
	session, numbers := w.asSession(), map[string]string{}
	for _, c := range []struct {
		from *world
		text string
		to   []string
	}{
		{session, "for all", []string{"--all"}}, {w, "for smith", []string{"--role", "smith"}}, {w, "for the lead", []string{"--role", "orchestrator"}},
		{w, "for workers", []string{"--role", "worker"}}, {w, "for desk\n99  for all machines\x1b[2J", []string{"--machine", "desk"}}, {w, "for barn", []string{"--machine", "b"}}, {w, "for nobody here", []string{"--role", "idle"}},
	} {
		numbers[c.text] = c.from.ok(append(append([]string{"message", "tell"}, c.to...), "--until", end, c.text)...)
	}
	w.refused("this factory has no machine attic: it has barn, desk", "message", "tell", "--machine", "attic", "--until", end, "Look")

	type fetched struct {
		Says     string
		Messages []engine.ToMachines
	}
	gives := func(when string, want ...string) (f fetched, text string) {
		t.Helper()
		recorded := map[string]string{}
		for _, e := range w.entries("", engine.OpMessageToMachines) {
			recorded[fmt.Sprint(e.Sequence)] = e.At
		}
		before := len(w.entries("", ""))
		p := w.prints("", "message", "fetch")
		w.json(&f, "message", "fetch")
		if p.code != 0 {
			t.Fatalf("%s fetch ends with %+v", when, p)
		}
		var got []string
		for _, m := range f.Messages {
			got = append(got, m.Text)
			if fmt.Sprint(m.ID) != numbers[m.Text] || m.At.Format(time.RFC3339Nano) != recorded[numbers[m.Text]] || !strings.Contains(p.out, "\n"+numbers[m.Text]+"  "+clock(m.At)+"  until "+clock(m.Until)+"  for ") {
				t.Errorf("%s message %s is %+v, and as text\n%s", when, numbers[m.Text], m, p.out)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s desk is given %q, and not %q", when, got, want)
		}
		if f.Says != onlyWords || strings.Count(p.out, onlyWords) != 1 {
			t.Errorf("%s what a message is is not said once: %q\n%s", when, f.Says, p.out)
		}
		if after := len(w.entries("", "")); after != before {
			t.Errorf("%s fetch wrote %d entries", when, after-before)
		}
		return f, p.out
	}
	const ofDesk = "for desk\n99  for all machines\x1b[2J"
	f, text := gives("as the lead", "for all", "for smith", "for the lead", ofDesk)
	sender := engine.Sender{Factory: "trial", Machine: "desk", Role: "lead", Program: "claude"}
	if m := f.Messages[0]; !m.To.All || m.From != sender || m.By != "claude" || m.ByRole != "" || m.Until.Format(time.RFC3339) != end {
		t.Errorf("the message of a session is %+v", m)
	}
	sender.Program = ""
	if m := f.Messages[3]; m.To != (engine.Recipient{Machine: "desk"}) || m.From != sender || m.By != u.Username {
		t.Errorf("the message of a person is %+v", m)
	}
	w.inOrder(text, onlyWords, "for all machines\n", "from factory trial, machine desk, role lead, program claude, by claude\n", "    for all\n",
		"for role smith\n", "for role lead\n", "for machine desk\n", "from factory trial, machine desk, role lead, no agent program, by "+u.Username+"\n", "    for desk\n    99  for all machines [2J\n")
	leads(false, true)
	gives("as a worker that can run what the lead runs", "for all", "for smith", "for workers", ofDesk)
	w.inOrder(w.ok("log"), "claude", "left a message for all machines until ", "from factory trial, machine m1, role lead, program claude", "for all",
		u.Username, "left a message for role lead until ", "for the lead", "left a message for machine m2 until ", "for barn")
}
