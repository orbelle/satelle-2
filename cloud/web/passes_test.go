package web_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func (m maker) isPrimeOf(factory string) {
	m.t.Helper()
	if _, err := m.at.Join(m.t.Context(), factory, cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		m.t.Fatal(err)
	}
	if n, err := m.at.Beat(m.t.Context(), factory, cloud.Beat{}); err != nil || !n.Prime {
		m.t.Fatalf("the machine is not prime: %+v %v", n, err)
	}
}

func (m maker) pass(remote string) string {
	m.t.Helper()
	pass, err := m.at.Pass(m.t.Context(), "trial", remote, time.Hour)
	if err != nil || pass == "" {
		m.t.Fatalf("no pass is given: %v", err)
	}
	return pass
}

func (m maker) trades(pass, remote string) (status int, answer string) {
	m.t.Helper()
	var said json.RawMessage
	status = post(m.t, m.server+cloud.PassTokenPath, cloud.RedeemPass{Pass: pass, Remote: remote, Machine: "box"}, &said)
	return status, string(said)
}

func TestAPassGivesWhatAKeyForWorkGivesAndNothingMore(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	events := cloudtest.Ledger(2, "{}")
	if _, err := m.at.Join(t.Context(), "other", events[0], ""); err != nil {
		t.Fatal(err)
	}
	m.works = true
	m.key("remotes", "trial")
	m.isPrimeOf("trial")
	status, answer := m.trades(m.pass("rem_1"), "rem_1")
	var c cloud.Credential
	if err := json.Unmarshal([]byte(answer), &c); err != nil || status != http.StatusOK || !c.Work || c.Factory != "trial" || c.Principal != "ann" || c.Hub != m.at.Hub {
		t.Fatalf("the pass does not sign in for work: %d %v", status, err)
	}
	if _, err := m.at.Beat(t.Context(), "trial", cloud.Beat{Leaves: true}); err != nil {
		t.Fatal(err)
	}
	m.onlyWorks(s, client.SignIn{Server: m.server, Hub: c.Hub, Principal: c.Principal, Token: c.Token}, events)
}

func TestEachRefusalOfAPassSaysTheSameAndThePassIsInNoLog(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	m := newMaker(t, s)
	m.isPrimeOf("trial")
	made := "a-pass-that-was-made-up"
	status, unknown := m.trades(made, "rem_1")
	if status != http.StatusForbidden || !strings.Contains(unknown, "the sign-in was refused") {
		t.Fatalf("a pass that nobody gave: %d %s", status, unknown)
	}
	old := m.pass("rem_1")
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.passes SET expires = clock_timestamp()")
	used, other := m.pass("rem_1"), m.pass("rem_1")
	status, answer := m.trades(used, "rem_1")
	var c cloud.Credential
	if err := json.Unmarshal([]byte(answer), &c); err != nil || status != http.StatusOK {
		t.Fatalf("the pass does not sign in: %d %v", status, err)
	}
	for what, wrong := range map[string][2]string{"was used": {used, "rem_1"}, "is too old": {old, "rem_1"}, "is for another remote": {other, "rem_2"}, "names no remote": {other, ""}} {
		if status, answer := m.trades(wrong[0], wrong[1]); status != http.StatusForbidden || answer != unknown {
			t.Errorf("a pass that %s is answered %d, and not as one that nobody gave", what, status)
		}
	}

	nobody, remote := m.at, m.at
	nobody.Token, remote.Token = "", c.Token
	for what, asks := range map[string]struct {
		at             client.SignIn
		factory, named string
		life           time.Duration
		status         int
	}{
		"a machine that is not signed in":          {nobody, "trial", "rem_1", time.Hour, http.StatusUnauthorized},
		"a machine that is not prime":              {remote, "trial", "rem_1", time.Hour, http.StatusPreconditionFailed},
		"the prime of another factory":             {m.at, "other", "rem_1", time.Hour, http.StatusPreconditionFailed},
		"the prime, for a remote without a name":   {m.at, "trial", "", time.Hour, http.StatusBadRequest},
		"the prime, for a remote whose life ended": {m.at, "trial", "rem_1", 0, http.StatusBadRequest},
	} {
		if pass, err := asks.at.Pass(t.Context(), asks.factory, asks.named, asks.life); client.Status(err) != asks.status || pass != "" {
			t.Errorf("%s asks for a pass: %v", what, err)
		}
		if asks.status == http.StatusBadRequest {
			continue
		}
		if err := asks.at.EndRemote(t.Context(), asks.factory, asks.named); client.Status(err) != asks.status {
			t.Errorf("%s ends a remote: %v", what, err)
		}
		if _, err := asks.at.PassRefused(t.Context(), asks.factory, asks.named); client.Status(err) != asks.status {
			t.Errorf("%s asks whether a pass was refused: %v", what, err)
		}
	}
	if _, err := remote.Head(t.Context(), "trial"); err != nil {
		t.Errorf("one of them ended the sign-in of the remote: %v", err)
	}
	if err := m.at.EndRemote(t.Context(), "trial", "rem_1"); err != nil {
		t.Error(err)
	}
	if _, err := remote.Head(t.Context(), "trial"); client.Status(err) != http.StatusUnauthorized {
		t.Errorf("the next request of a remote that was ended: %v", err)
	}
	said := s.Log.String()
	if !strings.Contains(said, "a sign-in with a pass was refused") {
		t.Errorf("the log does not say that passes were refused:\n%s", said)
	}
	for _, pass := range []string{made, old, used, other} {
		if strings.Contains(said, pass) {
			t.Error("the log holds a pass")
		}
	}
}
