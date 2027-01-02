package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
)

func (w *world) diagnosed() (all []host.Finding) {
	w.t.Helper()
	found, _ := w.doctor()
	for _, n := range found {
		all = append(all, n)
	}
	return all
}

func (w *world) contents(dirs ...string) map[string]string {
	w.t.Helper()
	all := map[string]string{}
	for _, dir := range dirs {
		w.must(filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() || strings.HasSuffix(path, "-shm") {
				return err
			}
			data, err := os.ReadFile(path)
			if len(data) == 0 && strings.HasSuffix(path, "-wal") {
				return err
			}
			all[path] = fmt.Sprintf("%x", sha256.Sum256(data))
			return err
		}))
	}
	return all
}

func (w *world) does(line string) (string, error) {
	w.t.Helper()
	bin := filepath.Join(w.stage, "own")
	w.must(os.MkdirAll(bin, 0o755))
	if at := filepath.Join(bin, "satelle"); !exists(at) {
		w.must(os.Symlink(w.program, at))
	}
	cmd := exec.Command("sh", "-c", "PATH="+bin+":$PATH; "+line)
	cmd.Dir, cmd.Env = w.factory, w.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestDoctorAnswersInThreePartsAndNamesTheStandstillsOfStatus(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	if out := w.ok("doctor"); !regexp.MustCompile(`(?s)^this machine: nothing is wrong\n(note   [^\n]*\n)*the files of the factory: nothing is wrong\n(note   [^\n]*\n)*the work that stands still: nothing is wrong$`).MatchString(out) {
		t.Errorf("when all is well doctor says\n%s", out)
	}
	one, two, after := w.story("One", "a text"), w.story("Two", "a text"), w.story("After one", "a text")
	left, right, later := w.story("Left", "a text"), w.story("Right", "a text"), w.story("Later", "a text")
	w.ok("hold", one, "no", "money")
	w.ok("hold", two, "no", "money")
	w.ok("hold", after, "--after", one, "the", "same", "files")
	w.ok("hold", left, "--after", right, "first", "right")
	w.ok("hold", right, "--after", left, "first", "left")
	w.ok("hold", later, "--until", "2099-01-01T10:00", "not", "yet")
	before := w.contents(w.factory, w.child, filepath.Join(w.stage, ".config"))
	w.env = append(w.env, "CLAUDECODE=1")
	all := w.diagnosed()
	w.env = w.env[:len(w.env)-1]
	now := w.contents(w.factory, w.child, filepath.Join(w.stage, ".config"))
	for path := range now {
		if before[path] != now[path] {
			t.Errorf("doctor wrote %s", path)
		}
	}
	for path := range before {
		if _, left := now[path]; !left {
			t.Errorf("doctor removed %s", path)
		}
	}
	entries, named := map[string]host.Finding{}, map[string][]host.Finding{}
	for _, n := range all {
		if !slices.Contains([]string{host.PartMachine, host.PartFiles, host.PartWork}, n.Part) {
			t.Errorf("no part has %+v", n)
		}
		if n.Part == host.PartWork && n.Wrong() {
			entries[strings.Join(n.Items, " ")] = n
			for _, id := range n.Items {
				named[id] = append(named[id], n)
			}
		}
	}
	for _, s := range w.status().Progress.Items {
		switch of := named[s.ID]; {
		case !s.Nothing:
			if len(of) != 0 {
				t.Errorf("something moves %s, and doctor says %+v", s.ID, of)
			}
		case len(of) != 1:
			t.Errorf("doctor has %d entries for %s", len(of), s.ID)
		case of[0].Fault != s.Says && !strings.HasPrefix(of[0].Fault, "each waits for the other: "):
			t.Errorf("status says of %s %q, and doctor %q", s.ID, s.Says, of[0].Fault)
		}
	}
	for items, next := range map[string]string{one + " " + two: one, after: one, left + " " + right: left} {
		n := entries[items]
		if n.Fix != "satelle story show "+next {
			t.Errorf("of %s doctor says %+v", items, n)
			continue
		}
		if out, err := w.does(n.Fix); err != nil || !strings.Contains(out, "\n  next ") || !strings.Contains(out, "hold") {
			t.Errorf("%s does not show what has to be decided: %v\n%s", n.Fix, err, out)
		}
	}
	if len(entries) != 3 {
		t.Errorf("the work that stands still has %+v", entries)
	}
	out, err := w.run("doctor")
	if err == nil || !strings.Contains(out, "\nthe work that stands still: 3 faults\n") || !strings.Contains(out, "\nnothing to do about: 1 item waits for a time\n") {
		t.Errorf("%v: doctor says\n%s", err, out)
	}
	for _, id := range []string{one, two, after, left, right} {
		if out, err := w.run("unhold", id); err != nil && !strings.Contains(out, "not on hold") {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if out := w.ok("doctor"); !strings.Contains(out, "\nnothing to do about: 1 item waits for a time") {
		t.Errorf("with only an item that waits for a time doctor says\n%s", out)
	}
	for _, command := range []string{"help", "brief"} {
		if out := w.ok(command); !regexp.MustCompile(`(?i)begin (here when something is wrong|with: satelle doctor)`).MatchString(out) {
			t.Errorf("%s does not say where to begin:\n%s", command, out)
		}
	}
}

func TestDoctorCountsOnOneLineWhatTheAgentCanDoNothingAbout(t *testing.T) {
	t.Parallel()
	flow := "workflows/delivery.toml"
	w := newWorld(t, flow, "[steps.blocked]\n", "[steps.asked]\nperson = \"owner\"\npass = \"done\"\nfail = \"blocked\"\n\n[[route]]\nfrom = [\"*\"]\nto = \"asked\"\n\n[steps.blocked]\n")
	w.install()
	w.limit("coder-model", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
	w.ok("hold", w.story("Later", "a text"), "--until", "2099-01-01T10:00", "not", "yet")
	for _, title := range []string{"One", "Two"} {
		w.ok("move", w.story(title, "a text"), "asked", "it is so")
	}
	out := w.ok("doctor")
	if want := "\nnothing to do about: 1 agent at the limit, 1 item waits for a time, 2 items wait for somebody outside"; !strings.HasSuffix(out, want) || strings.Count(out, "nothing to do about") != 1 {
		t.Errorf("doctor does not say %q once:\n%s", want, out)
	}
}

func TestDoctorSaysThatWithoutGitTheFilesAreNotLookedAt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.env = append(w.env, "PATH="+filepath.Join(w.stage, "bin"))
	out, err := w.run("doctor")
	for _, want := range []string{"\nfault  git: ", "\nthe files of the factory: nothing wrong was found, and not all of it was looked at\n", "\nnot looked at: the files of the factory (that needs git)"} {
		if err == nil || !strings.Contains(out, want) {
			t.Errorf("%v: doctor does not say %q:\n%s", err, want, out)
		}
	}
}

func TestTheNextCommandOfDoctorEndsTheFaultOrShowsIt(t *testing.T) {
	t.Parallel()
	for what, c := range map[string]struct {
		breaks func(*world)
		gives  []string
		shows  string
	}{
		"git user.name": {func(w *world) {
			w.write(filepath.Join(w.stage, ".gitconfig"), "[user]\n\temail = tester@example.com\n")
		}, []string{"VALUE", "Tester"}, ""},
		"applied": {func(w *world) {
			w.edit("machines.toml", "max_stories = 4", "max_stories = 3")
			w.commit(w.factory, "Fewer items")
		}, nil, ""},
		"workflows": {func(w *world) {
			w.must(os.RemoveAll(w.path("runtime")))
			w.write(w.path("workflows/factory.toml"), "colour = \"red\"\n")
			w.commit(w.factory, "Break the workflows")
		}, nil, "colour"},
		"repository child": {func(w *world) { w.must(os.Rename(w.child, filepath.Join(w.stage, "elsewhere"))) }, []string{"URL", "stage/elsewhere"}, ""},
		"results of the agents": {func(w *world) {
			w.write(w.path("runtime/agents.json"), "{")
			w.must(os.Chmod(w.path("runtime/agents.json"), 0))
		},
			nil, ""},
		"ledger": {func(w *world) {
			text, err := exec.Command("cp", w.path("runtime/ledger.db"), filepath.Join(w.stage, "copy.db")).CombinedOutput()
			if err != nil {
				w.t.Fatalf("%v\n%s", err, text)
			}
			for _, end := range []string{"-wal", "-shm"} {
				os.Remove(w.path("runtime/ledger.db" + end))
			}
			w.write(w.path("runtime/ledger.db"), "this is no ledger, and it is long enough to look at")
		}, []string{"BACKUP", "../stage/copy.db"}, ""},
		"service":                        {func(w *world) { w.ok("service", "remove") }, nil, ""},
		"service runs":                   {func(w *world) { w.without("active") }, nil, ""},
		"service works for this factory": {func(w *world) { w.ok("service", "drop") }, nil, ""},
		"agent coder in child": {func(w *world) {
			w.script(filepath.Join(w.stage, "as", "coder-model"), "echo 'API Error: 500' >&2\nexit 1")
		}, nil, "API Error: 500"},
		"serve": {func(w *world) {
			w.serve()
			path := w.path("runtime/serve.json")
			w.until("serve says what it runs", func() bool { return exists(path) })
			w.write(path, strings.Replace(w.whatServes(path), "\"Version\":\"", "\"Version\":\"another ", 1))
		}, nil, ""},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.install()
			if n := w.finding(what); n.What != "" && n.Wrong() {
				t.Fatalf("before it is broken doctor says %+v", n)
			}
			c.breaks(w)
			n := w.finding(what)
			if !n.Wrong() || n.Fault == "" || n.Fix == "" {
				t.Fatalf("doctor says %+v", n)
			}
			fix := n.Fix
			if c.gives != nil {
				to := c.gives[1]
				if strings.HasPrefix(to, "stage/") {
					to = filepath.Join(filepath.Dir(w.stage), to)
				}
				fix = strings.Replace(fix, c.gives[0], to, 1)
			}
			out, err := w.does(fix)
			if c.shows != "" {
				if !strings.Contains(out, c.shows) {
					t.Errorf("%s does not show %q:\n%s", fix, c.shows, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s: %v\n%s", fix, err, out)
			}
			if what == "serve" {
				w.serving.Wait()
				w.serving = nil
			}
			if n := w.finding(what); n.What != "" && n.Wrong() {
				t.Errorf("after %s doctor says %+v", fix, n)
			}
		})
	}
}

func TestDoctorAsksTheAgentsAtTheSameTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	w.script(filepath.Join(w.stage, "as", "coder-model"), `cat > /dev/null
mkdir -p "$STAGE/met" && : > "$STAGE/met/$$"
until test "$(ls "$STAGE/met" | wc -l)" -ge 2; do sleep 0.1; done
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'`)
	for _, where := range []string{"child", "factory"} {
		if n := w.finding("agent coder in " + where); !n.Works || n.Missed {
			t.Errorf("an agent that waits for the other question says %+v", n)
		}
	}
}

func TestDoctorNamesEachKindOfStandstillWithACommandThatShowsIt(t *testing.T) {
	t.Parallel()
	flow := "workflows/delivery.toml"
	w := newWorld(t, flow, "[steps.blocked]\npark = true\n", "[steps.blocked]\npark = true\nissue_after = \"1s\"\n\n[steps.shelf]\npark = true\nfor = \"hold\"\n\n"+
		"[steps.pit]\npark = true\n\n[steps.line]\nqueue = \"release\"\npass = \"done\"\n\n[[route]]\nfrom = [\"*\"]\nto = \"shelf\"\n\n[[route]]\nfrom = [\"shelf\"]\nto = \"@prior\"\n\n"+
		"[[route]]\nfrom = [\"*\"]\nto = \"pit\"\n\n[[route]]\nfrom = [\"*\"]\nto = \"line\"\n",
		"workflows/factory.toml", "start = \"auto\"\nmin = 1", "start = \"person\"\nmin = 2", flow, "gates = [\"cancel-review\"]", "")
	w.install()
	moved := func(to string) string {
		id := w.story("To "+to, "a text")
		w.ok("move", id, to, "it is so")
		return id
	}
	shelf, pit, line, late, gone := moved("shelf"), moved("pit"), moved("line"), moved("blocked"), w.story("Gone", "a text")
	after := func(id string) string {
		return w.story("After "+id, "a text", "repository = \"child\"", "tags = [\"after:"+id+"\"]")
	}
	ended, parked := after(gone), after(late)
	w.ok("move", gone, "cancelled", "not needed")
	w.until(late+" is late", func() bool {
		return slices.ContainsFunc(w.diagnosed(), func(n host.Finding) bool { return slices.Equal(n.Items, []string{late}) })
	})
	all := w.diagnosed()
	for id, want := range map[string][2]string{
		shelf:  {shelf, "nothing moves it: at shelf it waits for nobody"},
		pit:    {pit, "nothing moves it: no route leads on from pit"},
		line:   {line, "nothing moves it: queue release starts with 2"},
		late:   {late, "it waits for the orchestrator, and no nearer to its end in the time that the factory sets"},
		ended:  {ended, "it waits for " + gone + ", which ended at cancelled without what was awaited"},
		parked: {late, "it waits for " + late + ", which is at blocked, where it is parked"},
	} {
		i := slices.IndexFunc(all, func(n host.Finding) bool { return slices.Equal(n.Items, []string{id}) })
		if i < 0 || all[i].Fault != want[1] || all[i].Fix != "satelle story show "+want[0] {
			t.Errorf("doctor does not say of %s %q: %+v", id, want, all)
			continue
		}
		says, _, _ := strings.Cut(want[1], ", and no nearer")
		if id == parked {
			says = "it waits for the orchestrator"
		}
		if out, err := w.does(all[i].Fix); err != nil || !strings.Contains(out, says) {
			t.Errorf("%s does not show it: %v\n%s", all[i].Fix, err, out)
		}
	}
}
