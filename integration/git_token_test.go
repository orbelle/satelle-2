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
	"strings"
	"sync"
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
}

func (f *forge) good(token string) bool {
	_, permissions, ends := f.Given(token)
	if permissions["contents"] != "write" || !ends.After(time.Now()) {
		return false
	}
	f.looks(f.address, token)
	return true
}

func (f *forge) tokens() (all []string) {
	for _, secret := range f.Secrets() {
		if _, permissions, _ := f.Given(secret); permissions["contents"] != "" {
			all = append(all, secret)
		}
	}
	return all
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

func TestAWorkerWithoutAGitTokenWorksWithTokensOfTheServerAndGoesOnWhenTheyEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.github = githubtest.New(t)
	f := &forge{GitHub: w.github}
	host, api := gitHost(t, w.remotes, func(_, token string) bool { return f.good(token) }, nil), w.github.Listener.Addr().String()
	f.address = oneAddress(t, func() string { return host.Listener.Addr().String() }, func() string { return api })
	w.github.URL = "http://" + f.address
	w.github.Installs(7, "acme", []string{"ann-at-github"}, githubtest.Repository{ID: 71, Name: "acme/trial"}, githubtest.Repository{ID: 72, Name: "acme/child"})
	w.github.SignsIn("ann-at-github")
	w.serveThePages()
	image := w.workerImage()

	program := agentProgram("claude", "CODER_KEY", coderKey, "READER_KEY")
	tools := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, program) }))
	t.Cleanup(tools.Close)
	m := w.machine("laptop", w.newer)
	m.makeChild()
	m.makeFactory("trial", map[string]string{
		"satelle.toml":         "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nurl = \"https://" + f.address + "/child.git\"\n[secrets.OTHER]\ncommand = \"other\"\n[people]\nann = [\"owner\"]\n",
		"agents.toml":          "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"one\"\nlimit = \"2h\"\nsign_in = [\"CODER_KEY\"]\n",
		"tools.toml":           fmt.Sprintf("[tools.claude]\nurl = \"%s/claude\"\nsha256 = \"%x\"\nversion = \"7.1\"\n", tools.URL, sha256.Sum256([]byte(program))),
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\ncommand = \"push\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[[workflows.rule]]\nworkflow = \"small\"\n",
		"scripts/push": "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\ngit fetch --quiet origin main\ngit push --quiet origin \"HEAD:refs/heads/before-$SATELLE_ITEM\"\nwhile test ! -e \"$HOME/open-$SATELLE_ITEM\"; do sleep 0.1; done\n" +
			"echo late > late\ngit add late\ngit commit --quiet -m late\ngit fetch --quiet origin main\ngit push --quiet origin \"HEAD:refs/heads/after-$SATELLE_ITEM\"\n",
		"scripts/other": "#!/bin/sh\necho a-secret-of-the-factory\n",
	})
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
		accepted []string
		rights   map[string]string
		starts   func(named ...string) *started
	}{
		{"in the image", []string{"contents", "pull_requests", "statuses"}, map[string]string{"contents": "write", "pull_requests": "write", "statuses": "write", "metadata": "read"}, func(named ...string) *started { return w.starts(image, named...) }},
		{"on a plain machine", []string{"contents"}, map[string]string{"contents": "write", "metadata": "read"}, w.startsPlain},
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
		w.await("the script "+c.where+" has pushed", func() bool { return pushed("before") })
		w.github.EndsTokens()
		writeFile(t, filepath.Join(last.home, "open-"+id), "")
		w.await("the story "+c.where+" is done", func() bool { return w.pageShows(id, "last") })
		if !pushed("after") || !strings.Contains(git(t, bare, "ls-tree", "--name-only", "after-"+id), "made-"+id) {
			t.Errorf("%s what was made is not at the remote", c.where)
		}

		tokens := f.tokens()
		places := map[string]string{"what the worker printed": last.Said(), "satelle log": last.satelle("log", "--json"), "satelle status": last.satelle("status"),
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
	raises("a story without a token")
	says(last, "the App is suspended at GitHub")
}
