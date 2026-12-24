package engine

import (
	"strings"
	"testing"
)

func TestARequestComesToTheNamedWorkflowAndItsLinkIsRaisedOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t, "factory.toml", "[depends]", "[requests]\nworkflow = \"chore\"\n\n[depends]"))
	one, other := w.book, w.another("host-2").Book
	ask := func(book *Book, id, want string, from Origin) {
		t.Helper()
		w.write(id, "story.txt", "a wish\n")
		if got, _, err := book.Request(id, Created{Title: id, Origin: from}, owner); err != nil || got != want {
			t.Errorf("%s from %+v is raised as %q %v, and not %s", id, from, got, err, want)
		}
	}
	const link = "https://mail.example/1"
	w.create("sto_0", Created{Title: "ordinary", Origin: Origin{Source: "mail", Link: link}})
	ask(one, "sto_1", "sto_1", Origin{Source: "mail", Link: link})
	if it := w.item("sto_1"); it.Workflow != "chore" || w.item("sto_0").Workflow != "delivery" {
		t.Errorf("the request comes to %s", it.Workflow)
	}
	ask(other, "sto_2", "sto_1", Origin{Source: " mail", Link: link + "\n"})
	ask(one, "sto_3", "sto_3", Origin{Source: "chat", Link: link})
	ask(one, "sto_4", "sto_4", Origin{Link: link})
	ask(other, "sto_5", "sto_4", Origin{Link: link})
	ask(one, "sto_6", "sto_6", Origin{Source: "mail"})
	ask(one, "sto_7", "sto_7", Origin{Source: "mail"})

	w.must(w.book.Reword("sto_1", Created{Title: "in other words", Origin: Origin{Source: "mail", Name: "ann"}}, owner))
	if got := w.item("sto_1").Origin; got != (Origin{Source: "mail", Name: "ann", Link: link}) {
		t.Errorf("after other words it came from %+v", got)
	}
	w.settle()
	w.must(w.book.Move("sto_1", "cancelled", "", "", owner))
	if !w.item("sto_1").Ended {
		t.Fatal("the request has not ended")
	}
	ask(other, "sto_8", "sto_1", Origin{Source: "mail", Link: link})
}

func TestAFactoryThatNamesNoWorkflowTakesNoRequest(t *testing.T) {
	t.Parallel()
	w := newWorld(t, requests(t))
	before := len(w.store.events)
	_, _, err := w.book.Request("sto_1", Created{Title: "a lamp"}, owner)
	if err == nil || !strings.Contains(err.Error(), "names no workflow for requests") || len(w.store.events) != before {
		t.Errorf("%v, and %d events were written", err, len(w.store.events)-before)
	}
}
