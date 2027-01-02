package main

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s *cloudStandIn) hasInvitations(answer func(cloud.AskInvitations) (cloud.InvitationsTold, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invites = answer
}

var onInvitations = [][]string{{"invitation", "new", "bo@example.com", "bo", "--role", "user"}, {"invitation", "again", "7"}, {"invitation", "withdraw", "7"}, {"invitation", "ls"}}

func TestAnInvitationThatIsNotMailedIsSaidToBeSo(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	const link = "https://satelle.example/invitation/a-secret"
	var listed error
	server.hasInvitations(func(ask cloud.AskInvitations) (cloud.InvitationsTold, error) {
		if ask.Do == cloud.InvitationInvite {
			return cloud.InvitationsTold{Link: link}, nil
		}
		return cloud.InvitationsTold{Invitations: []cloud.InvitationTold{{ID: 6, Name: "cy", Mail: "sent"}, {ID: 7, Name: "bo", Mail: "not mailed", Expires: time.Now()}}}, listed
	})
	p := w.prints("", onInvitations[0]...)
	if w.tells(p.out, link, "it is not mailed"); p.code != 0 || p.err != "" {
		t.Errorf("it ends with %d and says %q", p.code, p.err)
	}
	listed = cloud.Refuse(http.StatusServiceUnavailable, "the database rests")
	p = w.prints("", onInvitations[0]...)
	w.tells(p.out, link)
	if w.tells(p.err, "the invitation is made, and whether it is mailed is not known", "the database rests"); p.code != 1 {
		t.Errorf("without the list it ends with %d", p.code)
	}
}

func TestInvitationSaysThatAServerWithoutTheCallHasToBeUpdated(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	for _, args := range onInvitations {
		if p := w.prints("", args...); p != (ending{"", "satelle: the server at " + server.URL + " does not know satelle invitation yet, and has to be updated\n", 1}) {
			t.Errorf("%q ends with %+v", args, p)
		}
	}
}

func TestTheAgentOfAStepChangesNoInvitation(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	var asked []string
	server.hasInvitations(func(ask cloud.AskInvitations) (cloud.InvitationsTold, error) {
		asked = append(asked, ask.Do)
		return cloud.InvitationsTold{Invitations: []cloud.InvitationTold{}}, nil
	})
	w.env = append(w.env, "SATELLE_SESSION=s")
	for _, args := range onInvitations[:3] {
		w.refused("is refused: this is an agent's session", args...)
	}
	w.ok("invitation", "ls")
	if !slices.Equal(asked, []string{""}) {
		t.Errorf("the server is asked for %q", asked)
	}
}
