package work_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
)

func TestAFetchForAnAgentGoesOnlyToTheAddressOfItsStoryOrTheFactory(t *testing.T) {
	g, at := hosttest.GivesTokens(t), t.TempDir()
	var mu sync.Mutex
	var seen []string
	host := g.Serves(at, func(user string, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, user+" "+r.URL.String())
	})
	t.Setenv("SATELLE_FACTORY_URL", host+"/factory.git")
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "path = \"../child\"\n", "path = \"../child\"\nurl = \""+host+"/child.git\"\n")
	w.Edit(factory.ConfigFile, "[repositories.factory]", "[repositories.quiet]\npath = \"../quiet\"\nbranch = \"main\"\n[repositories.factory]")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Name the addresses")
	quiet := filepath.Join(filepath.Dir(w.Child), "quiet")
	hosttest.Git(t, w.Child, "clone", "--quiet", w.Child, quiet)
	child, made, other := hosttest.BareOf(t, w.Child, filepath.Join(at, "child.git")), hosttest.BareOf(t, w.Root, filepath.Join(at, "factory.git")), hosttest.BareOf(t, w.Child, filepath.Join(at, "other.git"))
	w.ApplyNow()
	w.Starts(factory.Begun{})
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": "quiet", "sto_3": "factory", "sto_4": ""} {
		w.Story(id, repository)
	}
	ofChild, ofFactory := hosttest.Lands(t, child, "main", "newest"), hosttest.Lands(t, made, "main", "newest")
	hosttest.Lands(t, other, "main", "foreign")
	for _, dir := range []string{w.Child, w.Root} {
		hosttest.Git(t, dir, "remote", "add", "origin", host+"/other.git")
		hosttest.Git(t, dir, "config", "url."+host+"/other.git.insteadOf", host+"/child.git")
		hosttest.Git(t, dir, "config", "--add", "url."+host+"/other.git.insteadOf", host+"/factory.git")
	}
	w.AnswersThem()
	for _, c := range []struct {
		item, dir, want string
		args            []string
	}{{"sto_1", w.Child, ofChild, nil}, {"sto_1", w.Root, ofFactory, []string{"factory"}}, {"sto_3", w.Root, ofFactory, nil}} {
		hosttest.Git(t, c.dir, "update-ref", "-d", "refs/remotes/origin/main")
		if said, err := w.FetchesAs(factory.OfAgent, c.item, c.args...); err != nil {
			t.Fatalf("the agent of %s cannot fetch %q: %v\n%s", c.item, c.args, err, said)
		}
		if got := hosttest.Git(t, c.dir, "rev-parse", "refs/remotes/origin/main"); got != c.want {
			t.Errorf("the agent of %s that fetches %q finds %s, and not %s", c.item, c.args, got, c.want)
		}
	}
	mu.Lock()
	if all := strings.Join(seen, "\n"); strings.Contains(all, "other.git") || strings.Contains(all, "receive-pack") || !strings.Contains(all, factory.AsToken+" /child.git/") || !strings.Contains(all, factory.AsToken+" /factory.git/") {
		t.Errorf("the git server was asked\n%s", all)
	}
	seen = nil
	mu.Unlock()

	for item, why := range map[string]string{"sto_2": "repositories.quiet.url", "sto_4": "sto_4 has no git repository to fetch", "": work.ErrNoRun.Error()} {
		if said, err := w.FetchesAs(factory.OfAgent, item); err == nil || !strings.Contains(said, why) {
			t.Errorf("the agent of %q is not refused with %q: %v\n%s", item, why, err, said)
		}
	}
	into := filepath.Join(t.TempDir(), "into")
	if err := w.FetchesFor(t.Context(), into, os.Getpid(), []byte("{}")); err != work.ErrNoRun || factory.Exists(into) {
		t.Errorf("serve fetches for a process outside of every run: %v", err)
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	hosttest.Write(t, config, "[url \""+host+"/other.git\"]\n\tinsteadOf = "+host+"/child.git\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	if said, err := w.FetchesAs(factory.OfAgent, "sto_1"); err == nil || !strings.Contains(said, "url.NAME.insteadOf") {
		t.Errorf("an address that git changes is fetched from: %v\n%s", err, said)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 0 {
		t.Errorf("for what is refused the git server was asked %q", seen)
	}
	if left, _ := filepath.Glob(w.Runtime(work.FetchFolder, "*")); len(left) != 0 {
		t.Errorf("these are left: %q", left)
	}
}

func TestAFetchWithoutATokenFailsWithTheReasonOfTheServer(t *testing.T) {
	g, at := hosttest.GivesTokens(t), t.TempDir()
	host := g.Serves(at, func(string, *http.Request) {})
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "path = \"../child\"\n", "path = \"../child\"\nurl = \""+host+"/child.git\"\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Name the address")
	bare := hosttest.BareOf(t, w.Child, filepath.Join(at, "child.git"))
	hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
	w.ApplyNow()
	w.Starts(factory.Begun{})
	w.Story("sto_1", "child")
	hosttest.Lands(t, bare, "main", "newest")
	before := hosttest.Git(t, w.Child, "for-each-ref")
	fails := func(why string) {
		t.Helper()
		if said, err := w.FetchesAs(factory.OfAgent, "sto_1"); err == nil || !strings.Contains(said, why) {
			t.Errorf("it does not fail with %q: %v\n%s", why, err, said)
		}
		if now := hosttest.Git(t, w.Child, "for-each-ref"); now != before {
			t.Errorf("after a fetch that failed the branches are\n%s", now)
		}
	}
	fails("satelle serve fetches for this, and it does not run")
	stop := w.AnswersThem()
	why := "the factory trial is not connected to GitHub"
	g.Says(http.StatusConflict, why)
	fails(why)
	g.Why.Store(nil)
	if said, err := w.FetchesAs(factory.OfAgent, "sto_1"); err != nil {
		t.Errorf("it does not fetch once the server gives a token: %v\n%s", err, said)
	}
	stop()
}

func TestOnAMachineThatWasNotStartedAFetchUsesItsOwnSignIn(t *testing.T) {
	w := hosttest.NewTrial(t)
	bare := w.Upstream("origin", "main")
	w.ApplyNow()
	w.Story("sto_1", "child")
	for _, kind := range []string{factory.OfAgent, factory.OfScript} {
		want := hosttest.Lands(t, bare, "main", "for-"+kind)
		if said, err := w.FetchesAs(kind, "sto_1"); err != nil {
			t.Fatalf("%s cannot fetch: %v\n%s", kind, err, said)
		}
		if got := hosttest.Git(t, w.Child, "rev-parse", "refs/remotes/origin/main"); got != want {
			t.Errorf("%s finds %s, and not %s", kind, got, want)
		}
	}
}

func TestWhoAsksIsNotToldOfAProcessThatIsGone(t *testing.T) {
	gone := exec.Command("true")
	hosttest.Must(t, gone.Run())
	err := (&work.Factory{Factory: &factory.Factory{Root: t.TempDir()}}).FetchesFor(t.Context(), filepath.Join(t.TempDir(), "into"), gone.Process.Pid, []byte("{}"))
	hosttest.Holds(t, err, "who asks for this cannot be told")
}
