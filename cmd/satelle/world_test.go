package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const patience = testutil.Patience

var program, calm string

type built struct{ m *testing.M }

func (b built) Run() int {
	dir, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		panic(err)
	}
	program = filepath.Join(dir, "satelle")
	calm = "-X github.com/orbelle/satelle/v2/host/factory.ProcDir=" + filepath.Join(dir, "proc")
	if out, err := exec.Command("go", "build", "-ldflags", calm, "-o", program, ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "%s", out)
		return 1
	}
	return testutil.Apart{M: b.m}.Run()
}

func TestMain(m *testing.M) { os.Exit(testutil.Main(built{m})) }

type world struct {
	t       *testing.T
	program string
	stage   string
	factory string
	child   string
	env     []string
	serving *exec.Cmd
	log     *os.File
}

func (w *world) hadPlaces() {
	w.t.Helper()
	left, err := json.Marshal(cloud.Load{At: time.Now(), Number: 9, Most: 9})
	w.must(err)
	w.write(w.path("runtime/load.json"), string(left))
}

const mayBeHeld = `limit = "1h"`

func newWorld(t *testing.T, changes ...string) *world {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testutil.DropLeftFolders(t, dir)
	w := &world{t: t, program: program, stage: filepath.Join(dir, "stage"), factory: filepath.Join(dir, "factory"), child: filepath.Join(dir, "child")}
	bin, err := filepath.Abs("testdata/bin")
	w.must(err)
	for _, name := range []string{w.stage, filepath.Join(w.stage, "kill"), filepath.Join(w.stage, "sessions"), w.factory} {
		w.must(os.Mkdir(name, 0o755))
	}
	w.env = slices.DeleteFunc(os.Environ(), func(e string) bool {
		return regexp.MustCompile(`^(CLAUDE|SATELLE|GROK|GEMINI|GIT_|XDG_|DBUS_|PATH=|HOME=)`).MatchString(e)
	})
	w.env = append(w.env, "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+w.stage, "STAGE="+w.stage, "GIT_CONFIG_NOSYSTEM=1")
	w.write(filepath.Join(w.stage, ".gitconfig"), "[user]\n\tname = Tester\n\temail = tester@example.com\n[init]\n\tdefaultBranch = main\n[gc]\n\tauto = 0\n")
	w.must(os.CopyFS(w.child, os.DirFS("testdata/child")))
	w.commit(w.child, "The child")
	w.must(os.CopyFS(filepath.Join(w.factory, ".satelle"), os.DirFS("testdata/factory")))
	w.must(os.CopyFS(filepath.Join(w.factory, ".satelle/workflows"), os.DirFS("../../engine/testdata/factory")))
	u, err := user.Current()
	w.must(err)
	w.write(w.path("satelle.toml"), fmt.Sprintf(`name = "trial"

[machine]

[repositories.child]
path = "../child"
branch = "main"

[repositories.factory]
path = "."
branch = "main"

[people]
%q = ["owner", "editor"]
`, u.Username))
	w.write(w.path("machines.toml"), "max_stories = 4\n")
	w.write(w.path(".gitignore"), "/runtime/\n")
	w.hadPlaces()
	w.edit("workflows/factory.toml", `wait = "15m"`, "")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"article\"\nworkflow = \"article\"\n\n[depends]")
	w.edit("agents.toml", `limit = "50s"`, mayBeHeld)
	for i := 0; i < len(changes); i += 3 {
		w.edit(changes[i], changes[i+1], changes[i+2])
	}
	w.commit(w.factory, "The factory")
	w.ok("apply")
	t.Cleanup(func() {
		if w.serving != nil {
			if os.Getenv(testutil.CoverEnv) != "" {
				w.serving.Process.Signal(syscall.SIGTERM)
				late := time.AfterFunc(10*time.Second, func() { w.serving.Process.Kill() })
				w.serving.Wait()
				late.Stop()
			}
			w.kill()
		}
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(w.stage, "serve.log"))
			out, _ := w.run("log")
			state, _ := w.run("status")
			t.Logf("serve said:\n%s\nstatus:\n%s\nlog:\n%s", log, state, out)
		}
		files, _ := filepath.Glob(w.path("runtime/running/*"))
		for _, file := range files {
			data, _ := os.ReadFile(file)
			id, _, _ := strings.Cut(string(data), "\n")
			if group, err := strconv.Atoi(id); err == nil && group > 1 {
				syscall.Kill(-group, syscall.SIGTERM)
			}
		}
	})
	return w
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) path(name string) string { return filepath.Join(w.factory, ".satelle", name) }

func (w *world) write(path, text string) {
	w.t.Helper()
	w.must(os.MkdirAll(filepath.Dir(path), 0o755))
	w.must(os.WriteFile(path, []byte(text), 0o644))
}

func (w *world) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.stage, name))
	return string(data)
}

func (w *world) edit(name, from, to string) {
	w.t.Helper()
	data, err := os.ReadFile(w.path(name))
	w.must(err)
	if !strings.Contains(string(data), from) {
		w.t.Fatalf("%s does not hold %q", name, from)
	}
	w.must(os.WriteFile(w.path(name), []byte(strings.Replace(string(data), from, to, 1)), 0o644))
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = w.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) commit(dir, message string) {
	w.t.Helper()
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		w.git(dir, "init", "--quiet")
	}
	w.git(dir, "add", "--all")
	w.git(dir, "commit", "--quiet", "-m", message)
}

func (w *world) command(args ...string) *exec.Cmd {
	cmd := exec.Command(w.program, args...)
	cmd.Dir = w.factory
	cmd.Env = w.env
	return cmd
}

func (w *world) run(args ...string) (string, error) {
	out, err := w.command(args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (w *world) ok(args ...string) string {
	w.t.Helper()
	out, err := w.run(args...)
	if err != nil {
		w.t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func (w *world) refused(want string, args ...string) {
	w.t.Helper()
	out, err := w.run(args...)
	if err == nil || !strings.Contains(out, want) {
		w.t.Fatalf("%v: %v, and %q does not hold %q", args, err, out, want)
	}
}

func (w *world) json(into any, args ...string) {
	w.t.Helper()
	cmd := w.command(append(args, "--json")...)
	var fault bytes.Buffer
	cmd.Stderr = &fault
	out, err := cmd.Output()
	if err != nil {
		w.t.Fatalf("%v: %v\n%s%s", args, err, out, fault.String())
	}
	w.must(json.Unmarshal(out, into))
}

func (w *world) story(title, text string, more ...string) string {
	w.t.Helper()
	file := filepath.Join(w.stage, "story.toml")
	keys := "repository = \"child\"\n"
	if len(more) != 0 {
		keys = strings.Join(more, "\n") + "\n"
	}
	w.write(file, fmt.Sprintf("title = %q\ntext = '''\n%s\n'''\n%s", title, text, keys))
	return w.raise(file)
}

func (w *world) raise(args ...string) string {
	w.t.Helper()
	cmd := w.command(append([]string{"story", "new"}, args...)...)
	var fault bytes.Buffer
	cmd.Stderr = &fault
	out, err := cmd.Output()
	if err != nil {
		w.t.Fatalf("story new: %v\n%s", err, fault.String())
	}
	return strings.TrimSpace(string(out))
}

func (w *world) serve() {
	w.t.Helper()
	w.serving = w.command("serve")
	log, err := os.OpenFile(filepath.Join(w.stage, "serve.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	w.must(err)
	w.log = log
	w.serving.Stderr = log
	w.must(w.serving.Start())
	w.write(filepath.Join(w.stage, "serve.pid.new"), strconv.Itoa(w.serving.Process.Pid))
	w.must(os.Rename(filepath.Join(w.stage, "serve.pid.new"), filepath.Join(w.stage, "serve.pid")))
}

func (w *world) kill() {
	w.serving.Process.Kill()
	w.serving.Wait()
	w.log.Close()
	w.serving = nil
}

func (w *world) stop() {
	w.t.Helper()
	w.must(w.serving.Process.Signal(syscall.SIGTERM))
	if err := w.serving.Wait(); err != nil {
		w.t.Fatalf("serve did not stop cleanly: %v", err)
	}
	w.log.Close()
	w.serving = nil
}

func (w *world) until(what string, done func() bool) {
	w.t.Helper()
	testutil.Until(w.t, 100*time.Millisecond, what, done, nil)
}

func (w *world) goesOn(what string, state func() string, done func() bool) {
	w.t.Helper()
	for ended := false; !ended; {
		began := state()
		w.until(what, func() bool {
			ended = done()
			return ended || state() != began
		})
	}
}

func (w *world) items() map[string]row {
	w.t.Helper()
	var rows []row
	w.json(&rows, "story", "ls")
	items := map[string]row{}
	for _, r := range rows {
		items[r.ID] = r
	}
	return items
}

func (w *world) at(step string, ids ...string) {
	w.t.Helper()
	w.until(fmt.Sprintf("%v at %s", ids, step), func() bool {
		items := w.items()
		return !slices.ContainsFunc(ids, func(id string) bool { return items[id].Step != step })
	})
}

func (w *world) status() work.Status {
	w.t.Helper()
	var s work.Status
	w.json(&s, "status")
	return s
}

func (w *world) lacksForWork() []cloud.Lack {
	w.t.Helper()
	return slices.DeleteFunc(w.status().Lacks, func(l cloud.Lack) bool { return l.What == "agents kept from secrets" })
}

func (w *world) lackIsListed() (actions int) {
	w.t.Helper()
	if testutil.LandlockLacks() == nil {
		return 0
	}
	w.until("status lists that agents are not kept from secrets", func() bool {
		return slices.ContainsFunc(w.status().Troubles, func(t engine.Trouble) bool { return t.Title == "agents kept from secrets: missing" })
	})
	return 1
}

func countIn(text, heading string) (n int) {
	if found := regexp.MustCompile(`(?m)^` + heading + ` (\d+)$`).FindStringSubmatch(text); found != nil {
		n, _ = strconv.Atoi(found[1])
	}
	return n
}

func (w *world) entries(id, did string) (list []entry) {
	w.t.Helper()
	args := []string{"log"}
	if id != "" {
		args = append(args, id)
	}
	w.json(&list, args...)
	return slices.DeleteFunc(list, func(e entry) bool { return did != "" && e.Did != did })
}

func (w *world) moves(id string) (steps []string) {
	w.t.Helper()
	for _, e := range w.entries(id, "moved") {
		var said struct{ To string }
		w.must(json.Unmarshal(e.Evidence, &said))
		steps = append(steps, said.To)
	}
	return steps
}

func (w *world) onMain(path string) string { return w.onMainOf(w.child, path) }

func (w *world) onMainOf(dir, path string) string {
	w.t.Helper()
	cmd := exec.Command("git", "-C", dir, "show", "main:"+path)
	cmd.Env = w.env
	out, err := cmd.Output()
	if err != nil {
		return "missing"
	}
	return strings.TrimSpace(string(out))
}

type grown struct {
	*world
	by     engine.Actor
	events []ledger.Event
}

func (g *grown) Read(after uint64) ([]ledger.Event, error) { return g.events[after:], nil }

func (g *grown) Append(events []ledger.Event) error {
	g.events = append(g.events, events...)
	return nil
}

func (w *world) grow(do func(g *grown, b *engine.Book)) {
	w.t.Helper()
	w.growAt(time.Now, do)
}

func (w *world) growAt(now func() time.Time, do func(g *grown, b *engine.Book)) {
	w.t.Helper()
	u, err := user.Current()
	w.must(err)
	store, err := factory.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	g := &grown{world: w, by: engine.Actor{Name: u.Username, Kind: ledger.KindPerson}}
	g.events, err = store.Read(0)
	w.must(err)
	n := len(g.events)
	b, err := engine.Open(g, "host", now)
	w.must(err)
	do(g, b)
	w.must(store.Append(g.events[n:]))
}

func part(name, first, then string) string {
	return fmt.Sprintf("The child needs the part %s.\nmake parts/%s %s | %s\nmake tests/%s.sh grep -qx %s parts/%s | grep -qx %s parts/%s",
		name, name, first, then, name, then, name, then, name)
}
