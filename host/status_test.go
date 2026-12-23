package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const placesFlow = `name = "small"
start = "first"

[steps.first]
command = "small"
pass = "second"

[steps.second]
command = "small"
pass = "ready"

[steps.ready]
queue = "train"
pass = "last"
fail = "second"

[steps.last]
end = true

[queues.train]
workflow = "train"
start = "auto"
min = 1

[workflows]
default = "small"
`

func (w *trial) carry(id string, kinds ...engine.Kind) {
	w.t.Helper()
	for _, kind := range kinds {
		due, err := w.Book.Due()
		must(w.t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool {
			return a.Kind == kind && (a.Item == id || a.Kind == engine.KindTask)
		})
		if i < 0 {
			w.t.Fatalf("no %s is due for %s: %+v", kind, id, due)
		}
		a := due[i]
		if kind == engine.KindTask {
			a.Item = id
		}
		must(w.t, w.Book.Do(a, satelle, worker))
		if kind == engine.KindCommand {
			must(w.t, w.Book.Finish(a.Answer(engine.Passed, ""), satelle))
		}
	}
}

func TestAC4StatusListsWhatWaitsForAPlaceInItsOrder(t *testing.T) {
	w := withAgents(t)
	flows := filepath.Join(w.Root, folder, "workflows")
	must(t, os.RemoveAll(flows))
	write(t, filepath.Join(flows, "small.toml"), placesFlow)
	write(t, filepath.Join(flows, "train.toml"), "name = \"train\"\nstart = \"merge\"\n[steps.merge]\ncommand = \"small\"\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n")
	write(t, filepath.Join(flows, "written.toml"), "name = \"written\"\nstart = \"draft\"\n[steps.draft]\nagent = \"writer\"\nskill = \"write-article\"\npass = \"out\"\n[steps.out]\nend = true\n")
	w.edit("agents.toml", "[agents.writer]", "[agents.writer]\nat_once = 1")
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Places")
	w.apply()
	for _, id := range []string{"sto_new", "sto_begun", "sto_carried", "sto_moving"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
	}
	for _, id := range []string{"sto_writing", "sto_limited"} {
		must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: "written"}, ann))
	}
	command, move := engine.KindCommand, engine.KindMove
	w.carry("sto_begun", command, move)
	w.carry("sto_carried", command, move, command, move)
	w.carry("tsk_1", engine.KindTask)
	w.carry("sto_moving", command)
	w.carry("sto_writing", engine.KindAgent)
	w.count("sto_other", 1)
	s, err := w.Status(t.Context())
	must(t, err)
	full := "this machine works on 2 of 2 items"
	want := []Line{{Item: "tsk_1", Step: "merge", What: full}, {Item: "sto_begun", Title: "sto_begun", Step: "second", What: full}, {Item: "sto_new", Title: "sto_new", Step: "first", What: full}}
	if !slices.Equal(s.Places, want) {
		t.Errorf("what waits for a place is\n%+v\nand not\n%+v", s.Places, want)
	}
	for id, what := range map[string]string{"sto_limited": "agent writer has 1 of 1 sessions open", "sto_moving": "is due, and serve is not running"} {
		if !slices.ContainsFunc(s.Waits, func(l Line) bool { return l.Item == id && l.What == what }) {
			t.Errorf("%s does not wait with %q: %+v", id, what, s.Waits)
		}
	}
}

func TestOnlyACommitThatChangesTheSubstrateAndIsAheadIsNewerAC1(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.apply()
	newer := func(when, want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if s.Newer != want {
			t.Errorf("%s: the newer commit is %q, not %q", when, s.Newer, want)
		}
	}
	commit := func(message string) string {
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", message)
		return git(t, w.Root, "rev-parse", "HEAD")
	}
	newer("just applied", "")
	write(t, filepath.Join(w.Root, "notes.txt"), "a note\n")
	commit("Outside the substrate")
	newer("a commit outside .satelle", "")
	w.edit(configFile, "items = 2", "items = 3")
	newer("a change that is not committed", "")
	head := commit("More items")
	newer("a commit to .satelle", head)
	w.apply()
	newer("applied again", "")
	git(t, w.Root, "checkout", "--quiet", "HEAD~1")
	newer("a checkout that is behind", "")
}

func TestStatusReadsTheLoadThatServeLeft(t *testing.T) {
	w := newTrial(t)
	proc(t)
	w.apply()
	held, err := w.lock()
	must(t, err)
	for i := range 2 {
		stat(t, 40*i, 60*i)
		must(t, w.measure(t.Context(), time.Now().Add(time.Duration(i)*measuring)))
	}
	look := func() Status {
		t.Helper()
		f, err := Look(w.Root, t.TempDir())
		must(t, err)
		defer f.Close()
		s, err := f.Status(t.Context())
		must(t, err)
		return s
	}
	if m := look().Machine; m == nil || m.Number != 2 || m.Most != 2 || m.Measures[0].Value != 40 {
		t.Errorf("another process reads %+v", m)
	}
	must(t, held.Close())
	if m := look().Machine; m != nil {
		t.Errorf("serve is stopped, and status shows %+v", m)
	}
}

func TestAC4StatusDropsTheReasonOfAnEarlierStep(t *testing.T) {
	t.Parallel()
	w := newStepped(t, strings.Replace(manySteps, "to = \"plan\"\n", "to = \"plan\"\ngates = [\"review\"]\n", 1))
	w.story("sto_1", "child")
	w.recorded("sto_1")
	held, err := w.lock()
	must(t, err)
	defer held.Close()
	says := func(want string) {
		t.Helper()
		s, err := w.Status(t.Context())
		must(t, err)
		if len(s.Waits) != 1 || s.Waits[0].What != want {
			t.Errorf("status says %+v and not %q", s.Waits, want)
		}
	}
	w.begin("sto_1", worker)
	must(t, w.Book.Lapse("sto_1", worker, "the remote does not answer", satelle))
	says("the remote does not answer")
	must(t, w.Book.Move("sto_1", "plan", "", "go on", ann))
	due, err := w.Book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Gate != "" })
	if i < 0 {
		t.Fatalf("no gate judges the move: %+v", due)
	}
	must(t, w.Book.Do(due[i], satelle, worker))
	if why, err := w.lapsed("sto_1"); err != nil || why != "the remote does not answer" {
		t.Errorf("while a gate judges a move, the reason is %q, %v", why, err)
	}
	must(t, w.Book.Finish(due[i].Answer(engine.Passed, ""), satelle))
	w.begin("sto_1", w.me())
	says("the step names it")
}

func TestAnItemThatWaitsLongForACommitNeedsAPersonAndNamesTheMachine(t *testing.T) {
	t.Parallel()
	w := newSmall(t)
	w.put(map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"one\", \"two\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.one]\ncommand = \"small\"\n[gates.two]\ncommand = \"small\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	})
	now := time.Now()
	var at time.Time
	book, err := engine.Open(w.store, "nuc", func() time.Time { return at })
	must(t, err)
	revised := func(string) {}
	ended := func(limited bool) func(string) {
		return func(id string) {
			due, err := book.Due()
			must(t, err)
			i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
			if i < 0 {
				t.Fatalf("nothing is due for %s", id)
			}
			must(t, book.Do(due[i], satelle, "host 2"))
			r := due[i].Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: id + "-made"}
			if !limited {
				must(t, book.Finish(r, satelle))
				return
			}
			r.Verdict, r.Limit = engine.Cannot, &engine.Limit{Until: at}
			must(t, book.Note(engine.OpLimited, id, r, satelle))
		}
	}
	cases := []struct {
		id      string
		waited  time.Duration
		does    func(id string)
		machine string
		there   bool
	}{
		{"sto_revised", 11 * time.Minute, revised, "nuc", false},
		{"sto_finished", 11 * time.Minute, ended(false), "attic", false},
		{"sto_limited", 11 * time.Minute, ended(true), "attic", false},
		{"sto_recent", 9 * time.Minute, revised, "", false},
		{"sto_there", 11 * time.Minute, revised, "", true},
	}
	var missing []string
	for _, c := range cases {
		at = now.Add(-c.waited)
		must(t, book.Create(c.id, engine.Created{Title: c.id, Repository: "child"}, ann))
		must(t, book.Revise(c.id, engine.Revision{ID: c.id + "-first"}, satelle))
		c.does(c.id)
		if !c.there {
			missing = append(missing, c.id)
		}
	}
	must(t, w.Book.Follow())
	said, err := json.Marshal(offer{Items: 1, Missing: missing})
	must(t, err)
	hosts, err := json.Marshal([]cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true, Serves: true, Offer: said}, {ID: 2, Machine: "attic"}})
	must(t, err)
	write(t, w.runtime("joined.json"), `{"Server":"http://status.invalid","Name":"trial","Sent":1,"Hosts":`+string(hosts)+`}`)
	s, err := w.Status(t.Context())
	must(t, err)
	of := func(lines []Line, id string) []Line {
		return slices.DeleteFunc(slices.Clone(lines), func(l Line) bool { return l.Item != id })
	}
	for _, c := range cases {
		person, waits := of(s.Person, c.id), of(slices.Concat(s.Waits, s.Places), c.id)
		if c.machine == "" {
			if len(person) != 0 || len(waits) == 0 {
				t.Errorf("%s needs a person for %+v, and waits for %+v", c.id, person, waits)
			}
			continue
		}
		it, err := w.item(c.id)
		must(t, err)
		commit := it.Revision.ID[:min(12, len(it.Revision.ID))]
		if len(person) != 1 || len(waits) != 0 || !strings.Contains(person[0].What, "commit "+commit+",") || !strings.Contains(person[0].What, ": "+c.machine+" did the work") || !person[0].Since.Equal(it.Since) {
			t.Errorf("%s needs a person for %+v, and waits for %+v", c.id, person, waits)
		}
	}
}
