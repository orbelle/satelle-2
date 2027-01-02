package work_test

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestThePrimeTakesACommandOnlyFromAPersonOrAnAgentSession(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGoverned(t)
	for _, c := range []struct {
		command cloud.Command
		may     bool
		session string
	}{
		{cloud.Command{By: "laptop", Kind: ledger.KindPerson, Account: "bo", Session: "s-1"}, true, ""},
		{cloud.Command{By: "claude", Kind: ledger.KindAgent, Account: "bo", Session: "s-1"}, true, "s-1"},
		{cloud.Command{By: "claude", Kind: ledger.KindAgent, Account: "bo", Session: "../s 1"}, true, ""},
		{cloud.Command{By: "satelle", Kind: ledger.KindSatelle, Account: "bo"}, false, ""},
		{cloud.Command{By: "laptop", Account: "bo"}, false, ""},
		{cloud.Command{Kind: ledger.KindPerson, Account: "bo"}, false, ""},
		{cloud.Command{By: "laptop", Kind: ledger.KindPerson}, false, ""},
	} {
		c.command.ID = "cmd_1"
		by, err := w.CallerOf(work.Carried{Command: c.command})
		if may := err == nil; may != c.may {
			t.Errorf("%+v is taken: %v, %v", c.command, may, err)
		}
		if c.may && (by.Name != c.command.By || by.Kind != c.command.Kind || by.SignedIn != "bo" || by.Act != "cmd_1" || by.Session != c.session) {
			t.Errorf("%+v is taken as %+v", c.command, by)
		}
	}
}

func TestThePrimeTakesTheRolesOfACommandFromTheAccountAndNotFromTheUserName(t *testing.T) {
	t.Setenv("SATELLE_SESSION", "s")
	t.Setenv("CLAUDECODE", "1")
	w := hosttest.NewSmall(t)
	at := filepath.Join(w.Root, factory.Folder, "workflows")
	hosttest.Write(t, filepath.Join(at, "letters.toml"), strings.Replace(hosttest.Letters, "start = \"person\"\nmin = 1\n", "start = \"auto\"\nmin = 9\nby = [\"editor\"]\n", 1)+"[[route]]\nfrom = [\"draft\"]\nto = \"bag\"\n")
	hosttest.Write(t, filepath.Join(at, "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n")
	hosttest.Write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"letters\"\n")
	w.ConfigWith(`[roles]
reader = ["see", "change", "answer"]
editor = ["see", "change", "answer"]
writer = ["see", "change", "answer"]
keeper = ["ask", "follow", "see", "change", "answer", "manage"]
[people]
ann = ["reader", "editor", "keeper"]
bo = ["writer"]
cy = ["keeper"]
`)
	w.ApplyNow()
	hosts := []cloud.Host{{ID: 1, Principal: "bo"}, {ID: 2, Principal: "founder", Manages: true}, {ID: 3, Principal: "cy", Manages: true}}
	from := func(name, account string, host int64, head uint64) (factory.Caller, error) {
		return w.CallerOf(work.Carried{Command: cloud.Command{ID: "cmd_" + rand.Text(), By: name, Kind: ledger.KindPerson, Account: account, Host: host}, Hosts: hosts, Head: cloud.Head{Sequence: head}})
	}
	acts := func(id, name, account string) map[string]error {
		t.Helper()
		by := func() engine.Actor {
			by, err := from(name, account, 1, 0)
			hosttest.Must(t, err)
			return by.Actor
		}
		for _, one := range []string{"moved", "judged", "queued"} {
			hosttest.Must(t, w.Book.Create(id+one, engine.Created{Title: "a letter", Repository: "child", Revision: engine.Revision{ID: "one", Change: "same"}}, hosttest.Ann))
		}
		hosttest.Must(t, w.Book.Move(id+"queued", "bag", "", "it is ready", hosttest.Ann))
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		judged := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id+"judged" && a.Gate == "liked" })
		if judged < 0 {
			t.Fatalf("no gate waits: %+v", due)
		}
		hosttest.Must(t, w.Book.Do(due[judged], factory.Satelle, "host-1"))
		_, started := w.Start("post", by())
		return map[string]error{
			"the route": w.Book.Move(id+"moved", "burnt", "", "not needed", by()),
			"the gate":  w.Answer(id+"judged", "liked", true, "", by()),
			"the queue": started,
		}
	}
	for what, err := range acts("sto_a", "ann", "bo") {
		if err == nil {
			t.Errorf("%s is open to the user name of somebody with the role, whose account has not got it", what)
		}
	}
	for what, err := range acts("sto_b", "bo", "ann") {
		if err != nil {
			t.Errorf("%s is closed to an account with the role: %v", what, err)
		}
	}

	manages := func(name, account string, host int64) error {
		t.Helper()
		by, err := from(name, account, host, uint64(len((&hosttest.Member{Trial: w}).Events0())))
		hosttest.Must(t, err)
		w.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.May(by.Actor, engine.RightManage) })
		return err
	}
	hosttest.Must(t, manages("laptop", "founder", 2))
	hosttest.Must(t, manages("laptop", "cy", 3))
	if manages("founder", "bo", 1) == nil || manages("ann", "bo", 1) == nil {
		t.Error("a user name gives the right to manage")
	}
	if _, err := from("laptop", "founder", 2, 0); !errors.As(err, new(work.NotYet)) {
		t.Errorf("before the server has what was applied, whoever made the factory is judged: %v", err)
	}
	before := uint64(len((&hosttest.Member{Trial: w}).Events0()))
	w.Edit(factory.ConfigFile, "cy = [\"keeper\"]\n", "")
	w.Hand("Take cy out")
	w.ApplyNow()
	if _, err := from("laptop", "cy", 3, before); !errors.As(err, new(work.NotYet)) {
		t.Errorf("a right that the server gave before the apply still counts: %v", err)
	}
	if hosts[2].Manages = false; manages("laptop", "cy", 3) == nil {
		t.Error("somebody whom the apply took out manages the factory from another machine")
	}
}
