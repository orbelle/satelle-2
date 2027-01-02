package host

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (w *trial) fetchesAs(kind, item string, args ...string) (said string, err error) {
	w.t.Helper()
	file, through, err := w.registered(kind, item)
	must(w.t, err)
	defer ended(file)
	argv := append(append(through, os.Args[0], fetches), args...)
	cmd := exec.CommandContext(w.t.Context(), argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = w.Root, append(os.Environ(), "SATELLE_FACTORY="+w.Root)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *trial) answersThem() (stop func()) {
	w.t.Helper()
	held, err := w.lock()
	must(w.t, err)
	ctx, cancel := context.WithCancel(context.Background())
	var all sync.WaitGroup
	all.Go(func() {
		for ctx.Err() == nil {
			w.answersFetches(ctx, func(s string) { w.t.Error(s) }, all.Go)
			wait(ctx, between)
		}
	})
	stop = sync.OnceFunc(func() { cancel(); all.Wait(); held.Close() })
	w.t.Cleanup(stop)
	return stop
}

func bareOf(t *testing.T, from, bare string) string {
	t.Helper()
	git(t, from, "clone", "--quiet", "--bare", from, bare)
	return bare
}

func TestAFetchForAnAgentGoesOnlyToTheAddressOfItsStoryOrTheFactory(t *testing.T) {
	testutil.OnTheRealClock(t, "git reads from a server over a real connection", testutil.Alone)

	g, at := givesTokens(t), t.TempDir()
	var mu sync.Mutex
	var seen []string
	host := g.serves(at, func(user string, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, user+" "+r.URL.String())
	})
	t.Setenv("SATELLE_FACTORY_URL", host+"/factory.git")
	w := newTrial(t)
	w.edit(configFile, "path = \"../child\"\n", "path = \"../child\"\nurl = \""+host+"/child.git\"\n")
	w.edit(configFile, "[repositories.factory]", "[repositories.quiet]\npath = \"../quiet\"\nbranch = \"main\"\n[repositories.factory]")
	git(t, w.Root, "commit", "--quiet", "-am", "Name the addresses")
	quiet := filepath.Join(filepath.Dir(w.child), "quiet")
	git(t, w.child, "clone", "--quiet", w.child, quiet)
	child, factory, other := bareOf(t, w.child, filepath.Join(at, "child.git")), bareOf(t, w.Root, filepath.Join(at, "factory.git")), bareOf(t, w.child, filepath.Join(at, "other.git"))
	w.apply()
	w.starts(begun{})
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": "quiet", "sto_3": "factory", "sto_4": ""} {
		w.story(id, repository)
	}
	ofChild, ofFactory := lands(t, child, "main", "newest"), lands(t, factory, "main", "newest")
	lands(t, other, "main", "foreign")
	for _, dir := range []string{w.child, w.Root} {
		git(t, dir, "remote", "add", "origin", host+"/other.git")
		git(t, dir, "config", "url."+host+"/other.git.insteadOf", host+"/child.git")
		git(t, dir, "config", "--add", "url."+host+"/other.git.insteadOf", host+"/factory.git")
	}
	w.answersThem()
	for _, c := range []struct {
		item, dir, want string
		args            []string
	}{{"sto_1", w.child, ofChild, nil}, {"sto_1", w.Root, ofFactory, []string{"factory"}}, {"sto_3", w.Root, ofFactory, nil}} {
		git(t, c.dir, "update-ref", "-d", "refs/remotes/origin/main")
		if said, err := w.fetchesAs(ofAgent, c.item, c.args...); err != nil {
			t.Fatalf("the agent of %s cannot fetch %q: %v\n%s", c.item, c.args, err, said)
		}
		if got := git(t, c.dir, "rev-parse", "refs/remotes/origin/main"); got != c.want {
			t.Errorf("the agent of %s that fetches %q finds %s, and not %s", c.item, c.args, got, c.want)
		}
	}
	mu.Lock()
	if all := strings.Join(seen, "\n"); strings.Contains(all, "other.git") || strings.Contains(all, "receive-pack") || !strings.Contains(all, asToken+" /child.git/") || !strings.Contains(all, asToken+" /factory.git/") {
		t.Errorf("the git server was asked\n%s", all)
	}
	seen = nil
	mu.Unlock()

	for item, why := range map[string]string{"sto_2": "repositories.quiet.url", "sto_4": "sto_4 has no git repository to fetch", "": errNoRun.Error()} {
		if said, err := w.fetchesAs(ofAgent, item); err == nil || !strings.Contains(said, why) {
			t.Errorf("the agent of %q is not refused with %q: %v\n%s", item, why, err, said)
		}
	}
	into := filepath.Join(t.TempDir(), "into")
	if err := w.fetchesFor(t.Context(), into, os.Getpid(), []byte("{}")); err != errNoRun || exists(into) {
		t.Errorf("serve fetches for a process outside of every run: %v", err)
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	write(t, config, "[url \""+host+"/other.git\"]\n\tinsteadOf = "+host+"/child.git\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	if said, err := w.fetchesAs(ofAgent, "sto_1"); err == nil || !strings.Contains(said, "url.NAME.insteadOf") {
		t.Errorf("an address that git changes is fetched from: %v\n%s", err, said)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 0 {
		t.Errorf("for what is refused the git server was asked %q", seen)
	}
	if left, _ := filepath.Glob(w.runtime(fetchFolder, "*")); len(left) != 0 {
		t.Errorf("these are left: %q", left)
	}
}

func TestAFetchWithoutATokenFailsWithTheReasonOfTheServer(t *testing.T) {
	testutil.OnTheRealClock(t, "git reads from a server over a real connection", testutil.Alone)

	g, at := givesTokens(t), t.TempDir()
	host := g.serves(at, func(string, *http.Request) {})
	w := newTrial(t)
	w.edit(configFile, "path = \"../child\"\n", "path = \"../child\"\nurl = \""+host+"/child.git\"\n")
	git(t, w.Root, "commit", "--quiet", "-am", "Name the address")
	bare := bareOf(t, w.child, filepath.Join(at, "child.git"))
	git(t, w.child, "remote", "add", "origin", bare)
	w.apply()
	w.starts(begun{})
	w.story("sto_1", "child")
	lands(t, bare, "main", "newest")
	before := git(t, w.child, "for-each-ref")
	fails := func(why string) {
		t.Helper()
		if said, err := w.fetchesAs(ofAgent, "sto_1"); err == nil || !strings.Contains(said, why) {
			t.Errorf("it does not fail with %q: %v\n%s", why, err, said)
		}
		if now := git(t, w.child, "for-each-ref"); now != before {
			t.Errorf("after a fetch that failed the branches are\n%s", now)
		}
	}
	fails("satelle serve fetches for this, and it does not run")
	stop := w.answersThem()
	why := "the factory trial is not connected to GitHub"
	g.says(http.StatusConflict, why)
	fails(why)
	g.why.Store(nil)
	if said, err := w.fetchesAs(ofAgent, "sto_1"); err != nil {
		t.Errorf("it does not fetch once the server gives a token: %v\n%s", err, said)
	}
	stop()
}

func TestOnAMachineThatWasNotStartedAFetchUsesItsOwnSignIn(t *testing.T) {
	w := newTrial(t)
	bare := w.upstream("origin", "main")
	w.apply()
	w.story("sto_1", "child")
	for _, kind := range []string{ofAgent, ofScript} {
		want := lands(t, bare, "main", "for-"+kind)
		if said, err := w.fetchesAs(kind, "sto_1"); err != nil {
			t.Fatalf("%s cannot fetch: %v\n%s", kind, err, said)
		}
		if got := git(t, w.child, "rev-parse", "refs/remotes/origin/main"); got != want {
			t.Errorf("%s finds %s, and not %s", kind, got, want)
		}
	}
}
