package integration

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheOrchestratorAsksAnotherFactoryAndReadsItsAnswerAtItsNextTurn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	north, key := w.watched()
	m := w.machine("desk", w.newer)
	at := filepath.Join(m.home, "north.key")
	writeFile(t, at, key+"\n")
	m.makeFactory("south", map[string]string{
		"satelle.toml": settings("south", "") + fmt.Sprintf("[secrets.NORTH]\ncommand = \"key\"\n[factories.north]\naddress = %q\nsecret = \"NORTH\"\n", w.server),
		"scripts/key":  fmt.Sprintf("#!/bin/sh\ncat '%s'\n", at),
	})
	m.works()
	session := *m
	session.env = append(slices.Clone(m.env), "CLAUDECODE=1")
	question := session.ok("message", "ask", "north", "Which lamp is on?\nWe need it for the hall.")
	request := ""
	w.await("the question is a request of the other factory", func() bool {
		for _, s := range north.stories() {
			request = s.ID
		}
		return request != ""
	})
	if out := north.ok("story", "show", request); !regexp.MustCompile(`(?m)^ *question +with the mark que_`).MatchString(out) || !strings.Contains(out, "We need it for the hall.") {
		t.Errorf("the other factory shows\n%s", out)
	}
	north.ok("message", "write", request, "The one in the hall")
	var answer []string
	w.await("status lists the answer", func() bool {
		answer = regexp.MustCompile(`(?m)^ *(\d+) +north +Which lamp is on\? +The one in the hall`).FindStringSubmatch(session.ok("status"))
		return answer != nil
	})
	if said := session.ok("brief"); !strings.Contains(said, "- "+answer[1]+" from factory north to question "+question+", Which lamp is on?: The one in the hall") {
		t.Errorf("the brief does not name the answer:\n%s", said)
	}
	session.ok("message", "read", answer[1])
	if said := session.ok("status") + session.ok("brief"); strings.Contains(said, "The one in the hall") {
		t.Errorf("an answer that was read is listed:\n%s", said)
	}
	log := m.ok("log")
	if !regexp.MustCompile(`claude .*asked factory north`).MatchString(log) || !strings.Contains(log, "The one in the hall") || strings.Contains(log, key) {
		t.Errorf("the log lacks the question or the answer, or holds the key:\n%s", log)
	}
	if all := north.stories(); len(all) != 1 {
		t.Errorf("one question made the requests %+v", all)
	}
}
