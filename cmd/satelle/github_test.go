package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (s *cloudStandIn) hasGitHub(answer func(cloud.AskGitHub) (cloud.GitHubTold, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gitHub, s.askedGitHub = answer, nil
}

func (s *cloudStandIn) wasAsked() []cloud.AskGitHub {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.askedGitHub)
}

func stoodAs(told cloud.GitHubTold) func(cloud.AskGitHub) (cloud.GitHubTold, error) {
	return func(cloud.AskGitHub) (cloud.GitHubTold, error) { return told, nil }
}

func TestGitHubIsAskedForWhatTheAppliedFilesAndTheGitRemotesName(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	elsewhere := filepath.Join(filepath.Dir(w.factory), "elsewhere")
	w.write(filepath.Join(elsewhere, "text"), "a text\n")
	w.commit(elsewhere, "Another one")
	w.git(w.factory, "remote", "add", "origin", "git@github.com:acme/trial.git")
	w.git(w.child, "remote", "add", "origin", "https://github.com/acme/child.git")
	w.git(elsewhere, "remote", "add", "origin", "https://git.example.com/acme/elsewhere.git")
	names := func(name, more string) {
		t.Helper()
		w.edit("satelle.toml", "[people]", "[repositories."+name+"]\n"+more+"\nbranch = \"main\"\n\n[people]")
	}
	names("barn", "path = \"../barn\"\nurl = \"https://github.com/acme/barn.git\"")
	names("elsewhere", "path = \"../elsewhere\"")
	w.commit(w.factory, "Name more")
	w.ok("apply")
	names("later", "path = \"../later\"\nurl = \"https://github.com/acme/later.git\"")

	server.hasGitHub(stoodAs(cloud.GitHubTold{}))
	w.ok("github", "connect")
	all := []string{"acme/trial", "acme/barn", "acme/child"}
	want := []cloud.AskGitHub{{Factory: "trial", Repositories: all}, {Factory: "trial", Do: cloud.GitHubConnect, Organisation: "acme", Repositories: all}}
	if got := server.wasAsked(); !reflect.DeepEqual(got, want) {
		t.Errorf("the server is asked\n%+v\nand not\n%+v", got, want)
	}
}

func TestWhatStandsAtGitHubIsSaidInWordsAndInJSONAlike(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	w.git(w.factory, "remote", "add", "origin", "https://github.com/acme/trial.git")
	w.git(w.child, "remote", "add", "origin", "https://github.com/acme/child.git")
	server.hasGitHub(stoodAs(cloud.GitHubTold{Connected: true, Organisation: "acme", Repositories: []cloud.GitHubHeld{{Name: "acme/shed"}, {Name: "acme/trial"}},
		Named: []cloud.GitHubNamed{{Name: "acme/trial", Is: cloud.GitHubBelongs}, {Name: "acme/child", Is: cloud.GitHubUnreached}}}))
	before := w.snapshot()
	text, coded := w.prints("", "github"), w.prints("", "github", "--json")
	if text.code != 0 || coded.code != 0 || text.err+coded.err != "" {
		t.Fatalf("they end with %+v and %+v", text, coded)
	}
	var s factory.GitHubStands
	w.must(json.Unmarshal([]byte(coded.out), &s))
	if !s.Connected || s.Organisation != "acme" || s.Factory != "trial" || !strings.Contains(text.out, "trial is connected to acme") {
		t.Errorf("the connection is %+v and\n%s", s, text.out)
	}
	lines := strings.Split(strings.TrimSpace(text.out), "\n")[1:]
	var stands []string
	for i, r := range s.Repositories {
		stands = append(stands, r.Name+" "+r.Is)
		if i < len(lines) {
			w.tells(lines[i], r.Name, r.Is, r.Why, r.Run, r.Open)
		}
	}
	if want := []string{"acme/trial connected", "acme/child missing", "acme/shed not named"}; !slices.Equal(stands, want) || len(lines) != len(want) {
		t.Errorf("it says %q in JSON, and in words\n%s", stands, text.out)
	}
	if w.snapshot() != before {
		t.Error("to ask changed the ledger or the factory")
	}
}

func TestWithoutTheRightToManageGitHubStaysAsItIsAndTheRightIsNamed(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	w.git(w.factory, "remote", "add", "origin", "https://github.com/acme/trial.git")
	changes := [][]string{{"github", "connect"}, {"github", "remove", "acme/trial"}, {"github", "disconnect"}}
	refuses := func(args []string, wants ...string) {
		t.Helper()
		p := w.prints("", args...)
		if p.code != 1 || p.out != "" {
			t.Errorf("%q ends with %d and prints %q", args, p.code, p.out)
		}
		w.tells(p.err, wants...)
	}
	faults := func(status int, text string) {
		server.hasGitHub(func(cloud.AskGitHub) (cloud.GitHubTold, error) {
			return cloud.GitHubTold{}, cloud.Refuse(status, "%s", text)
		})
	}
	faults(http.StatusForbidden, "ann has not got the right manage in the factory trial, and nothing was changed")
	for _, args := range changes {
		refuses(args, "has not got the right manage in the factory trial, and nothing was changed")
	}
	faults(http.StatusNotFound, "no such factory has joined")
	for _, args := range changes {
		refuses(args, "no such factory has joined", "needs the right manage in the factory trial")
	}
	faults(http.StatusNotFound, "there is nothing here")
	refuses(changes[0], server.URL+" is of an earlier release, which has no satelle github")
	server.hasGitHub(func(ask cloud.AskGitHub) (cloud.GitHubTold, error) {
		if ask.Do == "" {
			return cloud.GitHubTold{}, nil
		}
		return cloud.GitHubTold{}, cloud.Refuse(http.StatusConflict, "no factory that ann manages is connected to an installation of acme, and nothing was changed")
	})
	refuses(changes[0], "no factory that ann manages", server.URL+"/f/trial/github")

	server.hasGitHub(stoodAs(cloud.GitHubTold{}))
	w.env = append(w.env, "SATELLE_SESSION=s")
	for _, args := range changes {
		refuses(args, strings.Join(args[:2], " ")+" is refused: this is an agent's session")
	}
	if asked := server.wasAsked(); len(asked) != 0 {
		t.Errorf("for the agent of a step the server is asked %+v", asked)
	}
}
