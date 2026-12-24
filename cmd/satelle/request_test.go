package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func (w *world) requested(text string, args ...string) (lines []string, said string) {
	w.t.Helper()
	cmd := w.command(append([]string{"request"}, args...)...)
	cmd.Stdin = strings.NewReader(text)
	var fault bytes.Buffer
	cmd.Stderr = &fault
	out, err := cmd.Output()
	if err != nil {
		w.t.Fatalf("request %q: %v\n%s", args, err, &fault)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"), fault.String()
}

func TestARequestInPlainWordsPrintsItsIDAndItsPage(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[depends]")
	is := func(id, title, text, source, link string) {
		t.Helper()
		var s shown
		w.json(&s, "story", "show", id)
		if s.Title != title || s.Text != text || s.SourceLink != link || source != "" && s.Source != source || s.Workflow != "article" {
			t.Errorf("%s is %+v with the text %q", id, s.row, s.Text)
		}
	}
	lines, said := w.requested("", "The lamp flickers.\nCan somebody look?")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "sto_") || !strings.Contains(said, "it has no page") {
		t.Fatalf("without a server it prints %q and says %q", lines, said)
	}
	is(lines[0], "The lamp flickers.", "The lamp flickers.\nCan somebody look?", "", "")

	w.joined(time.Now().Add(time.Hour))
	const text, link = "\n  Dear all, \r\nthe door creaks.\n\n", "https://mail.example/42"
	lines, _ = w.requested(text, "--source", "mail", "--link", link)
	if len(lines) != 2 || lines[1] != unheard+"/f/trial/stories/"+lines[0] {
		t.Fatalf("it prints %q, and not the ID and the address of its page", lines)
	}
	is(lines[0], "Dear all,", text, "mail", link)
	if out := w.ok("story", "show", lines[0]); !strings.Contains(out, "mail "+link) {
		t.Errorf("story show does not say where it came from:\n%s", out)
	}
	if again, _ := w.requested("other words", "--link", link, "--source", "mail"); again[0] != lines[0] || again[1] != lines[1] {
		t.Errorf("the same link prints %q, and not %q", again, lines)
	}
	titled, _ := w.requested("the door creaks", "--title", "The door")
	is(titled[0], "The door", "the door creaks", "", "")
	if n := len(w.items()); n != 3 {
		t.Errorf("there are %d stories", n)
	}
}

func TestARequestIsRefusedWhereTheFactoryTakesNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	out, err := w.run("request", "The lamp flickers.")
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 1 || !strings.Contains(out, "names no workflow for requests") {
		t.Errorf("it ends with %v and says %q", err, out)
	}
	if n := len(w.items()); n != 0 {
		t.Errorf("there are %d stories", n)
	}
}
