package hosttest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

var Ann = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"owner"}}

var top, Stage string

func repository() (string, error) {
	dir, err := os.Getwd()
	for err == nil && !factory.Exists(filepath.Join(dir, "go.mod")) {
		if dir == filepath.Dir(dir) {
			return "", errors.New("this test does not run in the repository")
		}
		dir = filepath.Dir(dir)
	}
	return dir, err
}

const ActsHere = "acts-here"

func asksToAct() error {
	f, err := host.Open(os.Getenv("SATELLE_FACTORY"))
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
	f, err := host.Open(os.Getenv("SATELLE_FACTORY"))
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Fetch(context.Background(), factory)
}

func Main(m *testing.M) {
	if factory.IsGh(os.Args[0]) {
		os.Exit(factory.Gh(os.Args[1:]))
	}
	if len(os.Args) == 2 && os.Args[1] == ActsHere {
		if err := asksToAct(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 3 && os.Args[1] == factory.Keeping {
		os.Exit(factory.Keep(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == factory.FindsFiles {
		if err := factory.Files(os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == factory.JudgesCommand {
		if err := factory.MayRun(os.Stdin, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == factory.ChangesCommand {
		if err := factory.MayChange(context.Background(), os.Stdin, os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == work.GivesNotes {
		if err := work.GiveNotes(os.Stdin, os.Stdout, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == factory.GivesGit {
		if wait, err := time.ParseDuration(os.Getenv(tokenWaits)); err == nil {
			factory.TokenWait = wait
		}
		if err := factory.GitCredential(context.Background(), os.Args[2:], os.Stdin, os.Stdout); err != nil {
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
	for name := range factory.Adapters {
		for _, marker := range factory.Adapters[name].Markers {
			os.Unsetenv(marker)
		}
	}
	var err error
	if top, err = repository(); err != nil {
		panic(err)
	}
	Stage = filepath.Join(top, "cmd/satelle/testdata")
	home, err := os.MkdirTemp("", "satelle-host-")
	if err != nil {
		panic(err)
	}
	bin, err := filepath.Abs(Stage + "/bin")
	if err != nil {
		panic(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o755); err != nil {
		panic(err)
	}
	factory.ProcDir = filepath.Join(home, "proc")
	factory.KeepsApart = func() error { return nil }
	factory.Pauses = pausesForReal
	http.DefaultTransport.(*http.Transport).DisableKeepAlives = true
	config := filepath.Join(home, "gitconfig")
	os.WriteFile(config, []byte("[user]\n\tname = Tester\n\temail = tester@example.com\n[init]\n\tdefaultBranch = main\n[gc]\n\tauto = 0\n"), 0o644)
	os.Setenv("GIT_CONFIG_GLOBAL", config)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("STAGE", home)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	done := testutil.Places(32)
	stop := serveShelves()
	code := testutil.Main(testutil.Apart{M: suite{m, bin}})
	stop()
	done()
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

type Trial struct {
	*host.Factory
	T     *testing.T
	Child string
}

func NewTrial(t *testing.T) *Trial {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	Must(t, err)
	testutil.DropLeftFolders(t, dir)
	root := filepath.Join(dir, "factory")
	w := &Trial{T: t, Child: filepath.Join(dir, "child")}
	Must(t, os.CopyFS(w.Child, os.DirFS(Stage+"/child")))
	Must(t, os.CopyFS(filepath.Join(root, factory.Folder), os.DirFS(Stage+"/factory")))
	Must(t, os.CopyFS(filepath.Join(root, factory.Folder, "workflows"), os.DirFS(filepath.Join(top, "engine/testdata/factory"))))
	Write(t, filepath.Join(root, factory.Folder, factory.ConfigFile), "name = \"trial\"\n[machine]\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n"+
		"[repositories.factory]\npath = \".\"\nbranch = \"main\"\n")
	Write(t, filepath.Join(root, factory.Folder, factory.MachinesFile), "max_stories = 2\n")
	Write(t, filepath.Join(root, factory.Folder, ".gitignore"), "/runtime/\n")
	for _, at := range []string{w.Child, root} {
		Git(t, at, "init", "--quiet")
		Git(t, at, "add", "--all")
		Git(t, at, "commit", "--quiet", "-m", "Start")
	}
	w.Factory, err = host.Open(root)
	Must(t, err)
	t.Cleanup(func() { w.Close() })
	return w
}

func (w *Trial) ApplyNow() {
	w.T.Helper()
	_, err := w.Apply(w.T.Context(), factory.Caller{Actor: Ann}, factory.Exception{})
	Must(w.T, err)
}

func (w *Trial) Story(id, repository string) factory.Place {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: "a story", Text: "a text", Repository: repository}, Ann))
	p, err := w.Made(w.T.Context(), id)
	Must(w.T, err)
	return p
}

func (w *Trial) RevisionOf(id string) engine.Revision {
	w.T.Helper()
	r, err := w.Revision(w.T.Context(), id)
	Must(w.T, err)
	return r
}

func (w *Trial) Edit(name, from, to string) {
	w.T.Helper()
	path := filepath.Join(w.Root, factory.Folder, name)
	data, err := os.ReadFile(path)
	Must(w.T, err)
	if !strings.Contains(string(data), from) {
		w.T.Fatalf("%s does not hold %q", name, from)
	}
	Write(w.T, path, strings.Replace(string(data), from, to, 1))
}

func (w *Trial) Stories(most int) {
	w.T.Helper()
	path := filepath.Join(w.Root, factory.Folder, factory.MachinesFile)
	_, rest, _ := strings.Cut(Read(w.T, w.Root, filepath.Join(factory.Folder, factory.MachinesFile)), "\n")
	Write(w.T, path, fmt.Sprintf("max_stories = %d\n", most)+rest)
}

func (w *Trial) HoldsAll(needs ...string) {
	for _, need := range needs {
		w.Able.Found[need] = factory.Found{Until: time.Now().Add(time.Hour)}
	}
	w.CheckPasses()
}

func (w *Trial) WordPasses(script string) {
	w.T.Helper()
	c, err := w.Config(w.T.Context())
	Must(w.T, err)
	Must(w.T, w.OffersWord(w.T.Context(), c, script))
}

func (w *Trial) CheckPasses() {
	if w.Able.Parts == nil {
		w.Able.Parts = []string{}
	}
}

func OfferText(o factory.Offer) (offers.Received, error) {
	if o.Check == nil {
		o.Check = &cloud.Check{State: cloud.CheckPassed}
	}
	return offers.Write(o)
}

func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Write(t *testing.T, path, text string) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	Must(t, os.WriteFile(path, []byte(text), 0o644))
}

func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func Holds(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%v does not hold %q", err, want)
	}
}

func (w *Trial) Commit(p factory.Place, name string) string {
	w.T.Helper()
	Write(w.T, filepath.Join(p.Dir, name), "x\n")
	Git(w.T, p.Dir, "add", "--all")
	Git(w.T, p.Dir, "commit", "--quiet", "-m", name)
	return Git(w.T, p.Dir, "rev-parse", "HEAD")
}

func (w *Trial) Upstream(name, branch string) (bare string) {
	w.T.Helper()
	bare = filepath.Join(w.T.TempDir(), "child.git")
	Git(w.T, w.Child, "clone", "--quiet", "--bare", w.Child, bare)
	Git(w.T, w.Child, "remote", "add", name, bare)
	Git(w.T, w.Child, "config", "branch."+branch+".remote", name)
	return bare
}

func Lands(t *testing.T, bare, branch, name string) (commit string) {
	t.Helper()
	at := filepath.Join(t.TempDir(), "other")
	Git(t, filepath.Dir(at), "clone", "--quiet", "--branch", branch, bare, at)
	Write(t, filepath.Join(at, name), "x\n")
	Git(t, at, "add", "--all")
	Git(t, at, "commit", "--quiet", "-m", name)
	Git(t, at, "push", "--quiet", "origin", branch)
	return Git(t, at, "rev-parse", "HEAD")
}

func (w *Trial) Recorded(id string) engine.Revision {
	w.T.Helper()
	r := w.RevisionOf(id)
	var refused engine.Refusal
	if err := w.Book.Revise(id, r, Ann); err != nil && !errors.As(err, &refused) {
		w.T.Fatal(err)
	}
	return r
}

func (w *Trial) Does(id string, do work.Runner) (given engine.Action) {
	w.T.Helper()
	for {
		w.Recorded(id)
		a := w.Begin(id, w.Me())
		if a.Kind == engine.KindMove {
			continue
		}
		if a.Kind == engine.KindPerson {
			Must(w.T, w.Book.Finish(a.Answer(engine.Passed, "yes"), Ann))
			return a
		}
		report := w.Runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			given = a
			return do(ctx, a)
		}).Run(w.T.Context(), a)
		if report.Lost != "" {
			w.T.Fatal(report.Lost)
		}
		r := a.Answer(report.Verdict, report.Reason)
		r.Branch, r.Session, r.Family = report.Branch, report.Session, report.Family
		r.Stories, r.Draft = report.Stories, report.Draft
		if a.Gate == "" {
			now, err := w.After(w.T.Context(), a, report)
			Must(w.T, err)
			r.After = &now
		}
		Must(w.T, w.Book.Finish(r, factory.Satelle))
		return given
	}
}

func (w *Trial) Env(ctx context.Context, a engine.Action, name string) string {
	w.T.Helper()
	s, err := w.Setting(ctx, a)
	Must(w.T, err)
	for _, e := range s.Env {
		if value, ok := strings.CutPrefix(e, name+"="); ok {
			return value
		}
	}
	w.T.Fatalf("%s is not set", name)
	return ""
}
