package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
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

func (w *world) standsAsInStatus(all []host.Finding) map[string]host.Finding {
	w.t.Helper()
	entries, named := map[string]host.Finding{}, map[string][]host.Finding{}
	for _, n := range all {
		if n.Part == host.PartWork && n.Wrong() {
			entries[strings.Join(n.Items, " ")] = n
			for _, id := range n.Items {
				named[id] = append(named[id], n)
			}
		}
	}
	for _, s := range w.status().Progress.Items {
		switch of := named[s.ID]; {
		case !s.Nothing && (!s.Late || s.By == engine.ByTime || s.By == engine.ByPerson):
			if len(of) != 0 {
				w.t.Errorf("something moves %s, and doctor says %+v", s.ID, of)
			}
		case len(of) != 1:
			w.t.Errorf("doctor has %d entries for %s", len(of), s.ID)
		case len(of[0].Items) > 1 && of[0].Fault == "each waits for the other: "+strings.Join(of[0].Items, ", "):
			for _, other := range of[0].Items {
				if other != s.ID && !strings.Contains(s.Says, other) {
					w.t.Errorf("status says of %s %q, and doctor %q", s.ID, s.Says, of[0].Fault)
				}
			}
		case of[0].Fault != s.Says && !(s.Late && of[0].Fault == s.Says+", and no nearer to its end in the time that the factory sets"):
			w.t.Errorf("status says of %s %q, and doctor %q", s.ID, s.Says, of[0].Fault)
		}
		delete(named, s.ID)
	}
	for id, of := range named {
		w.t.Errorf("status does not name %s, and doctor says %+v", id, of)
	}
	return entries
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
	for _, n := range all {
		if !slices.Contains([]string{host.PartMachine, host.PartFiles, host.PartWork}, n.Part) {
			t.Errorf("no part has %+v", n)
		}
	}
	entries := w.standsAsInStatus(all)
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
	for command, says := range map[string]string{"help": `(?m)^  doctor +begin here when something is wrong: `, "brief": `(?m)^When something is wrong, begin with: satelle doctor$`} {
		if out := w.ok(command); !regexp.MustCompile(says).MatchString(out) {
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
	for name, c := range map[string]struct {
		breaks func(*world)
		gives  []string
		shows  string
		what   string
	}{
		"git user.name": {func(w *world) {
			w.write(filepath.Join(w.stage, ".gitconfig"), "[user]\n\temail = tester@example.com\n")
		}, []string{"VALUE", "Tester"}, "", ""},
		"applied": {func(w *world) {
			w.edit("machines.toml", "max_stories = 4", "max_stories = 3")
			w.commit(w.factory, "Fewer items")
		}, nil, "", ""},
		"workflows": {func(w *world) {
			w.must(os.RemoveAll(w.path("runtime")))
			w.write(w.path("workflows/factory.toml"), "colour = \"red\"\n")
			w.commit(w.factory, "Break the workflows")
		}, nil, "colour", ""},
		"repository child": {func(w *world) { w.must(os.Rename(w.child, filepath.Join(w.stage, "elsewhere"))) }, []string{"URL", "STAGE/elsewhere"}, "", ""},
		"results of the agents": {func(w *world) {
			w.write(w.path("runtime/agents.json"), "{")
			w.must(os.Chmod(w.path("runtime/agents.json"), 0))
		},
			nil, "", ""},
		"ledger": {func(w *world) {
			text, err := exec.Command("cp", w.path("runtime/ledger.db"), filepath.Join(w.stage, "copy.db")).CombinedOutput()
			if err != nil {
				w.t.Fatalf("%v\n%s", err, text)
			}
			for _, end := range []string{"-wal", "-shm"} {
				os.Remove(w.path("runtime/ledger.db" + end))
			}
			w.write(w.path("runtime/ledger.db"), "this is no ledger, and it is long enough to look at")
		}, []string{"BACKUP", "STAGE/copy.db"}, "", ""},
		"service":                        {func(w *world) { w.ok("service", "remove") }, nil, "", ""},
		"service runs":                   {func(w *world) { w.without("active") }, nil, "", ""},
		"service works for this factory": {func(w *world) { w.ok("service", "drop") }, nil, "", ""},
		"agent coder in child": {func(w *world) {
			w.script(filepath.Join(w.stage, "as", "coder-model"), "echo 'API Error: 500' >&2\nexit 1")
		}, nil, "API Error: 500", ""},
		"serve": {func(w *world) {
			w.serve()
			path := w.path("runtime/serve.json")
			w.until("serve says what it runs", func() bool { return exists(path) })
			w.write(path, strings.Replace(w.whatServes(path), "\"Version\":\"", "\"Version\":\"another ", 1))
		}, nil, "", ""},
		"git user.email": {func(w *world) {
			w.write(filepath.Join(w.stage, ".gitconfig"), "[user]\n\tname = Tester\n")
		}, []string{"VALUE", "tester@example.com"}, "", ""},
		"nothing is applied": {func(w *world) { w.must(os.RemoveAll(w.path("runtime"))) }, nil, "", "applied"},
		"no commit": {func(w *world) {
			w.must(os.Rename(filepath.Join(w.factory, ".git"), filepath.Join(w.stage, "was")))
			w.git(w.factory, "init", "--quiet")
		}, nil, "", "factory"},
		"the applied commit is on the remote": {func(w *world) {
			w.startsAnew()
			w.git(w.factory, "remote", "add", "origin", filepath.Join(w.stage, "was"))
		}, nil, "", "applied"},
		"the applied commit is gone, and there is no remote": {(*world).startsAnew, []string{"URL", "STAGE/was"}, "", "applied"},
		"a story applies": {func(w *world) {
			w.edit("satelle.toml", "\n[people]", applyTable+"\n[people]")
			w.commit(w.factory, "Name the workflow that applies")
			w.ok("apply")
			w.edit("machines.toml", "max_stories = 4", "max_stories = 3")
			w.commit(w.factory, "Fewer items")
			w.write(filepath.Join(w.stage, "change.toml"), "title = \"Fewer items\"\ntext = \"a text\"\nrepository = \"factory\"\ncategory = \"substrate\"\n")
		}, []string{"FILE", "STAGE/change.toml"}, "sto_", "applied"},
		"satelle.toml": {func(w *world) { w.spoils("satelle.toml") }, nil, "colour", ""},
		"agents.toml":  {func(w *world) { w.spoils("agents.toml") }, nil, "colour", ""},
		"tools.toml":   {func(w *world) { w.spoils("tools.toml") }, nil, "colour", ""},
		"a folder for what doctor makes": {func(w *world) { w.env = append(w.env, "TMPDIR="+filepath.Join(w.stage, "missing")) },
			nil, "missing", ".satelle"},
		"temporary folder": {func(w *world) {
			w.serve()
			path := w.path("runtime/serve.json")
			said := regexp.MustCompile(`"Temporary":\[[^]]*\]`).ReplaceAllString(w.whatServes(path), fmt.Sprintf(`"Temporary":[%q]`, w.factory+"/shut"))
			w.must(os.Mkdir(filepath.Join(w.factory, "shut"), 0o500))
			w.write(path, said)
		}, nil, "Mounted on", ""},
		"no branch":                   {func(w *world) { w.git(w.child, "branch", "--move", "other") }, nil, "", "repository child"},
		"no repository in the folder": {func(w *world) { w.must(os.Rename(filepath.Join(w.child, ".git"), filepath.Join(w.stage, "was"))) }, nil, "not a git repository", "repository child"},
		"a worktree that git cannot read": {func(w *world) {
			w.git(w.child, "worktree", "add", "--quiet", filepath.Join(w.stage, "tree"), "-b", "tree")
			w.write(filepath.Join(w.child, ".git/worktrees/tree/commondir"), "")
		}, nil, "worktrees/tree/commondir", "repository child"},
		"another definition of the service": {func(w *world) { w.write(w.unit(), "[Service]\n") }, nil, "", "service"},
		"not enabled":                       {func(w *world) { w.without("enabled") }, nil, "", "service starts at boot"},
		"no linger":                         {(*world).lacksLinger, nil, "", "service starts at boot"},
		"no linger and not enabled": {func(w *world) {
			w.lacksLinger()
			w.without("enabled")
		}, nil, "", "service starts at boot"},
		"the program of the service is gone": {func(w *world) {
			w.ok("service", "remove")
			w.must(os.Remove(w.serviceOfAnother()))
		}, nil, "", "service"},
		"another copy is the service, and is stopped": {func(w *world) {
			w.ok("service", "remove")
			w.serviceOfAnother()
			w.without("active")
		}, nil, "", "service runs"},
		"the list of the service cannot be read": {func(w *world) {
			w.write(filepath.Join(w.stage, ".config/satelle/factories/list.json"), "{")
		}, nil, "", "service works for this factory"},
		"the settings are in the factory": {func(w *world) { w.env = append(w.env, "XDG_CONFIG_HOME="+filepath.Join(w.factory, "settings")) },
			[]string{"FOLDER", "STAGE/.config"}, "", "service works for this factory"},
		"the service works for another checkout": {func(w *world) { w.copied() }, nil, "", "service works for this factory"},
		"the service works for this checkout and another": {func(w *world) {
			was := w.factory
			w.copied()
			w.write(filepath.Join(w.stage, ".config/satelle/factories/list.json"), fmt.Sprintf("[%q,%q]", was, w.factory))
		}, nil, "", "service works for this factory"},
		"a missing tool": {func(w *world) {
			shelf, from := w.shelf()
			w.write(filepath.Join(shelf, "pen"), echoes("pen 3"))
			w.write(w.path("tools.toml"), toolOf("pen", "3", from+"pen", echoes("pen 3"), ""))
			w.commit(w.factory, "The tools")
			w.ok("apply")
		}, nil, "", "tool pen 3"},
		"a tool of another version": {func(w *world) {
			shelf, from := w.shelf()
			w.script(filepath.Join(w.stage, "bin/pen"), "echo pen 2")
			w.env = append(w.env, "PATH="+filepath.Join(w.stage, "bin")+":"+w.shellPath())
			w.write(filepath.Join(shelf, "pen"), echoes("pen 3"))
			w.write(w.path("tools.toml"), toolOf("pen", "3", from+"pen", echoes("pen 3"), ""))
			w.commit(w.factory, "The tools")
			w.ok("apply")
		}, nil, "", "tool pen 3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.install()
			what := cmp.Or(c.what, name)
			if n := w.finding(what); n.What != "" && n.Wrong() {
				t.Fatalf("before it is broken doctor says %+v", n)
			}
			c.breaks(w)
			if c.shows != "" {
				w.fixShows(what, c.gives, c.shows)
				return
			}
			w.mends(what, c.gives)
		})
	}
}

func (w *world) runsFix(n host.Finding, gives []string) (fix, out string, err error) {
	w.t.Helper()
	if n.Fault == "" || n.Fix == "" {
		w.t.Fatalf("doctor says %+v", n)
	}
	fix = n.Fix
	if gives != nil {
		fix = strings.Replace(fix, gives[0], strings.Replace(gives[1], "STAGE", w.stage, 1), 1)
	}
	out, err = w.does(fix)
	return fix, out, err
}

func (w *world) fixShows(what string, gives []string, want string) {
	w.t.Helper()
	if fix, out, _ := w.runsFix(w.finding(what), gives); !strings.Contains(out, want) {
		w.t.Errorf("%s does not show %q:\n%s", fix, want, out)
	}
}

func (w *world) mends(what string, gives []string) {
	w.t.Helper()
	var ran []string
	for n := w.finding(what); len(ran) == 0 || n.What != "" && n.Wrong(); n = w.finding(what) {
		fix, out, err := w.runsFix(n, gives)
		if err != nil || slices.Contains(ran, fix) {
			w.t.Fatalf("after %q, %s: %v\n%s\ndoctor said %+v", ran, fix, err, out, n)
		}
		ran = append(ran, fix)
		if strings.HasPrefix(fix, "kill ") {
			w.serving.Wait()
		}
		if set, is := strings.CutPrefix(fix, "export "); is {
			w.env = append(w.env, set)
		}
	}
}

func (w *world) startsAnew() {
	w.t.Helper()
	w.must(os.Rename(filepath.Join(w.factory, ".git"), filepath.Join(w.stage, "was")))
	w.git(w.factory, "init", "--quiet")
	w.git(w.factory, "add", "--all")
	w.git(w.factory, "commit", "--quiet", "--date", "2000-01-01T00:00:00Z", "-m", "Start anew")
}

func (w *world) spoils(name string) {
	w.t.Helper()
	w.must(os.RemoveAll(w.path("runtime")))
	w.write(w.path(name), "colour = \"red\"\n")
	w.commit(w.factory, "Spoil "+name)
}

func (w *world) lacksLinger() {
	w.t.Helper()
	w.without("linger")
	name, err := host.Username()
	w.must(err)
	w.script(filepath.Join(w.stage, "bin/sudo"), "test \"$*\" = \"loginctl enable-linger "+name+"\"\n: > \"$STAGE/system/linger\"")
	w.env = append(w.env, "PATH="+filepath.Join(w.stage, "bin")+":"+w.shellPath())
}

func (w *world) copied() {
	w.t.Helper()
	to := filepath.Join(filepath.Dir(w.stage), "copied")
	w.must(os.CopyFS(to, os.DirFS(w.factory)))
	w.factory = to
}

func TestTheNextCommandOfDoctorInstallsAndSignsInAnAgentProgram(t *testing.T) {
	t.Parallel()
	for program, c := range map[string]struct{ agent, from, signIn string }{
		"claude": {"coder", "https://claude.ai/install.sh", "auth login"},
		"grok":   {"reviewer", "https://x.ai/cli/install.sh", "login"},
		"agy":    {"planner", "https://antigravity.google/cli/install.sh", "login"},
	} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.install()
			bin := filepath.Join(w.stage, "bin")
			real, err := filepath.Abs("testdata/bin/" + program)
			w.must(err)
			w.env = append(w.env, "PATH="+bin+":"+testutil.SystemPath())
			w.script(filepath.Join(bin, "systemctl"), "exit 1")
			w.script(filepath.Join(w.stage, "program"), "if test \"$*\" = \""+c.signIn+"\"; then : > \"$STAGE/signed\"; exit; fi\n"+
				"test -e \"$STAGE/signed\" || { echo 'please sign in' >&2; exit 1; }\ntest ! -e \"$STAGE/fails\" || { echo 'API Error: 500' >&2; exit 1; }\nexec "+real+" \"$@\"")
			w.script(filepath.Join(bin, "curl"), "test \"$*\" = \"-fsSL "+c.from+"\"\necho 'mv \"$STAGE/program\" \"$STAGE/bin/"+program+"\"'")
			what := "agent " + c.agent + " in child"
			if n := w.finding(what); n.State != cloud.Failing || n.Fault != program+" is not on PATH" {
				t.Errorf("without the program doctor says %+v", n)
			}
			w.mends(what, nil)
			w.write(filepath.Join(w.stage, "fails"), "")
			w.fixShows(what, nil, "API Error: 500")
		})
	}
}

func TestTheNextCommandOfDoctorInstallsGitWithWhatTheMachineHas(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	real, err := exec.LookPath("git")
	w.must(err)
	bin := filepath.Join(w.stage, "bin")
	w.env = append(w.env, "PATH="+bin)
	w.script(filepath.Join(bin, "sudo"), "exec \"$@\"")
	w.script(filepath.Join(bin, "curl"), "echo \"the page $*\"")
	w.fixShows("git", nil, "the page -sSL https://git-scm.com/install/linux")
	for by, args := range map[string]string{"apt-get": "install -y git", "dnf": "install -y git", "apk": "add git", "pacman": "-S --noconfirm git", "zypper": "install -y git", "brew": "install git"} {
		w.script(filepath.Join(bin, by), "test \"$*\" = \""+args+"\"\n/bin/ln -s "+real+" \"$STAGE/bin/git\"")
		w.mends("git", nil)
		w.must(os.Remove(filepath.Join(bin, by)))
		w.must(os.Remove(filepath.Join(bin, "git")))
	}
}

func TestTheNextCommandOfDoctorMendsTheSignInOrShowsWhatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	type signed struct {
		*world
		cloud       *cloudStandIn
		server, hub *httptest.Server
		fails       *atomic.Bool
	}
	for name, c := range map[string]struct {
		breaks func(signed)
		gives  []string
		shows  string
		what   string
	}{
		"there is no sign-in":                       {func(s signed) { s.must(os.RemoveAll(filepath.Join(s.stage, ".config/satelle/sign-ins"))) }, nil, "", "sign-in"},
		"the sign-in is refused":                    {func(s signed) { s.cloud.forgets(func() { clear(s.cloud.hosts) }) }, nil, "", "sign-in"},
		"the factory is not there":                  {func(s signed) { s.cloud.forgets(func() { clear(s.cloud.events) }) }, nil, "", "sign-in"},
		"what is kept of the server cannot be read": {func(s signed) { s.write(s.path("runtime/joined.json"), "{") }, []string{"DUTY", "lead"}, "", "joined"},
		"the server is away":                        {func(s signed) { s.server.Close() }, nil, "curl: (", cloud.ServerName},
		"the server names no address of a hub":      {func(s signed) { s.cloud.names("http://hub.example") }, nil, "http://hub.example", "address"},
		"the hub is away":                           {func(s signed) { s.hub.Close() }, nil, "satelle-hub", cloud.HubName},
		"the hub fails":                             {func(s signed) { s.fails.Store(true) }, nil, "no copy of satelle-hub is heard", "sign-in"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := signed{world: newWorld(t), cloud: newCloud(t), fails: &atomic.Bool{}}
			serves := func(name string) *httptest.Server {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.URL.Path == cloud.HealthPath:
						json.NewEncoder(w).Encode(cloud.Health{Name: name, Database: true})
					case r.URL.Path == cloud.HeadPath && s.fails.Load():
						w.WriteHeader(http.StatusBadGateway)
					default:
						s.cloud.answers.ServeHTTP(w, r)
					}
				}))
				t.Cleanup(server.Close)
				return server
			}
			s.server, s.hub = serves(cloud.ServerName), serves(cloud.HubName)
			s.cloud.names(s.hub.URL)
			s.cloud.services = &cloud.Services{}
			s.install()
			s.ok("login", s.server.URL)
			s.ok("join", "--as", "lead", "--no-service")
			if n := s.finding("sign-in"); !n.Works || n.Missed {
				t.Fatalf("before it is broken doctor says %+v", n)
			}
			c.breaks(s)
			if c.shows != "" {
				s.fixShows(c.what, c.gives, c.shows)
				return
			}
			s.mends(c.what, c.gives)
			if n := s.finding("sign-in"); !n.Works || n.Missed {
				t.Errorf("after it is mended doctor says %+v", n)
			}
		})
	}
}

func (s *cloudStandIn) forgets(what func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	what()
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
	if entries := w.standsAsInStatus(all); len(entries) != 6 {
		t.Errorf("the work that stands still has %+v", entries)
	}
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
