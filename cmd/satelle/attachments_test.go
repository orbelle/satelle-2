package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (s *cloudStandIn) holdsContent(name, content string) ledger.Attachment {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := sha256.Sum256([]byte(content))
	a := ledger.Attachment{Name: name, Type: "image/png", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
	s.contents[a.SHA256] = content
	return a
}

func (w *world) toldWith(id string, with ...ledger.Attachment) (message string) {
	w.t.Helper()
	w.grow(func(g *grown, b *engine.Book) {
		n, err := b.TellWith(id, "Look at it", with, g.by)
		w.must(err)
		message = fmt.Sprint(n)
	})
	return message
}

func TestTheLogAndTheStatusNameWhatWasAddedAndThatItWasTakenAway(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t, "satelle.toml", "[people]", "[people]\neve = [\"owner\"]"), newCloud(t)
	door, gate, wall := server.holdsContent("the door.png", "a door"), server.holdsContent("the gate.png", "a gate"), server.holdsContent("the wall.png", "a wall")
	id := w.story("Part asked", "a text")
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	action := w.ok("ask", id, file)
	var answer, asked string
	w.grow(func(g *grown, b *engine.Book) {
		var n uint64
		_, err := fmt.Sscan(action, &n)
		w.must(err)
		w.must(b.ReplyWith(n, engine.ReplyDone, "7", []ledger.Attachment{door}, g.by))
		answer = fmt.Sprint(g.events[len(g.events)-1].Sequence)
		w.must(b.Create("sto_asked", engine.Created{Title: "A wall", Repository: "child", Attachments: []ledger.Attachment{wall}}, g.by))
		asked = fmt.Sprint(g.events[len(g.events)-1].Sequence)
	})
	message := w.toldWith(id, gate)
	w.logs(id, `with attachment "the door.png", image/png, 6 bytes`, `with attachment "the gate.png", image/png, 6 bytes`)
	w.logs("sto_asked", `with attachment "the wall.png", image/png, 6 bytes`)
	w.tells(w.ok("status"), `attachment "the door.png", image/png, 6 bytes, with answer `+answer+" from ", `attachment "the gate.png", image/png, 6 bytes, with message `+message+" from ",
		`attachment "the wall.png", image/png, 6 bytes, with request `+asked+" from ")
	if list := between(w.ok("status"), "\nmessages to the orchestrator\n", "\n\n"); !strings.Contains(list, `"the gate.png"`) || strings.Contains(list, `"the door.png"`) {
		t.Errorf("beside the message stands\n%s", list)
	}
	w.grow(func(g *grown, b *engine.Book) {
		var n uint64
		_, err := fmt.Sscan(message, &n)
		w.must(err)
		w.must(b.Detach(id, n, gate.Name, engine.Actor{Name: "eve", Kind: ledger.KindPerson, Roles: []string{"owner"}}))
	})
	w.inOrder(w.ok("log", id), `with attachment "the gate.png"`, "eve", "attachment.removed", `"the gate.png" of `+message)
	w.tells(w.ok("status"), `with message `+message+" from ", ", taken away by eve")
	for _, a := range w.status().Attached {
		if a.Item == id && (len(a.Attached) != 2 || a.Attached[0].Away != nil || a.Attached[1].Away == nil || a.Attached[1].SHA256 != gate.SHA256) {
			t.Errorf("as JSON it lists %+v", a)
		}
	}
}

func TestOnlyWhoMaySeeAStoryWritesItsAttachmentToAFile(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t, "satelle.toml", "[people]", `[roles]
user = ["ask", "follow"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]

[people]
boss = ["admin"]`, "satelle.toml", `["owner", "editor"]`, `["user"]`), newCloud(t)
	person := w.env
	session := append(slices.Clone(person), "CLAUDECODE=1")
	own := w.story("Mine", "a text")
	w.env = session
	other := w.story("Theirs", "a text")
	w.env = person
	door := server.holdsContent("the door.png", "\x89PNG\x00 a door")
	mine, theirs := w.toldWith(own, door), w.toldWith(other, door)
	to := func(name string) string { return filepath.Join(w.stage, name) }
	w.refused("has joined no server", "attachment", mine, door.Name, to("early.png"))
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")

	writes := func(number, name string) {
		t.Helper()
		w.ok("attachment", number, door.Name, to(name))
		data, err := os.ReadFile(to(name))
		info, _ := os.Stat(to(name))
		if err != nil || string(data) != "\x89PNG\x00 a door" || info.Mode().Perm() != 0o600 {
			t.Errorf("%s holds %q: %v", name, data, err)
		}
	}
	writes(mine, "mine.png")
	w.refused("this needs the right see", "attachment", theirs, door.Name, to("theirs.png"))
	w.env = session
	writes(theirs, "orchestrator.png")
	w.env = append(slices.Clone(person), "SATELLE_SESSION=one", "SATELLE_ITEM="+own)
	w.refused("this is an agent's session", "attachment", mine, door.Name, to("agent.png"))
	w.env = person

	w.refused("is already here", "attachment", mine, door.Name, to("mine.png"))
	w.refused(`no attachment "the gate.png" came with `+mine, "attachment", mine, "the gate.png", to("gate.png"))
	w.refused("holds no event 99999", "attachment", "99999", door.Name, to("none.png"))
	w.refused("satelle COMMAND", "attachment", "soon", door.Name, to("soon.png"))
	server.mu.Lock()
	server.contents[door.SHA256] = "\x89PNG\x00 a gate"
	server.mu.Unlock()
	w.refused("not the one that the ledger recorded", "attachment", mine, door.Name, to("other.png"))
	written, err := filepath.Glob(to("*.png"))
	w.must(err)
	if !slices.Equal(written, []string{to("mine.png"), to("orchestrator.png")}) {
		t.Errorf("the files are %q", written)
	}
}
