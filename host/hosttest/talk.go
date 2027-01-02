package hosttest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Wishes = `name = "wish"
start = "wait"
[steps.wait]
[steps.weigh]
agent = "coder"
skill = "do"
raises = { workflows = ["small"], most = 3 }
pass = "split"
[steps.split]
command = "split"
raises = { workflows = ["small"], most = 3 }
pass = "given"
[steps.given]
end = true
[[route]]
from = ["wait"]
to = "weigh"
`
	WishRules = "[[workflows.rule]]\nworkflow = \"small\"\n[requests]\nworkflow = \"wish\"\ntalk = { agent = \"adviser\", skill = \"advise\", turns = 9, talks = 9 }\n"
	Adviser   = "[agents.adviser]\nprogram = \"claude\"\nmodel = \"adviser\"\nfamily = \"one\"\nlimit = \"5m\"\n"
	Roster    = "[roles]\nadmin = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\nuser = [\"ask\", \"follow\"]\n[people]\nann = [\"admin\"]\ncy = [\"user\"]\n"
)

func (w *Trial) Wishes(id string, by engine.Actor, text string) {
	w.T.Helper()
	_, _, err := w.Book.Request(id, engine.Created{Title: id, Text: text}, by)
	Must(w.T, err)
}

func (w *Trial) TalkOf(id string) engine.Talked {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	return it.Talk
}

func (w *Trial) TurnsOf(id string) (sessions []string) {
	w.T.Helper()
	events, err := w.Log(id)
	Must(w.T, err)
	for _, e := range events {
		if e.Operation == engine.OpTalkBegun {
			var begun struct{ Session string }
			Must(w.T, json.Unmarshal([]byte(e.Evidence), &begun))
			sessions = append(sessions, begun.Session)
		}
	}
	return sessions
}

func (m *Member) TalkAnswered(id string, n int) engine.Talked {
	m.T.Helper()
	m.Until("the talk about "+id+" has its answer", func() bool { talk := m.TalkOf(id); return len(talk.Lines) == n && talk.Open == 0 })
	return m.TalkOf(id)
}

func ToldTo(t *testing.T, session, what string) string {
	t.Helper()
	return Read(t, filepath.Join(os.Getenv("STAGE"), "sessions"), session+"."+what)
}

var Cy = engine.Actor{Name: "cy", Kind: ledger.KindPerson, Roles: []string{"user"}}

func Advising(t *testing.T) *Member {
	t.Helper()
	m := Alone(t, AgentWork("workflows/wish.toml", Wishes, "workflows/rules.toml", WishRules, "skills/advise.md", "Help them.\n", factory.AgentsFile, Coder+Adviser,
		"scripts/split", "#!/bin/sh\ncp \"$SATELLE_DRAFTS\"/*.toml \"$SATELLE_RAISE\"\n"))
	m.Edit(factory.ConfigFile, "[machine]", Roster+"[machine]")
	m.Put(nil)
	return m
}
