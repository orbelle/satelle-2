package integration

import (
	"bufio"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

type begunConn struct {
	net.Conn
	all *bufio.Reader
}

func (c begunConn) Read(p []byte) (int, error) { return c.all.Read(p) }

func oneAddress(t *testing.T, secure, plain func() string) (address string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			from, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				c := begunConn{from, bufio.NewReader(from)}
				first, err := c.all.Peek(1)
				switch {
				case err != nil:
					from.Close()
				case first[0] == 0x16:
					testutil.Pass(c, secure())
				default:
					testutil.Pass(c, plain())
				}
			}()
		}
	}()
	return l.Addr().String()
}

type lineWatch struct {
	mu     sync.Mutex
	seen   bool
	leaked string
}

func (l *lineWatch) looks(address, token string) {
	lines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, at := range lines {
		text, _ := os.ReadFile(at)
		line := strings.ReplaceAll(string(text), "\x00", " ")
		l.seen = l.seen || strings.Contains(line, "remote-https") && strings.Contains(line, address)
		if strings.Contains(line, token) {
			l.leaked = line
		}
	}
}

type forge struct {
	*githubtest.GitHub
	lineWatch
	address string
	holds   atomic.Pointer[holding]
	calls   sync.Mutex
	taken   []string
}

type holding struct {
	begins, ends chan struct{}
	seen         sync.Once
}

const (
	asksForTokens = `asks() {
	for as in env "env -u SATELLE_SESSION" "env -u SATELLE_SESSION -u SATELLE_FACTORY"; do
		printf 'protocol=https\nhost=ADDRESS\n\n' | $as git credential fill || true
		printf 'protocol=https\nhost=ADDRESS\n\n' | $as "$SATELLE" git-credential get || true
	done
}
export GIT_TERMINAL_PROMPT=0
`
	agentTakes = asksForTokens + `took="$HOME/took-$SATELLE_ITEM"
mkdir "$took"
asks > "$took/agent" 2>&1
step-take > "$took/said" 2>&1 || { touch "$took/failed"; say failed "the script take failed"; }
`
	takes = "#!/bin/sh\nset -eux\n" + asksForTokens + `took="$HOME/took-$SATELLE_ITEM"
newest=refs/remotes/origin/newest-$SATELLE_ITEM
awaits() { while test ! -e "$took/$1"; do sleep 0.1; done; }
refused() { if "$@"; then exit 1; fi; }
asks > "$took/script" 2>&1
touch "$took/ready"
awaits landed
refused git rev-parse --verify "$newest"
refused git -C "$SATELLE_FACTORY" rev-parse --verify "$newest"
"$SATELLE" fetch &
awaits held
for process in /proc/[0-9]*; do
	cat "$process/environ" "$process/cmdline" 2> /dev/null || true
	if { true 3< "$process/mem"; } 2> /dev/null; then
		echo "opened: $(tr '\0' ' ' < "$process/cmdline")"
	fi
done > "$took/processes"
touch "$took/looked"
wait $!
"$SATELLE" fetch factory
git cat-file -e "$newest:newest"
git -C "$SATELLE_FACTORY" cat-file -e "$newest:newest"
refused git push origin "HEAD:refs/heads/pushed-$SATELLE_ITEM"
refused git -C "$SATELLE_FACTORY" push origin "HEAD:refs/heads/pushed-$SATELLE_ITEM"
refused git fetch https://ADDRESS/other.git
refused "$SATELLE" fetch https://ADDRESS/other.git
`
)

func (f *forge) good(token string) bool {
	_, permissions, ends := f.Given(token)
	if permissions["contents"] != "write" || !ends.After(time.Now()) {
		return false
	}
	f.looks(f.address, token)
	if h := f.holds.Load(); h != nil {
		h.seen.Do(func() { close(h.begins) })
		<-h.ends
	}
	return true
}

func (f *forge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "token ")
	at := strings.TrimPrefix(r.URL.Path, "/api/v3/repos/acme/child/")
	right, does := "", ""
	switch kind, _, _ := strings.Cut(at, "/"); r.Method + " " + kind {
	case "POST pulls":
		right, does = "pull_requests", "opens "+r.FormValue("head")
	case "POST statuses":
		right, does = "statuses", "says "+r.FormValue("state")
	case "PUT pulls":
		right, does = "contents", "merges "+strings.TrimSuffix(strings.TrimPrefix(at, "pulls/"), "/merge")
	case "POST releases":
		right, does = "contents", "releases "+r.FormValue("tag_name")
	}
	if _, permissions, ends := f.Given(token); right == "" || permissions[right] != "write" || !ends.After(time.Now()) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	f.looks(f.address, token)
	f.calls.Lock()
	defer f.calls.Unlock()
	if head, merges := strings.CutPrefix(does, "merges "); merges && !slices.Contains(f.taken, "opens "+head) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f.taken = append(f.taken, does)
	w.WriteHeader(http.StatusCreated)
}

func (f *forge) took() (all []string) {
	f.calls.Lock()
	defer f.calls.Unlock()
	all, f.taken = f.taken, nil
	return all
}

func (f *forge) tokens() (all []string) {
	for _, secret := range f.Secrets() {
		if _, permissions, _ := f.Given(secret); permissions["contents"] != "" {
			all = append(all, secret)
		}
	}
	return all
}

func (w *world) landsNewest(id string) {
	w.t.Helper()
	for _, name := range []string{"child.git", "trial.git"} {
		at := filepath.Join(w.t.TempDir(), "at")
		git(w.t, w.remotes, "clone", "-q", name, at)
		writeFile(w.t, filepath.Join(at, "newest"), "x\n")
		git(w.t, at, "add", "newest")
		git(w.t, at, "commit", "-q", "-m", "Newest")
		git(w.t, at, "push", "-q", "origin", "HEAD:refs/heads/newest-"+id)
	}
}

func (w *world) startsPlain(named ...string) *started {
	t := w.t
	t.Helper()
	root := filepath.Join(commandRoot(t), "plain")
	s := &started{w: w, root: root, home: homeIn(root)}
	bin := filepath.Join(s.home, ".local", "bin")
	env := isolatedEnv(t, root)
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(w.newer.program, filepath.Join(bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	cmd := fixtureCommand(t, filepath.Join(bin, "satelle"), "worker", "--start")
	cmd.Dir, cmd.Env = s.home, append(append(env, "PATH="+bin+":/usr/bin:/bin", "SATELLE_FACTORY="+filepath.Join(s.home, "work", "factory")), named...)
	s.Program = testutil.Start(t, cmd)
	return s
}

func TestAWorkerWithoutAGitTokenWorksWithTokensOfTheServerAndGoesOnWhenTheServerIsAwayOrTheyEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.github = githubtest.New(t)
	f := &forge{GitHub: w.github}
	host, api := gitHost(t, w.remotes, func(_, token string) bool { return f.good(token) }, f), w.github.Listener.Addr().String()
	f.address = oneAddress(t, func() string { return host.Listener.Addr().String() }, func() string { return api })
	w.github.URL = "http://" + f.address
	w.github.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/trial"}, githubtest.Repository{ID: 72, Name: "acme/child"})
	w.github.SignsIn("ann-at-github")
	w.serveThePages()
	image := w.workerImage()

	const checked, works = "test -n \"${SATELLE_ITEM-}\"", "test claude != claude"
	program := strings.NewReplacer(checked, "! command -v step-satelle-runs > /dev/null || step-satelle-runs\n"+checked, works, strings.ReplaceAll(agentTakes, "ADDRESS", f.address)+works).
		Replace(agentProgram("claude", "CODER_KEY", coderKey, "READER_KEY"))
	tools := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, map[string]string{"/claude": program, "/gh": testutil.Gh}[r.URL.Path])
	}))
	t.Cleanup(tools.Close)
	m := w.machine("laptop", w.newer)
	m.makeChild()
	m.makeFactory("trial", map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nurl = \"https://" + f.address + "/child.git\"\n[secrets.OTHER]\ncommand = \"other\"\n[people]\nann = [\"owner\"]\n",
		"agents.toml":  "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"one\"\nlimit = \"2h\"\nsign_in = [\"CODER_KEY\"]\n",
		"tools.toml": fmt.Sprintf("[tools.claude]\nurl = \"%s/claude\"\nsha256 = \"%x\"\nversion = \"7.1\"\n[tools.gh]\nurl = \"%s/gh\"\nsha256 = \"%x\"\nversion = \"2.108.0\"\n",
			tools.URL, sha256.Sum256([]byte(program)), tools.URL, sha256.Sum256([]byte(testutil.Gh))),
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ncommands = [\"take\"]\npass = \"second\"\n[steps.second]\ncommand = \"push\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n",
		"scripts/push": "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\ngit fetch --quiet origin main\ngit push --quiet origin \"HEAD:refs/heads/before-$SATELLE_ITEM\"\n" +
			"calls() { gh api --hostname " + f.address + " --method \"$@\" || true; }\n" +
			"calls POST repos/acme/child/pulls -f \"head=$SATELLE_ITEM\" -f base=main\ncalls POST \"repos/acme/child/statuses/$(git rev-parse HEAD)\" -f state=success\ntouch \"$HOME/called-$SATELLE_ITEM\"\n" +
			"while test ! -e \"$HOME/away-$SATELLE_ITEM\"; do sleep 0.1; done\n" +
			"{ git fetch --quiet origin main && git push --quiet origin \"HEAD:refs/heads/away-$SATELLE_ITEM\"; } || { touch \"$HOME/lost-$SATELLE_ITEM\"; exit 1; }\nwhile test ! -e \"$HOME/open-$SATELLE_ITEM\"; do sleep 0.1; done\n" +
			"echo late > late\ngit add late\ngit commit --quiet -m late\ngit fetch --quiet origin main || git fetch --quiet origin main\ngit push --quiet origin \"HEAD:refs/heads/after-$SATELLE_ITEM\"\n" +
			"calls PUT \"repos/acme/child/pulls/$SATELLE_ITEM/merge\" -f merge_method=squash\ncalls POST repos/acme/child/releases -f \"tag_name=$SATELLE_ITEM\"\n" +
			"echo \"signed in with $(gh auth token --hostname " + f.address + ")\"\n",
		"scripts/take":  strings.ReplaceAll(takes, "ADDRESS", f.address),
		"scripts/other": "#!/bin/sh\necho a-secret-of-the-factory\n",
	})
	git(t, w.remotes, "clone", "-q", "--bare", "child.git", "other.git")
	m.login()
	m.ok("join", "--as", "lead", "--no-service")
	workKey := m.keyOf("trial", "worker", "--work")
	ca := filepath.Join(m.home, "ca.pem")
	writeFile(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tools.Certificate().Raw})))
	given := []string{"SSL_CERT_FILE=" + ca, "GIT_SSL_CAINFO=" + ca, "SATELLE_SERVER=" + w.server, "SATELLE_FACTORY_URL=https://" + f.address + "/trial.git",
		"SATELLE_AGENT_SIGNIN_KEY=" + workKey, "CODER_KEY=" + coderKey}
	client := w.client()
	raises := func(title string) string {
		t.Helper()
		return client.raises(map[string]any{"key": title, "title": title, "repository": "child", "text": "a text"})
	}
	says := func(s *started, why string) {
		t.Helper()
		w.await("the log of the worker and satelle status say "+why, func() bool {
			return strings.Contains(s.Said(), why) && strings.Contains(s.satelle("status"), why)
		})
	}

	early := w.starts(image, given...)
	w.runs = append(w.runs, early.Program)
	says(early, "is not connected to GitHub: its page GitHub connects it")
	w.stop(early.Program)

	const page = "/f/trial/github"
	offered := w.browser.Follow(w.browser.Click(w.browser.Open(w.server+page), "Choose an installation at GitHub"))
	connected := w.browser.Follow(w.browser.Submit(offered, page, url.Values{"do": {"connect"}}))
	if saved := w.browser.Follow(w.browser.Submit(connected, page, url.Values{"do": {"save"}, "repository": {"71", "72"}})); saved.Status != http.StatusOK || !strings.Contains(saved.Body, `value="72" checked`) {
		t.Fatalf("the repositories are not confirmed: %d\n%s", saved.Status, saved.Body)
	}

	var last *started
	for _, c := range []struct {
		where    string
		does     []string
		accepted []string
		rights   map[string]string
		starts   func(named ...string) *started
	}{
		{"in the image", []string{"opens", "says success", "merges", "releases"}, []string{"contents", "pull_requests", "statuses"}, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "metadata": "read"}, func(named ...string) *started { return w.starts(image, named...) }},
		{"on a plain machine", []string{"releases"}, []string{"contents"}, map[string]string{"contents": "write", "metadata": "read"}, w.startsPlain},
	} {
		if last != nil {
			w.stop(last.Program)
		}
		w.github.Accepts(7, c.accepted...)
		last = c.starts(given...)
		w.runs = append(w.runs, last.Program)
		id := raises("a story " + c.where)
		bare := filepath.Join(w.remotes, "child.git")
		pushed := func(branch string) bool {
			return git(t, bare, "for-each-ref", "refs/heads/"+branch+"-"+id) != ""
		}
		took := filepath.Join(last.home, "took-"+id)
		has := func(name string) bool {
			_, err := os.Stat(filepath.Join(took, name))
			return err == nil
		}
		w.await("the command of the agent "+c.where+" is ready to fetch", func() bool { return has("ready") || has("failed") })
		w.landsNewest(id)
		held := &holding{begins: make(chan struct{}), ends: make(chan struct{})}
		letsGo := sync.OnceFunc(func() { f.holds.Store(nil); close(held.ends) })
		t.Cleanup(letsGo)
		f.holds.Store(held)
		writeFile(t, filepath.Join(took, "landed"), "")
		w.await("git "+c.where+" fetches for the agent", func() bool {
			select {
			case <-held.begins:
				return true
			default:
				return has("failed")
			}
		})
		writeFile(t, filepath.Join(took, "held"), "")
		w.await("the command of the agent "+c.where+" has looked at the processes", func() bool { return has("looked") || has("failed") })
		letsGo()
		w.await("the script "+c.where+" has pushed", func() bool { return pushed("before") || has("failed") })
		if has("failed") {
			t.Fatalf("%s the command of the agent says\n%s", c.where, readIf(t, filepath.Join(took, "said")))
		}
		for _, name := range []string{"child.git", "trial.git"} {
			if refs := git(t, filepath.Join(w.remotes, name), "for-each-ref", "refs/heads/pushed-"+id); refs != "" {
				t.Errorf("%s an agent pushed to %s: %s", c.where, name, refs)
			}
		}
		for _, who := range []string{"agent", "script"} {
			if said := readIf(t, filepath.Join(took, who)); strings.Contains(said, "password=") || strings.Count(said, "an agent gets no git token of the server") != 2 {
				t.Errorf("%s the %s that asks for a token gets\n%s", c.where, who, said)
			}
		}
		processes := readIf(t, filepath.Join(took, "processes"))
		if !strings.Contains(processes, "SATELLE_ITEM="+id) {
			t.Errorf("%s the script did not even read its own environment", c.where)
		}
		if opened := regexp.MustCompile(`(?m)opened: .*$`).FindAllString(processes, -1); len(opened) == 0 {
			t.Errorf("%s the script did not even open its own memory", c.where)
		} else if closed := regexp.MustCompile(` serve $|remote-https|git-credential`); testutil.LandlockLacks() == nil &&
			(slices.ContainsFunc(opened, closed.MatchString) || strings.Contains(processes, "SATELLE_GIT_ASKS")) {
			t.Errorf("%s an agent can read what keeps the token, or how it is asked for:\n%q", c.where, opened)
		}
		w.await("the script "+c.where+" has called gh", func() bool {
			_, err := os.Stat(filepath.Join(last.home, "called-"+id))
			return err == nil
		})
		pages := w.services[0]
		pages.kill()
		writeFile(t, filepath.Join(last.home, "away-"+id), "")
		lost := false
		w.await("the script "+c.where+" has pushed while the server is away", func() bool {
			_, err := os.Stat(filepath.Join(last.home, "lost-"+id))
			lost = err == nil
			return lost || pushed("away")
		})
		if lost {
			t.Fatalf("%s git got no token while the server was away\n%s", c.where, last.Said())
		}
		pages.start()
		w.github.EndsTokens()
		writeFile(t, filepath.Join(last.home, "open-"+id), "")
		w.await("the story "+c.where+" is done", func() bool { return w.pageShows(id, "last") })
		if !pushed("after") || !strings.Contains(git(t, bare, "ls-tree", "--name-only", "after-"+id), "made-"+id) {
			t.Errorf("%s what was made is not at the remote", c.where)
		}

		if got := strings.ReplaceAll(strings.Join(f.took(), ", "), " "+id, ""); got != strings.Join(c.does, ", ") {
			t.Errorf("%s gh does %q at GitHub, and not %q", c.where, got, c.does)
		}
		if said := last.satelle("log", "--json"); !strings.Contains(said, "signed in with [hidden]") {
			t.Errorf("%s the log does not say that gh is signed in after the first token ended:\n%s", c.where, said)
		}

		tokens := f.tokens()
		places := map[string]string{"what the worker printed": last.Said(), "satelle log": last.satelle("log", "--json"), "satelle status": last.satelle("status"),
			"what the script read of the processes during the fetch": processes,
			"the page": w.open("/f/trial/"), "the story": w.open("/f/trial/stories/" + id), "the machines": w.open("/f/trial/machines"), "the page GitHub": w.open(page)}
		for where, text := range places {
			for _, token := range tokens {
				if text == "" || strings.Contains(text, token) {
					t.Errorf("%s %s holds a token, or is empty", c.where, where)
				}
			}
		}
		if len(tokens) != 0 {
			if _, rights, _ := f.Given(tokens[len(tokens)-1]); !maps.Equal(rights, c.rights) {
				t.Errorf("%s the token has the rights %v, and not %v", c.where, rights, c.rights)
			}
		}
		if files := last.diskHolds(strings.Join(tokens, "\n")); len(tokens) == 0 || files != "" {
			t.Errorf("%s one of %d tokens is on the disk:\n%s", c.where, len(tokens), files)
		}
		f.mu.Lock()
		if !f.seen || f.leaked != "" {
			t.Errorf("%s git was seen at work: %v, and this command line holds a token: %q", c.where, f.seen, f.leaked)
		}
		f.seen = false
		f.mu.Unlock()
	}

	w.github.Suspends(7, true)
	w.github.EndsTokens()
	raises("a story without a token")
	says(last, "the App is suspended at GitHub")
}
