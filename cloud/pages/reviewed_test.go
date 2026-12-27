package pages_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const wrote = "What the reviews wrote"

func (w *world) judging(id string) {
	w.t.Helper()
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.People = map[string][]string{"ann": {"patron"}}
	critic := set.Gates["critic"]
	critic.Satelle = true
	set.Gates["critic"] = critic
	_, err = w.book.Apply(set, patron)
	w.must(err)
	w.create(id, engine.Created{Title: "Ode"})
	w.toInking(id)
	w.work(id)
	w.start(id)
}

func (w *world) writes(id, kind, text string) uint64 {
	w.t.Helper()
	w.must(w.book.Found(id, engine.Finding{Kind: kind, Text: text}, engine.Actor{Name: "grumbler", Kind: ledger.KindAgent}))
	number, _ := w.book.Head()
	return number
}

func TestTheStoryPageListsWhatItsReviewsWroteAndWhatIsStillOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.judging("sto_1")
	w.create("sto_2", engine.Created{Title: "Elegy"})
	const at, when = "/f/fac_1/stories/sto_1", `20\d\d-\d\d-\d\d \d\d:\d\d UTC`
	w.hides(at, wrote)
	w.writes("sto_1", engine.FindingFound, "It limps.")
	first := w.writes("sto_1", engine.FindingUnchecked, "No one sang it.")
	second := w.writes("sto_1", engine.FindingUnchecked, "No one printed it.")
	lists := func(open, sung, printed string) {
		t.Helper()
		want := regexp.MustCompile(wrote + " " + open + " open Kind Text Agent Gate When Answer" +
			" found It limps. grumbler critic " + when +
			" unchecked No one sang it. grumbler critic " + when + " " + sung +
			" unchecked No one printed it. grumbler critic " + when + " " + printed + " Now ")
		if text := words(w.page(at)); !want.MatchString(text) {
			t.Errorf("the page does not show %s:\n%s", want, text)
		}
	}
	lists("2", "open", "open")
	w.must(w.book.Settle(first, "The choir did.", keeper))
	sung := "The choir did. ann, " + when
	lists("1", sung, "open")
	w.must(w.book.Settle(second, "The press did.", patron))
	lists("0", sung, "The press did. ann, "+when)
	w.hides("/f/fac_1/stories/sto_2", wrote)
}

func TestWhatAReviewWroteAndItsAnswerAreShownAsText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.judging("sto_1")
	const at = "/f/fac_1/stories/sto_1"
	entry := `<script>alert(1)</script><img src="http://elsewhere.example/entry"> **loud**`
	answer := `<b>seen</b><img src="http://elsewhere.example/answer"> [here](http://elsewhere.example)`
	w.must(w.book.Settle(w.writes("sto_1", engine.FindingUnchecked, entry), answer, keeper))
	w.shows(at, entry, answer)
	body := w.page(at)
	for _, markup := range []string{"<script>alert", `<img src="http://elsewhere`, "<b>seen", "<strong>loud", `href="http://elsewhere`} {
		if strings.Contains(body, markup) {
			t.Errorf("the page takes the words of a review or an answer as markup: %s", markup)
		}
	}
}
