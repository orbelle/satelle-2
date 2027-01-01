package work_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestEachProgramCanGiveStoriesWhereTheStepAllowsIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	const sound = `"stories":[{"title":"one","text":"a text","category":"bug","tags":["small"],"repository":"child","source":"slack","source_name":"ann"},{"title":"two"}],"joins":["sto_9"]`
	may := &engine.Raises{Workflows: []string{"delivery"}, Most: 3}
	for _, program := range []string{"claude", "grok", "agy"} {
		for name, c := range map[string]struct {
			gives   string
			raises  *engine.Raises
			verdict engine.Verdict
			reason  string
			stories int
		}{
			"with both":           {sound, may, engine.Passed, "s is done", 2},
			"with none":           {`"stories":null,"joins":[]`, may, engine.Passed, "s is done", 0},
			"with an unknown key": {`"stories":[{"title":"one","colour":"red"}]`, may, engine.Failed, `stories of the answer cannot be read: json: unknown field "colour"`, 0},
			"with no list":        {`"joins":"sto_9"`, may, engine.Failed, "joins of the answer cannot be read", 0},
			"where it may not":    {sound, nil, engine.Passed, "s is done", 0},
		} {
			t.Run(program+" "+name, func(t *testing.T) {
				testutil.Beside(t)
				s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Actions: true, Raises: c.raises, Prompt: "gives-s " + c.gives + "\n- item: x\n- step: s\n"}
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) || (r.Stories != nil) != (c.stories != 0) {
					t.Fatalf("%+v", r)
				}
				if r.Stories != nil {
					one, two := r.Stories.New[0], r.Stories.New[1]
					if len(r.Stories.New) != c.stories || one.Title != "one" || one.Text != "a text" || one.Category != "bug" || !slices.Equal(one.Tags, []string{"small"}) || one.Repository != "child" ||
						one.Origin != (engine.Origin{Source: "slack", Name: "ann"}) || two.Title != "two" || one.ID == two.ID || !strings.HasPrefix(one.ID, "sto_") || !slices.Equal(r.Stories.Open, []string{"sto_9"}) {
						t.Errorf("%+v", r.Stories)
					}
				}
				told := strings.Join(factory.Adapters[program].Args(s), " ")
				if program == "grok" {
					told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
				}
				for _, schema := range []string{factory.StoriesSchema, factory.JoinsSchema} {
					if strings.Contains(told, schema) != (c.raises != nil) {
						t.Errorf("with %+v it is told %s", c.raises, told)
					}
				}
			})
		}
	}
}

func TestAScriptWritesStoriesToTheFolderItIsTold(t *testing.T) {
	w := hosttest.NewTrial(t)
	const one = "printf 'title = \"s3cret-value-1234\"\\nrepository = \"child\"\\n' > \"$SATELLE_RAISE/1.toml\"\n"
	for name, text := range map[string]string{
		"gives":  one + "echo 'title = \"two\"' > \"$SATELLE_RAISE/2.toml\"\nprintf 'sto_8\\n\\nsto_9' > \"$SATELLE_JOIN\"\necho \"it has $SATELLE_STORIES\"\n",
		"wrong":  one + "echo 'colour = \"red\"' > \"$SATELLE_RAISE/2.toml\"\necho two are given\n",
		"breaks": one + "echo it broke off\nexit 1\n",
		"quiet":  "echo nothing to do\n",
		"untold": "env | grep -E '^SATELLE_(RAISE|JOIN|STORIES)=' || echo it is told of none\n",
	} {
		hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", name), "#!/bin/sh\nset -eu\n"+text)
		hosttest.Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", name), 0o755))
	}
	hosttest.Git(t, w.Root, "add", "--all")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Give")
	w.ApplyNow()
	w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Create("sto_7", engine.Created{Title: "had", Repository: "child", From: "sto_1"}, factory.Satelle))
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	source, err := w.Source()
	hosttest.Must(t, err)
	runs := func(script string, may *engine.Raises) engine.Report {
		return w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: script, Source: source, Revision: w.RevisionOf("sto_1"), Raises: may})
	}
	may := &engine.Raises{Workflows: []string{"delivery"}, Most: 9}
	r := runs("gives", may)
	if r.Verdict != engine.Passed || r.Reason != "it has sto_7" || r.Stories == nil || len(r.Stories.New) != 2 || !slices.Equal(r.Stories.Open, []string{"sto_8", "sto_9"}) {
		t.Fatalf("%+v", r)
	}
	if a, b := r.Stories.New[0], r.Stories.New[1]; a.Title != factory.Hidden || a.Repository != "child" || b.Title != "two" || a.ID == b.ID {
		t.Errorf("it gives %+v and %+v", a, b)
	}
	for script, want := range map[string]engine.Report{
		"wrong":  {Verdict: engine.Failed, Reason: "2.toml: unknown key colour"},
		"breaks": {Verdict: engine.Failed, Reason: "it broke off"},
		"quiet":  {Verdict: engine.Passed, Reason: "nothing to do"},
	} {
		if r := runs(script, may); r.Verdict != want.Verdict || r.Reason != want.Reason || r.Stories != nil {
			t.Errorf("%s: %+v", script, r)
		}
	}
	if r := runs("untold", nil); r.Reason != "it is told of none" {
		t.Errorf("a step that raises nothing is told %s", r.Reason)
	}
}

func TestStoriesOfAResultThatWasSetAsideAreRaisedOnceByTheNextPrime(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	s.Grace = hosttest.NoGrace
	fl := s.Fleet(2, "", map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\nraises = { workflows = [\"chore\"], most = 2 }\npass = \"rest\"\n" +
			"[steps.rest]\nstories = { done = [\"over\"], cancelled = \"last\" }\npass = \"last\"\n[steps.last]\nend = true\n",
		"chore.toml": "name = \"chore\"\nstart = \"todo\"\n[steps.todo]\n[steps.over]\nend = true\n[[route]]\nfrom = [\"todo\"]\nto = \"over\"\n",
		"rules.toml": "[[workflows.rule]]\ncategory = \"chore\"\nworkflow = \"chore\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	}, map[string]string{"hold": hosttest.PerHost + "for n in 1 2; do printf 'title = \"chore %s\"\\ncategory = \"chore\"\\nrepository = \"child\"\\n' $n > $SATELLE_RAISE/$n.toml; done\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	fl.Works(a, "sto_1")
	a.SentAll()
	a.CutOff()
	s.Passes(-time.Hour, a)
	a.Opens("sto_1")
	rests := func(m *hosttest.Member) bool { it, err := m.Item("sto_1"); return err == nil && it.Step == "rest" }
	a.Until("the prime of before ends the step", func() bool { return rests(a) })
	was, err := a.Item("sto_1")
	hosttest.Must(t, err)
	if len(was.Stories) != 2 {
		t.Fatalf("the prime of before raised %v", was.Stories)
	}
	if it, err := b.Item("sto_1"); err != nil || len(it.Stories) != 0 {
		t.Fatalf("the other machine knows of %v, %v", it.Stories, err)
	}
	s.NamesAnother(b)
	a.Cut.Store(false)
	b.Until("the next prime takes the result", func() bool { return rests(b) })
	b.Until("both hold one ledger", func() bool { return a.AsideCount() == 1 && slices.Equal(a.Events0(), b.Events0()) && rests(a) })
	fl.Begins("sto_1", 1)
	for name, m := range map[string]*hosttest.Member{"the prime of before": a, "the next prime": b} {
		items := m.Items()
		it, err := m.Item("sto_1")
		hosttest.Must(t, err)
		if len(items) != 3 || !slices.Equal(it.Stories, was.Stories) {
			t.Errorf("%s holds %d items, and the stories %v, not %v", name, len(items), it.Stories, was.Stories)
		}
		for n, l := range m.StoriesOf(it) {
			story, err := m.Item(l.ID)
			hosttest.Must(t, err)
			if story.Title != []string{"chore 1", "chore 2"}[n] || story.Step != "todo" || !slices.Equal(story.From, []string{"sto_1"}) {
				t.Errorf("%s holds %+v", name, story)
			}
		}
	}
	if r := b.Finished("sto_1", "first"); len(r) != 1 || r[0].From == "" {
		t.Errorf("the result is recorded as %+v", r)
	}
	if list, err := b.Missed(); err != nil || len(list) != 0 {
		t.Errorf("these are named as not taken: %+v %v", list, err)
	}
}

func TestStoriesOfASessionThatTheNextProgramTookOverAreRaised(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", strings.Replace(hosttest.Works, "writes", "raises = { workflows = [\"small\"], most = 2 }\nwrites", 1)))
	goOn := m.Paused("sto_gives")
	hosttest.Must(t, m.Book.Create("sto_gives", engine.Created{Title: "give", Repository: "child", Text: `gives-first "stories":[{"title":"one","repository":"child"}]`}, factory.Satelle))
	m.ServeNext(hosttest.Takes)
	m.AtWork("sto_gives")
	m.HandsOver()
	m.ServeNext(hosttest.Takes)
	goOn()
	m.Once("sto_gives")
	it, err := m.Item("sto_gives")
	hosttest.Must(t, err)
	if len(it.Stories) != 1 {
		t.Fatalf("it has the stories %v", it.Stories)
	}
	if story, err := m.Item(it.Stories[0]); err != nil || story.Title != "one" || !slices.Equal(story.From, []string{"sto_gives"}) {
		t.Errorf("%+v %v", story, err)
	}
}
