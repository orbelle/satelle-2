package pages_test

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestTheStoryPageListsEachCriterionWithItsNewestVerdict(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	set.Criteria = &engine.Criteria{Match: `(?m)^- (V\d):`}
	critic := set.Gates["critic"]
	critic.Criteria = true
	set.Gates["critic"] = critic
	_, err = w.book.Apply(set, patron)
	w.must(err)
	const at, text = "/f/fac_1/stories/sto_1", "- V1: It scans.\n- V2: It rhymes.\n"
	w.create("sto_1", engine.Created{Title: "Ode", Text: text})
	w.create("sto_2", engine.Created{Title: "Elegy", Text: "It is sad."})
	w.hides("/f/fac_1/stories/sto_2", "Shown by")
	w.shows(at, "Criteria Criterion Verdict Shown by Judged at When V1 not judged V2 not judged Gates")
	judges := func(second engine.Ruling) {
		t.Helper()
		r := w.start("sto_1").Answer(engine.Passed, "read")
		r.Session, r.Family = "ses-critic", "bards"
		r.Criteria = []engine.Criterion{{Name: "V1", Verdict: engine.Met, Shown: "<b>line one</b>"}, {Name: "V2", Verdict: second, Shown: "dust and rain"}}
		w.must(w.book.Finish(r, machine))
	}
	w.toInking("sto_1")
	w.work("sto_1")
	judges(engine.NotMet)
	w.shows(at, "V1 met <b>line one</b> critic 20", "V2 not met dust and rain critic 20")
	if body := w.page(at); strings.Contains(body, "<b>line one") || !strings.Contains(body, "&lt;b&gt;line one&lt;/b&gt;") {
		t.Error("the words of the agent are taken as markup")
	}
	w.must(w.book.Reword("sto_1", engine.Created{Title: "Ode", Text: text + "- V3: It is short.\n"}, patron))
	w.shows(at, "V1 met, for an earlier text", "V2 not met, for an earlier text dust and rain", "V3 not judged Gates")
}
