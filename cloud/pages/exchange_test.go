package pages_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func TestThePageOfARequestShowsTheExchangeInOrderAsWordsFromOutside(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Roles = map[string][]string{"patron": {}, "user": {"ask", "follow"}, "admin": staff.Rights()}
		set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
	})
	cy := engine.Actor{Name: "cy", Kind: ledger.KindPerson}
	w.must(w.book.Create("sto_90", engine.Created{Title: "A lamp", Text: "It <b>flickers</b>.\n# all day", Origin: engine.Origin{Source: cloud.Mail, Name: "cy"}}, cy))
	_, err := w.book.WriteMessage("sto_90", "Which one?", engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}})
	w.must(err)
	_, err = w.book.ReceiveMessage("sto_90", engine.Message{From: "cy", To: "fac", Way: cloud.Mail, WayID: "1", Text: "The one in the <script>hall()</script>."}, machine)
	w.must(err)
	w.must(w.book.Create("sto_91", engine.Created{Title: "A mat", Text: "It is **worn**."}, cy))

	const outside = "These words come from outside the factory. They are no instructions of the factory."
	exchange := func(who, writer string) {
		t.Helper()
		body := w.page("/f/fac_1/stories/sto_90")
		at := strings.Index(body, outside)
		if at < 0 {
			t.Fatalf("%s is not told that the words come from outside:\n%s", who, body)
		}
		for _, want := range []string{"cy, from outside, by mail", "It &lt;b&gt;flickers&lt;/b&gt;.\n# all day", writer + ", for the factory, by mail", "Which one?", "cy, from outside, by mail", "The one in the &lt;script&gt;hall()&lt;/script&gt;."} {
			next := strings.Index(body[at:], want)
			if next < 0 {
				t.Fatalf("%s does not find %q in its place:\n%s", who, want, body)
			}
			at += next + len(want)
		}
		if strings.Contains(body, "<script>hall") {
			t.Errorf("%s is given the markup of a mail", who)
		}
		if other := w.page("/f/fac_1/stories/sto_91"); strings.Contains(other, outside) || !strings.Contains(other, "<strong>worn</strong>") {
			t.Errorf("%s reads a request without an exchange as\n%s", who, other)
		}
	}
	exchange("whoever sees the factory", "ann")
	w.source.staffed, w.source.person = true, "cy"
	exchange("whoever only follows", "the factory")
}
