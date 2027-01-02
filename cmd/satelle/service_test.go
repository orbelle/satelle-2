package main

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	serviceLog = "service.log"
	oneAgent   = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"coder\"\npass = \"last\"\n[steps.last]\nend = true\n"
	oneCommand = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
	passes     = `echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'` + "\n"
	works      = "cat > /dev/null\nif test -z \"${SATELLE_ITEM:-}\"; then\n" + passes + "exit\nfi\n"
)

func (w *world) unit() string { return filepath.Join(w.stage, ".config/systemd/user/satelle.service") }

func (w *world) setting(name string) {
	w.t.Helper()
	w.write(filepath.Join(w.stage, "system", name), "")
}

func (w *world) shell(path string) {
	w.t.Helper()
	w.script(filepath.Join(w.stage, "shell"), `PATH=$(cat "$STAGE/path")
export PATH
while test "$1" != -c; do shift; done
eval "$2"
echo asked >> "$STAGE/shells"
`)
	w.write(filepath.Join(w.stage, "path"), path)
	w.env = append(w.env, "SHELL="+filepath.Join(w.stage, "shell"))
}

func (w *world) shellPath() string {
	i := slices.IndexFunc(w.env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	return strings.TrimPrefix(w.env[i], "PATH=")
}

func (w *world) install() string {
	w.t.Helper()
	w.setting("linger")
	w.shell(w.shellPath())
	return w.ok("service", "install")
}

func (w *world) small(name, flow string, more ...string) *world {
	w.t.Helper()
	other := *w
	other.factory = filepath.Join(filepath.Dir(w.stage), name)
	files := []string{"satelle.toml", "name = \"" + name + "\"\n[machine]\n", "machines.toml", "max_stories = 1\n", ".gitignore", "/runtime/\n",
		"workflows/small.toml", flow, "workflows/rules.toml", "[[workflows.rule]]\nworkflow = \"small\"\n", "skills/coder.md", "Do it.\n",
		"agents.toml", "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"60s\"\n"}
	files = append(files, more...)
	for i := 0; i < len(files); i += 2 {
		other.write(other.path(files[i]), files[i+1])
	}
	other.hadPlaces()
	for _, script := range []string{"small", "send", "reply"} {
		text := map[string]string{"small": "echo it is so\n", "send": "echo sent\n",
			"reply": "echo reply >> \"$STAGE/order\"\ntest -e \"$STAGE/answer\" || exit 75\n"}[script]
		other.script(other.path("scripts/"+script), text)
	}
	other.commit(other.factory, "Start")
	return &other
}

func (w *world) end(id string) {
	w.t.Helper()
	w.until(id+" ends", func() bool { return w.items()[id].Ended })
}

func (w *world) logged(want ...string) {
	w.t.Helper()
	w.until(fmt.Sprintf("the service says %q", want), func() bool {
		said := w.read(serviceLog)
		return !slices.ContainsFunc(want, func(s string) bool { return !strings.Contains(said, s) })
	})
}

func (w *world) whatServes(path string) (said string) {
	w.t.Helper()
	w.until("serve says what it runs", func() bool {
		data, err := os.ReadFile(path)
		said = string(data)
		return err == nil
	})
	return said
}

type booted struct {
	w      *world
	mu     sync.Mutex
	cmd    *exec.Cmd
	over   bool
	starts int
	ended  chan struct{}
}

func (w *world) boot() *booted {
	w.t.Helper()
	unit, err := os.ReadFile(w.unit())
	w.must(err)
	plain := strings.NewReplacer(`%%`, `%`)
	env := []string{"HOME=" + w.stage, "STAGE=" + w.stage, "PATH=" + testutil.SystemPath(), testutil.ReapEnv + "=" + os.Getenv(testutil.ReapEnv), testutil.CoverEnv + "=" + os.Getenv(testutil.CoverEnv)}
	for _, e := range regexp.MustCompile(`(?m)^Environment="(.*)"$`).FindAllStringSubmatch(string(unit), -1) {
		env = append(env, plain.Replace(e[1]))
	}
	exe := regexp.MustCompile(`(?m)^ExecStart="(.*)" service run$`).FindStringSubmatch(string(unit))
	if exe == nil {
		w.t.Fatalf("the unit starts nothing:\n%s", unit)
	}
	log, err := os.OpenFile(filepath.Join(w.stage, serviceLog), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	w.must(err)
	b := &booted{w: w, ended: make(chan struct{})}
	start := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.over {
			return false
		}
		b.starts++
		b.cmd = exec.Command(plain.Replace(exe[1]), "service", "run")
		b.cmd.Dir, b.cmd.Env, b.cmd.Stderr = w.stage, env, log
		if err := b.cmd.Start(); err != nil {
			w.t.Errorf("the service does not start: %v", err)
			return false
		}
		return true
	}
	running := start()
	go func() {
		defer close(b.ended)
		defer log.Close()
		for running {
			b.cmd.Wait()
			running = start()
		}
	}()
	w.t.Cleanup(func() {
		b.end()
		if w.t.Failed() {
			w.t.Logf("the service said:\n%s\nand the work:\n%s", w.read(serviceLog), w.read("order"))
		}
	})
	return b
}

func (b *booted) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.starts
}

func (b *booted) end() { b.endsBy(syscall.SIGTERM) }

func (b *booted) endsBy(sent os.Signal) *os.ProcessState {
	b.mu.Lock()
	b.over = true
	if b.cmd.Process != nil {
		b.cmd.Process.Signal(sent)
	}
	b.mu.Unlock()
	<-b.ended
	return b.cmd.ProcessState
}

func (w *world) changing() (calls []string) {
	for call := range strings.Lines(w.read("system/calls")) {
		if regexp.MustCompile(`daemon-reload|enable |start|disable`).MatchString(call) && !strings.Contains(call, "is-enabled") {
			calls = append(calls, strings.TrimSpace(call))
		}
	}
	return calls
}

func TestInstallMakesStartsAndNamesTheServiceAndASecondTimeChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	out := w.install()
	for _, want := range []string{"wrote " + w.unit(), "enabled the service", "started the service", w.factory + " is given to the service"} {
		if !strings.Contains(out, want) {
			t.Errorf("install does not say %q:\n%s", want, out)
		}
	}
	want := []string{"systemctl --user daemon-reload", "systemctl --user enable satelle.service", "systemctl --user start satelle.service"}
	if got := w.changing(); !slices.Equal(got, want) {
		t.Fatalf("install called %v", got)
	}
	before, err := os.Stat(w.unit())
	w.must(err)
	if out := w.ok("service", "install"); out != "the service is already right" {
		t.Errorf("the second time install says:\n%s", out)
	}
	after, err := os.Stat(w.unit())
	w.must(err)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || len(w.changing()) != len(want) {
		t.Errorf("the second time it changed something: %v", w.changing())
	}
	w.write(w.unit(), "[Service]\nExecStart=/bin/false\n")
	if out := w.ok("service", "install"); !strings.Contains(out, "stopped the service and started it as it is defined now") {
		t.Errorf("a wrong definition is mended with:\n%s", out)
	}
	if calls := w.changing(); calls[len(calls)-1] != "systemctl --user restart satelle.service" {
		t.Errorf("a wrong definition is mended by %v", calls)
	}
	w.env = append(w.env, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	for _, act := range []string{"install", "remove", "add", "drop", "run"} {
		w.refused("service "+act+" is refused: this is an agent's session", "service", act)
	}
}

func TestInstallThatFailedOnTheWayIsFinishedByTheNext(t *testing.T) {
	t.Parallel()
	for _, verb := range []string{"daemon-reload", "restart"} {
		t.Run(verb, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.install()
			w.write(w.unit(), "[Service]\nExecStart=/bin/false\n")
			w.setting("fails-" + verb)
			w.refused(verb+" fails", "service", "install")
			w.wants("the old definition still runs", map[string]string{there: mend})
			w.refused(verb+" fails", "service", "install")
			w.without("fails-" + verb)
			before := len(w.changing())
			if out := w.ok("service", "install"); !strings.Contains(out, "stopped the service and started it as it is defined now") {
				t.Errorf("the next install says:\n%s", out)
			}
			want := []string{"systemctl --user daemon-reload", "systemctl --user restart satelle.service"}
			if got := w.changing()[before:]; !slices.Equal(got, want) {
				t.Errorf("the next install called %v", got)
			}
			w.wants("mended", map[string]string{})
			if out := w.ok("service", "install"); out != "the service is already right" {
				t.Errorf("after that install says:\n%s", out)
			}
		})
	}
}

func TestRemoveTakesTheServiceAwayAndLeavesTheFactories(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	before, list := w.snapshot(), w.read(".config/satelle/factories/list.json")
	if out := w.ok("service", "remove"); !strings.Contains(out, "stopped the service") {
		t.Errorf("remove says %s", out)
	}
	if _, err := os.Stat(w.unit()); err == nil || w.read("system/active") != "" || !slices.Contains(w.changing(), "systemctl --user disable --now satelle.service") {
		t.Errorf("the service is still there: %v", w.changing())
	}
	if w.snapshot() != before || w.read(".config/satelle/factories/list.json") != list || !strings.Contains(list, w.factory) {
		t.Errorf("remove changed a factory or the list:\n%s", list)
	}
	if out := w.ok("service", "remove"); out != "there is no service to remove" {
		t.Errorf("the second time remove says %s", out)
	}
}

func TestTheServiceWorksForEveryFactoryAndAGoneOrRefusedOneStopsNoOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	all := map[string]*world{}
	for _, name := range []string{"gone", "unknown", "broken", "one", "two"} {
		all[name] = w.small(name, oneCommand)
		all[name].ok("apply")
		all[name].ok("service", "add")
	}
	w.must(os.RemoveAll(all["gone"].factory))
	unknown := all["unknown"]
	waiting := unknown.story("A story that waits", "a text", "")
	exported := unknown.path("runtime/commits/" + unknown.git(unknown.factory, "rev-parse", "HEAD") + "/satelle.toml")
	text, err := os.ReadFile(exported)
	w.must(err)
	w.write(exported, "colour = \"red\"\n"+string(text))
	w.must(os.WriteFile(all["broken"].path("runtime/ledger.db"), []byte("this is no ledger, and it is long enough to look at"), 0o600))
	w.factory = w.stage
	w.install()
	w.boot()
	for _, name := range []string{"one", "two"} {
		all[name].end(all[name].story("A story", "a text", ""))
	}
	w.logged(all["gone"].factory+": there is no factory here now", unknown.factory+": its applied .satelle is refused, and its work waits: satelle.toml: unknown key colour",
		all["broken"].factory+": "+all["broken"].path("runtime/ledger.db")+": ")
	w.must(os.WriteFile(exported, text, 0o644))
	unknown.end(waiting)
}

func TestTheLogOfTheServiceSaysOnceWhichCommandMadeTheStateAgainAndWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t).small("one", oneCommand, "satelle.toml", "name = \"one\"\n[session]\ngone_after = \"1h\"\n[machine]\n").asSession()
	w.ok("apply")
	w.ok("service", "add")
	w.install()
	w.boot()
	id := w.story("A story", "a text", "")
	w.end(id)
	state := w.path("runtime/state.db")
	w.must(os.Remove(state))
	w.write(filepath.Join(state, "in the way"), "x")
	w.ok("story", "ls")
	w.logged("satelle story ls at ")
	w.must(os.RemoveAll(state))
	w.ok("story", "show", id)
	w.logged("satelle story show at ")
	w.must(os.Remove(state))
	w.refused("satelle COMMAND", "story", "SECRETWORD")
	w.query(fromEvent(1))
	w.ok("log")
	w.logged("satelle log at ")
	var lines []string
	for line := range strings.Lines(w.read(serviceLog)) {
		if strings.Contains(line, "the state was made again") {
			lines = append(lines, line)
		}
	}
	want := [][2]string{{"story ls", "state.db cannot be opened or read: .+"}, {"story show", "there is no state.db"}, {"log", "there is no state.db"}}
	if len(lines) != len(want) {
		t.Fatalf("%d commands made the state again, and the log says %q", len(want), lines)
	}
	for i, c := range want {
		form := `^\S+ ` + regexp.QuoteMeta(w.factory) + `: the state was made again for satelle ` + c[0] + ` at \d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\S*Z: ` + c[1] + `\n$`
		if !regexp.MustCompile(form).MatchString(lines[i]) {
			t.Errorf("the log says %q for %s", lines[i], c[0])
		}
	}
}

func TestAFactoryGivenBeforeItsFirstApplyIsWorkedForAfterIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	early := w.small("early", oneCommand)
	w.must(os.RemoveAll(early.path("runtime")))
	if out := early.ok("service", "add"); !strings.Contains(out, "nothing is applied yet") {
		t.Errorf("add says %s", out)
	}
	early.install()
	early.boot()
	early.logged(early.factory + ": nothing is applied yet")
	if _, err := os.Stat(early.path("runtime")); err == nil {
		t.Error("the service made something in a factory with nothing applied")
	}
	early.ok("apply")
	early.end(early.story("A story", "a text", ""))
	early.ok("service", "drop")
	early.logged(early.factory + ": it was taken from the service")
	early.until("nobody serves it", func() bool { return !early.status().Serving })
	early.refused("was not given to the service", "service", "drop", early.factory)
}

func TestProgramsAreFoundAsInALoginShellAndAfterAnUpdate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := w.small("small", oneAgent)
	f.ok("apply")
	f.install()
	old, updated := filepath.Join(w.stage, "agents-1"), filepath.Join(w.stage, "agents-2")
	f.script(filepath.Join(old, "claude"), works+"echo \"$0\" >> \"$STAGE/agents\"\n"+passes)
	w.write(filepath.Join(w.stage, "path"), old+":"+testutil.SystemPath())
	f.boot()
	f.end(f.story("One", "a text", ""))
	w.write(filepath.Join(w.stage, "path"), updated+":"+testutil.SystemPath())
	asked := w.read("shells")
	w.must(os.Rename(old, updated))
	w.until("the login shell is asked again", func() bool { return w.read("shells") != asked })
	f.end(f.story("Two", "a text", ""))
	if got, want := w.read("agents"), old+"/claude\n"+updated+"/claude\n"; got != want {
		t.Errorf("the agents that worked are\n%s", got)
	}
}

func TestInstallNamesTheSettingForBootAndDoesNotTryIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	out := w.ok("service", "install")
	if !strings.Contains(out, "does not start at boot yet") || !strings.Contains(out, "sudo loginctl enable-linger ") {
		t.Errorf("install says:\n%s", out)
	}
	if calls := w.read("system/calls"); strings.Contains(calls, "enable-linger") || !strings.Contains(calls, "--property=Linger") {
		t.Errorf("install called:\n%s", calls)
	}
}

func TestTheServiceWaitsForAServeByHandAndSaysSo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := w.small("small", oneAgent)
	f.ok("apply")
	bin := filepath.Join(w.stage, "bin")
	f.script(filepath.Join(bin, "claude"), works+"echo begin >> \"$STAGE/order\"\nwhile test ! -e \"$STAGE/open\"; do sleep 0.1; done\n"+passes)
	f.env = append(slices.Clone(f.env), "PATH="+bin+":"+f.shellPath())
	id := f.story("One", "a text", "")
	f.serve()
	f.until("the agent works", func() bool { return w.read("order") != "" })
	const waits = "a serve started by hand works for this factory, and the service waits until it ends"
	if out := f.install(); !strings.Contains(out, f.factory+": "+waits) {
		t.Errorf("install says:\n%s", out)
	}
	w.write(filepath.Join(w.stage, "path"), bin+":"+testutil.SystemPath())
	f.boot()
	f.logged(f.factory + ": " + waits)
	if out := f.ok("status"); !strings.Contains(out, waits) || f.status().Service.Serves != "hand" {
		t.Errorf("status says:\n%s", out)
	}
	w.write(filepath.Join(w.stage, "open"), "")
	f.end(id)
	f.stop()
	f.logged(f.factory + ": the service works for this factory")
	next := f.story("Two", "a text", "")
	f.end(next)
	if n := len(f.entries("", "started")); n != 2 || w.read("order") != "begin\nbegin\n" {
		t.Errorf("%d steps were started, and the agents did:\n%s", n, w.read("order"))
	}
	f.refused("serve already runs for this factory", "serve")
}

func (w *world) places(n int) {
	w.t.Helper()
	w.write(filepath.Join(w.stage, ".config/satelle/machine.toml"), fmt.Sprintf("items = %d\n", n))
}

const usesOfBoth = "\ncrowded uses memory not known and processors not known\nsingle uses memory not known and processors not known\nsatelle itself and what cannot be told apart: "

func TestASingleStoryStartsAtTheNextFreePlaceBesideABusyFactory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const script = "echo \"$SATELLE_ITEM\" >> \"$STAGE/order\"\nwhile test ! -e \"$STAGE/open-$SATELLE_ITEM\"; do sleep 0.1; done\n"
	crowded := w.small("crowded", oneCommand, "machines.toml", "max_stories = 3\n")
	single := w.small("single", oneCommand)
	for _, f := range []*world{crowded, single} {
		f.script(f.path("scripts/small"), script)
		f.commit(f.factory, "Work long")
		f.ok("apply")
	}
	crowded.install()
	single.ok("service", "add")
	w.boot()
	order := func() []string { return strings.Fields(w.read("order")) }
	opens := func(id string) { w.write(filepath.Join(w.stage, "open-"+id), "") }
	var many []string
	for i := range 6 {
		many = append(many, crowded.story(fmt.Sprintf("Many %d", i), "a text", ""))
	}
	crowded.until("the busy factory has every place", func() bool { return len(order()) == 3 })
	one := single.story("Single", "a text", "")
	single.until("the single story waits for a place", func() bool {
		return slices.ContainsFunc(single.status().Places, func(l host.Line) bool {
			return l.Item == one && strings.Contains(l.What, "it has 3, this factory holds 0 and others hold 3")
		})
	})
	for f, want := range map[*world]string{crowded: "this machine has 3 of at most 3, this factory holds 3 and others hold 0", single: "this machine has 3 of at most 3, this factory holds 0 and others hold 3"} {
		other := map[*world]*world{crowded: single, single: crowded}[f]
		if out := f.ok("status"); !strings.Contains(out, want) || !strings.Contains(out, usesOfBoth) || strings.Contains(out, other.factory) || strings.Contains(strings.Replace(out, usesOfBoth, "", 1), filepath.Base(other.factory)) {
			t.Errorf("status does not say %q and %q, or names the other factory elsewhere:\n%s", want, usesOfBoth, out)
		}
	}
	before := order()
	opens(before[0])
	w.until("the next work starts", func() bool { return len(order()) > 3 })
	if got := order(); got[3] != one {
		t.Errorf("the place that was free went to %s, and not to the single story %s: %v", got[3], one, got)
	}
	if items := crowded.items(); items[before[1]].Ended || items[before[2]].Ended || len(crowded.entries("", "lapsed")) != 0 {
		t.Error("work that ran was stopped for the single story")
	}
	opens(one)
	single.end(one)
	for _, id := range many {
		opens(id)
	}
	for _, id := range many {
		crowded.end(id)
	}
}

func TestAFactoryWithoutAPlaceBeginsWhenTheFirstRunOfABusyOneEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const script = "echo \"$SATELLE_ITEM\" >> \"$STAGE/order\"\nwhile test ! -e \"$STAGE/open-$SATELLE_ITEM\"; do sleep 0.1; done\n"
	limited := strings.Replace(oneCommand, "command = \"small\"\n", "command = \"small\"\nlimit = \"2h\"\n", 1)
	busy := w.small("crowded", limited, "machines.toml", "max_stories = 4\n")
	single := w.small("single", oneCommand)
	for _, f := range []*world{busy, single} {
		f.script(f.path("scripts/small"), script)
		f.commit(f.factory, "Work long")
		f.ok("apply")
	}
	w.places(4)
	busy.install()
	single.ok("service", "add")
	w.boot()
	order := func() []string { return strings.Fields(w.read("order")) }
	opens := func(id string) { w.write(filepath.Join(w.stage, "open-"+id), "") }
	for i := range 4 {
		busy.story(fmt.Sprintf("Many %d", i), "a text", "")
	}
	busy.until("the busy factory has every place", func() bool { return len(order()) == 4 })
	w.places(1)
	one := single.story("Single", "a text", "")
	said := regexp.MustCompile(`it has 1, this factory holds 0 and others hold 4; another factory holds the place, and the next one passes on by (\S+) at the latest; 0 other factories get theirs before`)
	single.until("status says by when the next place passes on", func() bool { return said.MatchString(single.ok("status")) })
	out := single.ok("status")
	if !strings.Contains(out, usesOfBoth) || strings.Contains(out, busy.factory) || strings.Contains(strings.Replace(out, usesOfBoth, "", 1), filepath.Base(busy.factory)) {
		t.Errorf("status does not say %q, or names the other factory elsewhere:\n%s", usesOfBoth, out)
	}
	by, err := time.Parse(time.RFC3339, said.FindStringSubmatch(out)[1])
	if left := time.Until(by); err != nil || left < 110*time.Minute || left > 2*time.Hour+time.Second {
		t.Errorf("the next place passes on in %s: %v", left, err)
	}
	before := order()
	opens(before[2])
	single.until("the single story begins", func() bool { return len(order()) == 5 })
	if got := order()[4]; got != one {
		t.Errorf("%s began, and not %s", got, one)
	}
	items := busy.items()
	for _, id := range []string{before[0], before[1], before[3]} {
		if items[id].Ended {
			t.Errorf("%s was stopped", id)
		}
	}
	if status := single.ok("status"); !strings.Contains(status, "this factory holds 1 and others hold 3") {
		t.Errorf("status says\n%s", status)
	}
	opens(one)
	single.end(one)
	for _, id := range before {
		opens(id)
	}
	for _, id := range before {
		busy.end(id)
	}
	if n := len(busy.entries("", "lapsed")); n != 0 {
		t.Errorf("%d runs were lost", n)
	}
}

func TestAReplacedProgramIsTakenWhenTheWorkUnderWayHasEndedInEveryFactory(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, unable)
	const as = `$(grep -o '"Version":"satelle [0-9.]*' "$SATELLE_FACTORY/.satelle/runtime/serve.json") >> "$STAGE/order"` + "\n"
	f := w.small("small", oneAgent, "workflows/asked.toml", "name = \"asked\"\nstart = \"first\"\n[steps.first]\ngates = [\"asked\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml", "[gates.asked]\nask = \"send\"\nanswer = \"reply\"\nlimit = \"1h\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
	f.script(f.path("scripts/reply"), "echo reply "+as+"test -e \"$STAGE/answer\" || exit 75\n")
	f.commit(f.factory, "Say who looks")
	hasty := w.small("hasty", oneCommand, "satelle.toml", "name = \"hasty\"\n[machine]\nchange_wait = \"1s\"\n")
	hasty.script(hasty.path("scripts/small"), "echo hasty "+as+"while test ! -e \"$STAGE/open\"; do sleep 0.1; done\n")
	hasty.commit(hasty.factory, "Work long")
	bin := filepath.Join(w.stage, "bin")
	f.script(filepath.Join(bin, "claude"), works+"echo begin >> \"$STAGE/order\"\nwhile test ! -e \"$STAGE/open\"; do sleep 0.1; done\n"+passes)
	w.places(2)
	f.shell(bin + ":" + testutil.SystemPath())
	f.ok("apply")
	f.ok("service", "install")
	hasty.ok("apply")
	hasty.ok("service", "add")
	b := f.boot()
	pid := b.cmd.Process.Pid
	asked := f.story("Asked", "a text", `category = "letter"`)
	f.until("the gate is looked at", func() bool { return strings.Contains(w.read("order"), "reply") })
	one, late := f.story("One", "a text", ""), hasty.story("Late", "a text", "")
	f.until("both factories work", func() bool {
		return strings.Contains(w.read("order"), "begin") && strings.Contains(w.read("order"), "hasty")
	})
	two := f.story("Two", "a text", "")
	f.ok("update")
	for _, one := range []*world{f, hasty} {
		one.until("serve waits", func() bool { return one.status().Change != nil })
	}
	hasty.until("the time of one factory is over", func() bool {
		c := hasty.status().Change
		return c == nil || c.Until != nil && time.Now().After(c.Until.Add(time.Second))
	})
	if s := hasty.status(); !s.Serving || len(s.Runs) != 1 || len(hasty.entries("", "lapsed")) != 0 {
		t.Errorf("work was cut off while the service waits for another factory: %+v", s)
	}
	before := w.read("order")
	w.write(filepath.Join(w.stage, "open"), "")
	f.logged("satelle 2.9.2 commit 0123abcd release\n")
	f.end(two)
	w.write(filepath.Join(w.stage, "answer"), "")
	f.end(asked)
	hasty.end(late)
	for line := range strings.Lines(strings.TrimPrefix(w.read("order"), before)) {
		if strings.HasPrefix(line, "reply") && !strings.Contains(line, "satelle 2.9.2") {
			t.Errorf("an answer was looked for before the change: %s", line)
		}
	}
	if !f.items()[one].Ended || len(f.entries("", "lapsed"))+len(hasty.entries("", "lapsed")) != 0 || strings.Count(w.read("order"), "begin") != 2 || strings.Count(w.read("order"), "hasty") != 1 {
		t.Errorf("work was lost or done twice:\n%s\n%s", f.ok("log"), hasty.ok("log"))
	}
	if b.count() != 1 || b.cmd.Process.Pid != pid || f.status().Service.Serves != "service" {
		t.Errorf("the service was started %d times", b.count())
	}
}

func TestWhatRunsInEveryFactoryOfTheServiceGoesOnUnderTheNewProgram(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	const waits = "while test ! -e \"$STAGE/open\"; do sleep 0.1; done\n"
	f := w.small("small", oneAgent, "machines.toml", "max_stories = 2\n")
	other := w.small("other", oneCommand)
	other.script(other.path("scripts/small"), "echo script >> \"$STAGE/order\"\n"+waits)
	other.commit(other.factory, "Work long")
	bin := filepath.Join(w.stage, "bin")
	f.script(filepath.Join(bin, "claude"), works+"echo \"agent $SATELLE_ITEM\" >> \"$STAGE/order\"\ntest -e \"$STAGE/first\" || { touch \"$STAGE/first\"; "+strings.TrimSpace(waits)+"; }\n"+passes)
	w.places(3)
	f.shell(bin + ":" + testutil.SystemPath())
	f.ok("apply")
	f.ok("service", "install")
	other.ok("apply")
	other.ok("service", "add")
	b := f.boot()
	pid := b.cmd.Process.Pid
	one, long := f.story("One", "a text", ""), other.story("Long", "a text", "")
	f.until("both factories work", func() bool {
		return strings.Contains(w.read("order"), "agent "+one) && strings.Contains(w.read("order"), "script")
	})
	f.ok("update")
	f.logged("satelle 2.9.2 commit 0123abcd release\n")
	two := f.story("Two", "a text", "")
	f.end(two)
	if f.items()[one].Ended || other.items()[long].Ended {
		t.Error("what ran has ended")
	}
	w.write(filepath.Join(w.stage, "open"), "")
	f.end(one)
	other.end(long)
	if got := w.read("order"); strings.Count(got, "agent "+one) != 1 || strings.Count(got, "script") != 1 || len(f.entries("", "lapsed"))+len(other.entries("", "lapsed")) != 0 {
		t.Errorf("work was lost or done twice:\n%s\n%s\n%s", got, f.ok("log"), other.ok("log"))
	}
	if b.count() != 1 || b.cmd.Process.Pid != pid || f.status().Service.Serves != "service" {
		t.Errorf("the service was started %d times", b.count())
	}
}

func TestTheServiceDoesNotTakeAProgramThatDoesNotRun(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	f := w.small("small", oneCommand)
	f.ok("apply")
	f.install()
	b := f.boot()
	f.end(f.story("One", "a text", ""))
	kept := w.program + ".kept"
	w.must(os.Rename(w.program, kept))
	f.script(w.program+".broken", "echo it is broken >&2\nexit 1\n")
	w.must(os.Rename(w.program+".broken", w.program))
	f.program = kept
	f.logged("the service stays as it is: " + w.program + " does not run")
	f.end(f.story("Two", "a text", ""))
	if b.count() != 1 || f.status().Change != nil {
		t.Errorf("the service was started %d times, and %+v", b.count(), f.status().Change)
	}
	data, err := os.ReadFile(f.path("runtime/serve.json"))
	w.must(err)
	w.must(os.Rename(kept, w.program))
	f.program = w.program
	f.write(f.path("runtime/serve.json"), strings.Replace(string(data), older, "2.9.0", 1))
	if said := f.finding("serve"); said.Works || said.Fix != "satelle service remove && satelle service install" {
		t.Errorf("doctor says of a service of another version %+v", said)
	}
}

func (w *world) faults() map[string]string {
	w.t.Helper()
	found := map[string]string{}
	for _, p := range w.status().Service.Parts {
		if !p.Works {
			found[p.What] = p.Fix
		}
	}
	text, _ := w.run("doctor")
	status := w.ok("status")
	for what, fix := range found {
		if !strings.Contains(text, "fault  "+what+": ") || !strings.Contains(text, "fix: "+fix) || !strings.Contains(status, ": "+fix) {
			w.t.Errorf("%s with %q is not in doctor or status:\n%s\n%s", what, fix, text, status)
		}
	}
	cmd := w.command("doctor", "--json")
	out, _ := cmd.Output()
	for what := range found {
		if !strings.Contains(string(out), strconv.Quote(what)) {
			w.t.Errorf("doctor --json does not name %s", what)
		}
	}
	if n := strings.Count(text, "fault  service"); n != len(found) {
		w.t.Errorf("doctor finds %d faults of the service, and status %v:\n%s", n, found, text)
	}
	return found
}

const (
	there, runs, boots, given = "service", "service runs", "service starts at boot", "service works for this factory"
	mend, add                 = "satelle service install", "satelle service add"
)

func (w *world) wants(when string, want map[string]string) {
	w.t.Helper()
	if got := w.faults(); !maps.Equal(got, want) {
		w.t.Errorf("%s: %v, and not %v", when, got, want)
	}
}

func linger(t *testing.T) string {
	t.Helper()
	name, err := host.Username()
	if err != nil {
		t.Fatal(err)
	}
	return "sudo loginctl enable-linger " + name
}

func (w *world) without(name string) {
	w.t.Helper()
	w.must(os.Remove(filepath.Join(w.stage, "system", name)))
}

func TestStatusAndDoctorNameTheServiceAndTheCommandThatMendsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.setting("linger")
	w.wants("absent", map[string]string{there: mend, runs: mend, boots: mend, given: add})
	w.install()
	w.wants("all well", map[string]string{})
	if out := w.ok("status"); !strings.Contains(out, "the service runs, starts at boot, and works for this factory") {
		t.Errorf("status says:\n%s", out)
	}
	w.without("active")
	w.wants("stopped", map[string]string{runs: mend})
	w.setting("active")
	w.without("enabled")
	w.wants("not enabled", map[string]string{boots: mend})
	w.ok("service", "install")
	w.without("linger")
	w.wants("not at boot", map[string]string{boots: linger(t)})
	w.setting("linger")
	w.ok("service", "drop")
	w.wants("not listed", map[string]string{given: add})
	w.ok("service", "add")
	w.write(w.unit(), "[Service]\n")
	w.wants("another definition", map[string]string{there: mend})
	w.ok("service", "install")
	w.wants("mended", map[string]string{})
	w.setting("broken")
	w.wants("no answer", map[string]string{runs: mend, boots: mend})
	if out := w.ok("status"); !strings.Contains(out, "Failed to connect to bus") {
		t.Errorf("status does not say what systemctl says:\n%s", out)
	}
	fresh := w.small("fresh", oneCommand)
	out, err := fresh.run("status")
	if err == nil || !strings.Contains(out, given+": ") || !strings.Contains(out, "nothing is applied yet") {
		t.Errorf("status of a factory with nothing applied: %v\n%s", err, out)
	}
}

func TestFaultsOfTheServiceThatComeTogetherAreEachNamed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	w.without("active")
	w.without("linger")
	w.ok("service", "drop")
	w.wants("stopped, no linger and not listed", map[string]string{runs: mend, boots: linger(t), given: add})
	w.ok("service", "remove")
	w.wants("absent as well", map[string]string{there: mend, runs: mend, boots: mend + " && " + linger(t), given: add})
}

func TestTheTestsReachNoRealServiceManager(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	stand, err := filepath.Abs("testdata/bin")
	w.must(err)
	for _, name := range []string{"systemctl", "busctl", "loginctl", "launchctl", "defaults"} {
		cmd := exec.Command("sh", "-c", "command -v "+name)
		cmd.Env = w.env
		if out, _ := cmd.Output(); strings.TrimSpace(string(out)) != filepath.Join(stand, name) {
			t.Errorf("%s is %s", name, out)
		}
	}
	if i := slices.IndexFunc(w.env, func(e string) bool { return strings.HasPrefix(e, "XDG_") }); i >= 0 {
		t.Errorf("the tests know %s of this machine", w.env[i])
	}
	w.install()
	b := w.boot()
	w.logged(w.factory + ": the service works for this factory")
	b.end()
	w.ok("service", "remove")
	if left, _ := filepath.Glob(filepath.Dir(w.unit()) + "/*"); len(left) != 0 || !gone(b.cmd.Process.Pid) {
		t.Errorf("these are left: %v, and process %d", left, b.cmd.Process.Pid)
	}
}

func (w *world) serviceOfAnother() (theirs string) {
	w.t.Helper()
	built, err := stamped()
	w.must(err)
	theirs = filepath.Join(filepath.Dir(w.stage), "their tools", "satelle")
	w.must(os.Mkdir(filepath.Dir(theirs), 0o755))
	w.must(os.Link(built[older], theirs))
	own := w.program
	w.program = theirs
	w.install()
	w.program = own
	return theirs
}

func (w *world) replaceProgram(path, text string) {
	w.t.Helper()
	w.script(path+".next", text)
	w.must(os.Rename(path+".next", path))
}

func TestAServiceOfAnotherCopyIsNoFault(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs := w.serviceOfAnother()
	w.wants("another copy runs", map[string]string{})
	want := "it runs " + theirs + ", " + line(older)
	out, _ := w.run("doctor")
	if status := w.ok("status"); !strings.Contains(status, want) || !strings.Contains(out, "ok     service: "+want) ||
		!strings.Contains(status, "the service runs, starts at boot, and works for this factory") {
		t.Errorf("status and doctor do not say %q:\n%s\n%s", want, status, out)
	}
	w.without("active")
	w.wants("stopped", map[string]string{runs: "'" + theirs + "' service install"})
	w.setting("active")
	w.write(w.unit()+".pending", "")
	w.wants("not started since it was written", map[string]string{there: "'" + theirs + "' service install"})
}

func TestAnotherCopyThatCannotWorkIsAFault(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs := w.serviceOfAnother()
	built, err := stamped()
	w.must(err)
	const anew = "satelle service install --replace"
	for _, act := range []string{"story", "check"} {
		w.replaceProgram(theirs, "if test \"$1\" = "+act+"; then echo first >&2; echo \"it knows no "+act+" of this kind\" >&2; exit 1; fi\nexec "+built[older]+" \"$@\"")
		w.wants("it refuses "+act, map[string]string{there: "'" + theirs + "' update, or " + anew})
		if said := w.finding(there).Fault; said != "it runs "+theirs+", "+line(older)+", which cannot work for this factory: it knows no "+act+" of this kind" {
			t.Errorf("doctor says %s", said)
		}
	}
	w.must(os.Remove(theirs))
	w.wants("it is gone", map[string]string{there: anew})
	if said := w.finding(there).Fault; !strings.Contains(said, theirs) {
		t.Errorf("doctor does not name %s: %s", theirs, said)
	}
	w.without("active")
	w.wants("it is gone and stopped", map[string]string{there: anew, runs: anew})
}

func TestDoctorAsksAnotherCopyOnlyAboutACopyOfTheLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs := w.serviceOfAnother()
	built, err := stamped()
	w.must(err)
	w.story("A story", "a text", "")
	w.replaceProgram(theirs, "echo \"$PWD|${SATELLE_FACTORY:-}|$*\" >> \"$STAGE/asked\"\nexec "+built[older]+" \"$@\"")
	w.env = append(w.env, "SATELLE_FACTORY="+w.factory)
	ledger := w.path("runtime/ledger.db")
	w.must(os.Chmod(ledger, 0o644))
	before := w.snapshot()
	if said := w.finding(there); !said.Works {
		t.Errorf("doctor says %+v", said)
	}
	info, err := os.Stat(ledger)
	w.must(err)
	if w.snapshot() != before || info.Mode().Perm() != 0o644 {
		t.Errorf("doctor changed the factory, or the mode of its ledger, which is %v", info.Mode())
	}
	acts := map[string]bool{}
	for asked := range strings.Lines(w.read("asked")) {
		part := strings.SplitN(strings.TrimSpace(asked), "|", 3)
		if part[2] == "version" {
			continue
		}
		act, _, _ := strings.Cut(part[2], " ")
		acts[act] = true
		if part[0] != part[1] || strings.HasPrefix(part[0], w.factory) {
			t.Errorf("another copy was run on %s", asked)
		}
		if _, err := os.Stat(part[0]); err == nil {
			t.Errorf("%s is left", part[0])
		}
	}
	if !acts["story"] || !acts["check"] || len(acts) != 2 {
		t.Errorf("another copy was asked:\n%s", w.read("asked"))
	}
}

func TestDoctorNeverPointsTheServiceAtItsOwnCopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs := w.serviceOfAnother()
	w.boot()
	w.until("the service serves", func() bool { return w.status().Serves != "" })
	path := w.path("runtime/serve.json")
	w.write(path, strings.Replace(w.whatServes(path), older, "2.9.0", 1))
	if said := w.finding("serve"); said.Works || said.Fix != "'"+theirs+"' service remove && '"+theirs+"' service install" {
		t.Errorf("doctor says %+v", said)
	}
}

func TestInstallByAnotherCopyChangesNothingUnlessToldTo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs := w.serviceOfAnother()
	other := w.small("other", oneCommand)
	unit, err := os.ReadFile(w.unit())
	w.must(err)
	calls, list := w.changing(), w.read(".config/satelle/factories/list.json")
	other.refused("the service runs "+theirs+", and this is "+w.program+": nothing is changed", "service", "install")
	other.refused("satelle COMMAND", "service", "install", "--other")
	if now, err := os.ReadFile(w.unit()); err != nil || string(now) != string(unit) || !slices.Equal(w.changing(), calls) || w.read(".config/satelle/factories/list.json") != list {
		t.Errorf("a refused install changed something: %v\n%s", w.changing(), now)
	}
	other.ok("service", "install", "--replace")
	now, err := os.ReadFile(w.unit())
	w.must(err)
	if after := w.changing(); !strings.Contains(string(now), "ExecStart=\""+w.program+"\" service run") || after[len(after)-1] != "systemctl --user restart satelle.service" {
		t.Errorf("--replace called %v and wrote\n%s", after, now)
	}
	w.wants("replaced", map[string]string{})
}

func TestAMachineKeepsTheChoiceNotToGiveWay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	theirs, own := w.serviceOfAnother(), w.program
	files := w.snapshot()
	unit := func() string {
		text, err := os.ReadFile(w.unit())
		w.must(err)
		return string(text)
	}
	is := func(when string, off bool) {
		t.Helper()
		if text := unit(); strings.Contains(text, "\nCPUWeight=100\nIOWeight=100\n") != off || strings.Contains(text, "\nSlice=-.slice\nCPUWeight=10\nIOWeight=10\n") == off {
			t.Errorf("%s the unit is\n%s", when, text)
		}
	}
	is("at first", false)
	w.program = theirs
	w.ok("service", "install", "--give-way", "off")
	is("turned off", true)
	if out := w.ok("service", "install"); out != "the service is already right" {
		t.Errorf("the next install says:\n%s", out)
	}
	w.wants("turned off", map[string]string{})
	w.program = own
	w.ok("service", "install", "--replace")
	is("after --replace", true)
	before := unit()
	for _, args := range [][]string{{"--give-way"}, {"--give-way", "10"}, {"--give-way", "on", "--give-way", "off"}, {"on"}} {
		w.refused("satelle COMMAND", append([]string{"service", "install"}, args...)...)
	}
	if unit() != before || w.snapshot() != files {
		t.Error("a refused option changed the unit, or the choice changed the factory")
	}
	w.ok("service", "install", "--give-way", "on")
	is("turned on again", false)
	w.wants("turned on again", map[string]string{})
	w.ok("service", "install", "--give-way", "off")
	w.boot()
	w.until("the service serves", func() bool { return w.status().Serves != "" })
	path := w.path("runtime/serve.json")
	w.write(path, strings.Replace(w.whatServes(path), "\"Version\":\"", "\"Version\":\"another ", 1))
	if said := w.finding("serve"); said.Works || said.Fix != "satelle service remove && satelle service install --give-way off" {
		t.Errorf("doctor would undo the choice: %+v", said)
	}
}
