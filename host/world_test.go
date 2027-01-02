package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

var ann = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"owner"}}

const stage = "../cmd/satelle/testdata"

const actsHere = "acts-here"

func asksToAct() error {
	f, err := Open(os.Getenv("SATELLE_FACTORY"))
	if err != nil {
		return err
	}
	defer f.Close()
	by, err := f.Caller(context.Background(), "trial")
	if err != nil {
		return err
	}
	return f.ActsHere(context.Background(), by, "trial")
}

const fetches = "fetch"

const tokenWaits = "SATELLE_TEST_TOKEN_WAIT"

func asksToFetch(factory bool) error {
	f, err := Open(os.Getenv("SATELLE_FACTORY"))
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Fetch(context.Background(), factory)
}

func TestMain(m *testing.M) {
	if IsGh(os.Args[0]) {
		os.Exit(Gh(os.Args[1:]))
	}
	if len(os.Args) == 2 && os.Args[1] == actsHere {
		if err := asksToAct(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 3 && os.Args[1] == Keeping {
		os.Exit(Keep(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == FindsFiles {
		if err := Files(os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == JudgesCommand {
		if err := MayRun(os.Stdin, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == ChangesCommand {
		if err := MayChange(context.Background(), os.Stdin, os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == GivesNotes {
		if err := GiveNotes(os.Stdin, os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == KeepsState {
		if err := KeepState(context.Background(), os.Args[2], &Opener{Form: os.Getenv(formOfNext)}, func(done, all uint64) { fmt.Println(done, all) }); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == GivesGit {
		if wait, err := time.ParseDuration(os.Getenv(tokenWaits)); err == nil {
			tokenWait = wait
		}
		if err := GitCredential(context.Background(), os.Args[2:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == fetches {
		if err := asksToFetch(len(os.Args) == 3); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	testutil.WithoutWorker()
	for name := range adapters {
		for _, marker := range adapters[name].markers {
			os.Unsetenv(marker)
		}
	}
	home, err := os.MkdirTemp("", "satelle-host-")
	if err != nil {
		panic(err)
	}
	bin, err := filepath.Abs(stage + "/bin")
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o755); err != nil {
		panic(err)
	}
	procDir = filepath.Join(home, "proc")
	keepsApart = func() error { return nil }
	pauses = pausesForReal
	http.DefaultTransport.(*http.Transport).DisableKeepAlives = true
	config := filepath.Join(home, "gitconfig")
	os.WriteFile(config, []byte("[user]\n\tname = Tester\n\temail = tester@example.com\n[init]\n\tdefaultBranch = main\n[gc]\n\tauto = 0\n"), 0o644)
	os.Setenv("GIT_CONFIG_GLOBAL", config)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("STAGE", home)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	testutil.AtOnce(32)
	stop := serveShelves()
	code := testutil.Main(testutil.Apart{M: suite{m, bin}})
	stop()
	os.RemoveAll(home)
	os.Exit(code)
}

type suite struct {
	m   *testing.M
	bin string
}

func (s suite) Run() int {
	os.Setenv("PATH", s.bin+":"+os.Getenv("PATH"))
	return pgtest.Main(s.m)
}

type trial struct {
	*Factory
	t     *testing.T
	child string
}

func newTrial(t *testing.T) *trial {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	testutil.DropLeftFolders(t, dir)
	root := filepath.Join(dir, "factory")
	w := &trial{t: t, child: filepath.Join(dir, "child")}
	must(t, os.CopyFS(w.child, os.DirFS(stage+"/child")))
	must(t, os.CopyFS(filepath.Join(root, folder), os.DirFS(stage+"/factory")))
	must(t, os.CopyFS(filepath.Join(root, folder, "workflows"), os.DirFS("../engine/testdata/factory")))
	write(t, filepath.Join(root, folder, configFile), "name = \"trial\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n"+
		"[repositories.factory]\npath = \".\"\nbranch = \"main\"\n")
	write(t, filepath.Join(root, folder, machinesFile), "max_stories = 2\n")
	write(t, filepath.Join(root, folder, ".gitignore"), "/runtime/\n")
	for _, at := range []string{w.child, root} {
		git(t, at, "init", "--quiet")
		git(t, at, "add", "--all")
		git(t, at, "commit", "--quiet", "-m", "Start")
	}
	w.Factory, err = Open(root)
	must(t, err)
	t.Cleanup(func() { w.Close() })
	return w
}

func (w *trial) apply() {
	w.t.Helper()
	_, err := w.Apply(w.t.Context(), Caller{Actor: ann}, Exception{})
	must(w.t, err)
}

func (w *trial) story(id, repository string) place {
	w.t.Helper()
	must(w.t, w.Book.Create(id, engine.Created{Title: "a story", Text: "a text", Repository: repository}, ann))
	p, err := w.made(w.t.Context(), id)
	must(w.t, err)
	return p
}

func (w *trial) revision(id string) engine.Revision {
	w.t.Helper()
	r, err := w.Revision(w.t.Context(), id)
	must(w.t, err)
	return r
}

func (w *trial) edit(name, from, to string) {
	w.t.Helper()
	path := filepath.Join(w.Root, folder, name)
	data, err := os.ReadFile(path)
	must(w.t, err)
	if !strings.Contains(string(data), from) {
		w.t.Fatalf("%s does not hold %q", name, from)
	}
	write(w.t, path, strings.Replace(string(data), from, to, 1))
}

func (w *trial) stories(most int) {
	w.t.Helper()
	path := filepath.Join(w.Root, folder, machinesFile)
	_, rest, _ := strings.Cut(read(w.t, w.Root, filepath.Join(folder, machinesFile)), "\n")
	write(w.t, path, fmt.Sprintf("max_stories = %d\n", most)+rest)
}

func (w *trial) holdsAll(needs ...string) {
	for _, need := range needs {
		w.able.found[need] = finding{until: time.Now().Add(time.Hour)}
	}
	w.checkPasses()
}

func (w *trial) wordPasses(script string) {
	w.t.Helper()
	c, err := w.Config(w.t.Context())
	must(w.t, err)
	must(w.t, w.offersWord(w.t.Context(), c, script))
}

func (w *trial) checkPasses() {
	if w.able.parts == nil {
		w.able.parts = []string{}
	}
}

func offerText(o offer) (offers.Received, error) {
	if o.Check == nil {
		o.Check = &cloud.Check{State: cloud.CheckPassed}
	}
	return offers.Write(o)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(text), 0o644))
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func holds(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%v does not hold %q", err, want)
	}
}

func (w *trial) commit(p place, name string) string {
	w.t.Helper()
	write(w.t, filepath.Join(p.dir, name), "x\n")
	git(w.t, p.dir, "add", "--all")
	git(w.t, p.dir, "commit", "--quiet", "-m", name)
	return git(w.t, p.dir, "rev-parse", "HEAD")
}

func (w *trial) upstream(name, branch string) (bare string) {
	w.t.Helper()
	bare = filepath.Join(w.t.TempDir(), "child.git")
	git(w.t, w.child, "clone", "--quiet", "--bare", w.child, bare)
	git(w.t, w.child, "remote", "add", name, bare)
	git(w.t, w.child, "config", "branch."+branch+".remote", name)
	return bare
}

func lands(t *testing.T, bare, branch, name string) (commit string) {
	t.Helper()
	at := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(at), "clone", "--quiet", "--branch", branch, bare, at)
	write(t, filepath.Join(at, name), "x\n")
	git(t, at, "add", "--all")
	git(t, at, "commit", "--quiet", "-m", name)
	git(t, at, "push", "--quiet", "origin", branch)
	return git(t, at, "rev-parse", "HEAD")
}

func (w *trial) recorded(id string) engine.Revision {
	w.t.Helper()
	r := w.revision(id)
	var refused engine.Refusal
	if err := w.Book.Revise(id, r, ann); err != nil && !errors.As(err, &refused) {
		w.t.Fatal(err)
	}
	return r
}

func verdictOf(v engine.Verdict) runner {
	return func(context.Context, engine.Action) (engine.Report, error) { return engine.Report{Verdict: v}, nil }
}

func (w *trial) does(id string, do runner) (given engine.Action) {
	w.t.Helper()
	for {
		w.recorded(id)
		a := w.begin(id, w.me())
		if a.Kind == engine.KindMove {
			continue
		}
		if a.Kind == engine.KindPerson {
			must(w.t, w.Book.Finish(a.Answer(engine.Passed, "yes"), ann))
			return a
		}
		report := w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			given = a
			return do(ctx, a)
		}).Run(w.t.Context(), a)
		if report.Lost != "" {
			w.t.Fatal(report.Lost)
		}
		r := a.Answer(report.Verdict, report.Reason)
		r.Branch, r.Session, r.Family = report.Branch, report.Session, report.Family
		r.Stories, r.Draft = report.Stories, report.Draft
		if a.Gate == "" {
			now, err := w.after(w.t.Context(), a, report)
			must(w.t, err)
			r.After = &now
		}
		must(w.t, w.Book.Finish(r, satelle))
		return given
	}
}

func (w *trial) env(ctx context.Context, a engine.Action, name string) string {
	w.t.Helper()
	s, err := w.setting(ctx, a)
	must(w.t, err)
	for _, e := range s.env {
		if value, ok := strings.CutPrefix(e, name+"="); ok {
			return value
		}
	}
	w.t.Fatalf("%s is not set", name)
	return ""
}

func TestARunThatIsToBeKilled(t *testing.T) {
	if !testutil.ToBeKilled() {
		return
	}
	m := alone(t, agentWork())
	m.paused("sto_killed")
	m.serve()
	m.raise("sto_killed")
	agent := m.atWork("sto_killed")
	testutil.Started(t, fmt.Sprintln(agent, filepath.Dir(temporaryOf(t, agent))))
}

func TestAKilledRunLeavesNoAgent(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			run := exec.Command(os.Args[0], "-test.run=^TestARunThatIsToBeKilled$", "-test.count=1", "-test.timeout=10m")
			run.Env = append(os.Environ(), "TMPDIR="+dir)
			var agent int
			var temporary string
			_, err := fmt.Sscan(testutil.Killed(t, run, sig), &agent, &temporary)
			must(t, err)
			t.Cleanup(func() { os.RemoveAll(temporary) })
			testutil.Until(t, 100*time.Millisecond, "AC5: the agent ends with the run", func() bool { return dead(agent) && len(testutil.ProcessesUnder(dir)) == 0 },
				func() string { return fmt.Sprintf("%d was started, and %v run", agent, testutil.ProcessesUnder(dir)) })
		})
	}
}
