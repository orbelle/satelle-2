package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/imagetest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	coderKey  = "the-key-of-the-coder-4711"
	readerKey = "the-key-of-the-reader-0815"
	gitToken  = "the-token-for-git-2718"

	agentStandIn = `#!/bin/sh
test "$1" != --version || { echo "PROGRAM 7.1"; exit; }
case PROGRAM in
claude)
	cat > /dev/null
	say() { printf '{"type":"result","is_error":false,"structured_output":{"verdict":"%s","reason":"%s"}}\n' "$1" "$2"; exit; } ;;
*) say() { printf '{"type":"result","is_error":false,"result":"{\\"verdict\\":\\"%s\\",\\"reason\\":\\"%s\\"}"}\n' "$1" "$2"; exit; } ;;
esac
test "$(printf %s "$OWN" | sha256sum | cut -c 1-64)" = RIGHT || { echo '{"type":"result","is_error":true,"result":"Invalid API key"}'; exit 1; }
test -z "${OTHER-}${SATELLE_GIT_TOKEN-}${SATELLE_AGENT_SIGNIN_KEY-}" || say failed "it was given what is not its own"
test -n "${SATELLE_ITEM-}" || say passed ok
test PROGRAM != claude || echo made > "made-$SATELLE_ITEM"
say passed "PROGRAM did it"
`
	quill      = "#!/bin/sh\ntest \"${1-}\" = version && echo quill 3.2 || echo written with a quill\n"
	newerQuill = "#!/bin/sh\ntest \"${1-}\" = version && echo quill 3.3 || echo written with a newer quill\n"
)

func agentProgram(program, own, right, other string) string {
	return strings.NewReplacer("PROGRAM", program, "OWN", own, "RIGHT", fmt.Sprintf("%x", sha256.Sum256([]byte(right))), "OTHER", other).Replace(agentStandIn)
}

func packed(t *testing.T, name, text string) string {
	t.Helper()
	var all bytes.Buffer
	zipped := gzip.NewWriter(&all)
	tarred := tar.NewWriter(zipped)
	if err := tarred.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarred.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := tarred.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func (w *world) workerImage() imagetest.Image {
	t := w.t
	t.Helper()
	programs, out := t.TempDir(), t.TempDir()
	if err := os.Link(w.newer.program, filepath.Join(programs, "satelle")); err != nil {
		t.Fatal(err)
	}
	build := toolchainCommand("go", "run", "./cmd/images", "-programs", programs, "-commit", "built", "-version", "2.3.0", "-created", time.Now().Format(time.RFC3339),
		"-arch", runtime.GOARCH, "-out", out, "worker")
	build.Dir = repoRoot(t)
	if said, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the image cannot be built: %v\n%s", err, said)
	}
	return imagetest.Read(t, filepath.Join(out, "satelle-2-worker-built.oci.tar"))
}

func (w *world) holdsWhatAWorkerNeeds(image imagetest.Image) {
	t := w.t
	t.Helper()
	if user := image.Config.User; user != "10001:10001" || !strings.Contains(image.Files["etc/passwd"].Text, "\nsatelle:x:10001:10001:") {
		t.Errorf("the image starts as %q, and its users are\n%s", user, image.Files["etc/passwd"].Text)
	}
	var home []string
	for name, f := range image.Files {
		if strings.HasPrefix("/"+name, image.Config.WorkingDir+"/") {
			if f.UID != 10001 || f.GID != 10001 {
				t.Errorf("%s belongs to %d:%d", name, f.UID, f.GID)
			}
			if f.Kind != tar.TypeDir {
				home = append(home, name)
			}
		}
		runs := f.Kind != tar.TypeDir && f.Mode&0o111 != 0
		if base := path.Base(name); base == "docker.sock" || runs && slices.Contains([]string{"docker", "claude", "grok", "agy", "quill"}, base) {
			t.Errorf("the image holds %s", name)
		}
	}
	slices.Sort(home)
	if !slices.Equal(home, []string{"home/satelle/.bash_logout", "home/satelle/.bashrc", "home/satelle/.local/bin/satelle", "home/satelle/.profile"}) {
		t.Errorf("the home of the image holds %q", home)
	}
	released, err := os.ReadFile(w.newer.program)
	if err != nil {
		t.Fatal(err)
	}
	if image.Files["home/satelle/.local/bin/satelle"].Text != string(released) {
		t.Error("the program of the image is not the one that was released")
	}
	for _, name := range []string{"usr/bin/bash", "usr/bin/git", "usr/bin/ps", "usr/bin/tini", "usr/bin/xz", "home/satelle/.local/bin/satelle"} {
		if f := image.Files[name]; f.Kind != tar.TypeReg || f.Mode&0o111 != 0o111 || f.Text == "" {
			t.Errorf("%s is no program that each user can run: its kind is %q and its mode %o", name, f.Kind, f.Mode)
		}
	}
	for name, part := range map[string]string{"etc/gitconfig": "[user]", "etc/ssl/certs/ca-certificates.crt": "BEGIN CERTIFICATE"} {
		if !strings.Contains(image.Files[name].Text, part) {
			t.Errorf("%s of the image holds no %s", name, part)
		}
	}
}

type gate struct {
	address string
	mu      sync.Mutex
	free    *sync.Cond
	shut    bool
	conns   map[net.Conn]bool
}

func gateTo(t *testing.T, to string) *gate {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{address: l.Addr().String(), conns: map[net.Conn]bool{}}
	g.free = sync.NewCond(&g.mu)
	t.Cleanup(func() { l.Close(); g.open() })
	go func() {
		for {
			from, err := l.Accept()
			if err != nil {
				return
			}
			go g.pass(from, to)
		}
	}()
	return g
}

func (g *gate) pass(from net.Conn, to string) {
	g.mu.Lock()
	for g.shut {
		g.free.Wait()
	}
	g.conns[from] = true
	g.mu.Unlock()
	testutil.Pass(from, to)
	g.mu.Lock()
	delete(g.conns, from)
	g.mu.Unlock()
}

func (g *gate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = true
	for from := range g.conns {
		from.Close()
	}
}

func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = false
	g.free.Broadcast()
}

type started struct {
	*testutil.Program
	w                *world
	root, home, port string
}

func (w *world) starts(image imagetest.Image, named ...string) *started {
	t := w.t
	t.Helper()
	root, err := os.MkdirTemp(commandRoot(t), "worker-")
	if err != nil {
		t.Fatal(err)
	}
	s := &started{w: w, root: root, home: filepath.Join(root, image.Config.WorkingDir)}
	tmp := filepath.Join(root, "tmp")
	for _, dir := range []string{s.home, tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, f := range image.Files {
		at := "/" + name
		if f.Kind != tar.TypeReg || !strings.HasPrefix(at, image.Config.WorkingDir+"/") && at != image.Config.Entrypoint[0] && at != "/etc/gitconfig" {
			continue
		}
		to := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := writeLocked(to, []byte(f.Text), os.FileMode(f.Mode)); err != nil {
			t.Fatal(err)
		}
	}
	words := slices.Concat(image.Config.Entrypoint, image.Config.Cmd)
	for i, word := range words {
		if strings.HasPrefix(word, "/") {
			words[i] = filepath.Join(root, word)
		}
	}
	cmd := fixtureCommand(t, words[0], words[1:]...)
	cmd.Dir, cmd.Env = s.home, nil
	for _, e := range image.Config.Env {
		cmd.Env = append(cmd.Env, strings.ReplaceAll(e, image.Config.WorkingDir, s.home))
	}
	cmd.Env = slices.Concat(cmd.Env, handedOn(), []string{"TMPDIR=" + tmp, "GIT_CONFIG_SYSTEM=" + filepath.Join(root, "etc", "gitconfig")}, named)
	if !w.leftOpen {
		s.Program = testutil.Start(t, cmd)
		return s
	}
	writeFile(t, filepath.Join(s.home, ".config", "satelle", "program"), "no folder, so the program stays readable at its exec")
	if err := testutil.LeftOpen(func() { s.Program = testutil.Start(t, cmd) }); err != nil {
		t.Fatalf("the ports of a worker cannot be read here: %v", err)
	}
	if t.Failed() {
		t.FailNow()
	}
	return s
}

func (w *world) startsWithAPort(image imagetest.Image, named ...string) *started {
	w.t.Helper()
	for {
		free, err := net.Listen("tcp", ":0")
		if err != nil {
			w.t.Fatal(err)
		}
		_, port, err := net.SplitHostPort(free.Addr().String())
		if err != nil {
			w.t.Fatal(err)
		}
		free.Close()
		s := w.starts(image, append(slices.Clone(named), "SATELLE_HEALTH_PORT="+port)...)
		s.port = port
		taken := false
		w.await("the worker answers", func() bool {
			if taken = s.Ended() && strings.Contains(s.Said(), "address already in use"); taken {
				return true
			}
			s.Alive()
			status, _ := s.health()
			return status != 0
		})
		if !taken {
			w.runs = append(w.runs, s.Program)
			return s
		}
	}
}

func (s *started) health() (status int, body string) {
	said, err := http.Get("http://127.0.0.1:" + s.port + "/healthz")
	if err != nil {
		return 0, err.Error()
	}
	defer said.Body.Close()
	text, _ := io.ReadAll(said.Body)
	return said.StatusCode, strings.TrimSpace(string(text))
}

func (s *started) phase(status int, phase string) {
	s.w.t.Helper()
	s.w.await(fmt.Sprintf("the worker answers %d and %s", status, phase), func() bool {
		got, said := s.health()
		return got == status && said == `{"phase":"`+phase+`"}`
	})
}

func (s *started) satelle(args ...string) string {
	t := s.w.t
	t.Helper()
	cmd := fixtureCommand(t, filepath.Join(s.home, ".local", "bin", "satelle"), args...)
	cmd.Dir, cmd.Env = s.home, s.Cmd.Env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("satelle %v of the worker: %v\n%s", args, err, out)
	}
	return string(out)
}

func (s *started) commandLines() string {
	t := s.w.t
	t.Helper()
	args := []string{"-ww", "-o", "args="}
	for _, pid := range testutil.ProcessesUnder(s.root) {
		args = append(args, "-p", strconv.Itoa(pid))
	}
	out, err := fixtureCommand(t, "ps", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("ps %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (s *started) listening() (ports []string) {
	t := s.w.t
	t.Helper()
	var own map[string]bool
	s.w.await("the ports of each process of the worker can be read", func() bool {
		own = map[string]bool{}
		for _, pid := range testutil.ProcessesUnder(s.root) {
			folder := fmt.Sprintf("/proc/%d/fd", pid)
			if _, err := os.ReadDir(folder); errors.Is(err, fs.ErrPermission) {
				return false
			}
			open, _ := filepath.Glob(folder + "/*")
			for _, fd := range open {
				if to, err := os.Readlink(fd); err == nil {
					own[to] = true
				}
			}
		}
		return true
	})
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		text, err := os.ReadFile(table)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(text), "\n") {
			at := strings.Fields(line)
			if len(at) < 10 || at[3] != "0A" || !own["socket:["+at[9]+"]"] {
				continue
			}
			port, err := strconv.ParseUint(at[1][strings.LastIndex(at[1], ":")+1:], 16, 16)
			if err != nil {
				t.Fatal(err)
			}
			ports = append(ports, strconv.FormatUint(port, 10))
		}
	}
	return ports
}

func (s *started) diskHolds(secret string) (files string) {
	t := s.w.t
	t.Helper()
	code := 0
	s.w.await("the disk is searched while no file goes away", func() bool {
		search := fixtureCommand(t, "grep", "-rlF", "-f", "-", s.root)
		search.Stdin = strings.NewReader(secret)
		out, err := search.CombinedOutput()
		files, code = string(out), 0
		var left *exec.ExitError
		if errors.As(err, &left) {
			code = left.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code != 2
	})
	if code == 1 {
		return ""
	}
	return files
}

func gitHost(t *testing.T, repositories string, good func(path, token string) bool, api http.Handler) *httptest.Server {
	t.Helper()
	at, err := fixtureCommand(t, "git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + repositories, "GIT_HTTP_EXPORT_ALL=1"}}
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if api != nil && strings.HasPrefix(r.URL.Path, "/api/v3/") {
			api.ServeHTTP(w, r)
			return
		}
		if _, word, _ := r.BasicAuth(); !good(r.URL.Path, word) {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(host.Close)
	return host
}

func shown(body string) string {
	return strings.Join(strings.Fields(html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(body, " "))), " ")
}

func (w *world) opened(view, key string) string {
	w.t.Helper()
	page := w.item("/f/trial/" + view + "?open=" + key)
	if !strings.HasSuffix(page.URL.Path, "/"+key) {
		return ""
	}
	return shown(page.Body)
}

func (w *world) machinesShown() (keys []string) {
	w.t.Helper()
	for _, row := range regexp.MustCompile(`<tr class="row" id="(machine-\d+)"`).FindAllStringSubmatch(w.open("/f/trial/machines"), -1) {
		keys = append(keys, row[1])
	}
	return keys
}

func (w *world) machineWith(text string) (key string) {
	w.t.Helper()
	keys := w.machinesShown()
	if i := slices.IndexFunc(keys, func(key string) bool { return strings.Contains(w.opened("status", key), text) }); i >= 0 {
		return keys[i]
	}
	return ""
}

func (m *machine) makeChild() {
	t := m.w.t
	t.Helper()
	child, bare := filepath.Join(m.home, "child"), filepath.Join(m.w.remotes, "child.git")
	writeFile(t, filepath.Join(child, "README"), "a child\n")
	git(t, child, "init", "-q", "-b", "main")
	git(t, child, "add", "--all")
	git(t, child, "commit", "-q", "-m", "Start")
	git(t, child, "clone", "-q", "--bare", child, bare)
	git(t, child, "remote", "add", "origin", bare)
	git(t, bare, "config", "http.receivepack", "true")
}

func TestAMachineWithNobodyPresentBecomesAWorkerDoesAStoryAndLeaves(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.leftOpen = true
	w.serveThePages()
	image := w.workerImage()
	w.holdsWhatAWorkerNeeds(image)

	files := map[string]string{"claude": agentProgram("claude", "CODER_KEY", coderKey, "READER_KEY"),
		"grok.tar.gz": packed(t, "grok-7.1/bin/grok", agentProgram("grok", "READER_KEY", readerKey, "CODER_KEY")), "quill": quill, "quill-3.3": newerQuill, "gh": testutil.Gh}
	tools := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, files[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	t.Cleanup(tools.Close)
	statuses := make(chan string, 8)
	watch := &lineWatch{}
	good := func(_, token string) bool {
		if token != gitToken {
			return false
		}
		watch.looks("/child.git", token)
		return true
	}
	host := gitHost(t, w.remotes, good, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		at, ok := strings.CutPrefix(r.URL.Path, "/api/v3/repos/team/child/statuses/")
		if word, signed := strings.CutPrefix(r.Header.Get("Authorization"), "token "); !ok || r.Method != http.MethodPost || !signed || !good(r.URL.Path, word) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		statuses <- at + " " + r.FormValue("context") + " " + r.FormValue("state")
		w.WriteHeader(http.StatusCreated)
	}))
	repositories, downloads := gateTo(t, host.Listener.Addr().String()), gateTo(t, tools.Listener.Addr().String())
	gitURL, toolURL := "https://"+repositories.address, "https://"+downloads.address
	tool := func(name, file, more string) string {
		return fmt.Sprintf("[tools.%s]\nurl = \"%s/%s\"\nsha256 = \"%x\"\n%s\n", name, toolURL, file, sha256.Sum256([]byte(files[file])), more)
	}
	asksGh := fmt.Sprintf("signed=$(gh auth token --hostname %s)\ntest \"$(printf %%s \"$signed\" | sha256sum | cut -c 1-64)\" = %x\nif gh auth token --hostname github.com; then exit 1; fi\n",
		repositories.address, sha256.Sum256([]byte(gitToken)))
	flow := func(name, second string) string {
		return fmt.Sprintf("name = %q\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\n%s\npass = \"last\"\n[steps.last]\nend = true\n", name, second)
	}

	toolsWith := func(quillFile, version string) string {
		return tool("claude", "claude", "version = \"7.1\"") + tool("grok", "grok.tar.gz", "version = \"7.1\"\nbin = [\"grok-7.1/bin/grok\"]") + tool("quill", quillFile, "version = \""+version+"\"\ncheck = [\"version\"]") + tool("gh", "gh", "version = \"2.108.0\"")
	}

	m := w.machine("laptop", w.newer)
	m.makeChild()
	m.makeFactory("trial", map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nurl = \"" + gitURL + "/child.git\"\n[secrets.OTHER]\ncommand = \"other\"\n[people]\nann = [\"owner\"]\n",
		"agents.toml": "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"one\"\nlimit = \"2h\"\nsign_in = [\"CODER_KEY\"]\n" +
			"[agents.reader]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"two\"\nlimit = \"2h\"\nsign_in = [\"READER_KEY\"]\n",
		"tools.toml":           toolsWith("quill", "3.2"),
		"workflows/small.toml": flow("small", "command = \"work\"\ngates = [\"seen\"]"),
		"workflows/held.toml":  flow("held", "command = \"hold\""),
		"workflows/rules.toml": "[gates.seen]\nreview = \"do\"\nagents = [\"reader\"]\n[[workflows.rule]]\nworkflow = \"held\"\ncategory = \"held\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		"scripts/work": "#!/bin/sh\nset -e\n" + asksGh + "echo \"signed in with $signed\"\ntest -e \"made-$SATELLE_ITEM\"\nquill > written\ngit add written\ngit commit --quiet -m written\ngit fetch --quiet origin main\ngit push --quiet origin \"HEAD:refs/heads/by-the-step-$SATELLE_ITEM\"\n" +
			"gh api --hostname " + repositories.address + " --method POST \"repos/team/child/statuses/$(git rev-parse HEAD)\" -f state=success -f context=trial\n",
		"scripts/other": "#!/bin/sh\necho a-secret-of-the-factory\n",
		"scripts/hold":  "#!/bin/sh\nset -e\n" + asksGh + "test -e \"made-$SATELLE_ITEM\"\nwhile test ! -e \"$HOME/open\"; do sleep 0.1; done\n",
	})
	m.login()
	m.ok("join", "--as", "lead", "--no-service")

	vault := filepath.Join(m.home, "vault")
	made := m.command("key", "new", "worker", "--work", "--factory", "trial", "--to", `umask 077; cat > "$VAULT"`)
	made.Env = append(slices.Clone(made.Env), "VAULT="+vault)
	w.confirmed(made)
	raw, err := os.ReadFile(vault)
	if err != nil {
		t.Fatal(err)
	}
	workKey := strings.TrimSpace(string(raw))

	ca := filepath.Join(m.home, "ca.pem")
	writeFile(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tools.Certificate().Raw})))
	gates := []*gate{repositories, downloads}
	for _, s := range w.services {
		g := gateTo(t, s.at)
		s.PassTo(g.address)
		gates = append(gates, g)
	}
	server, hub := gates[2], gates[3]
	given := []string{"SSL_CERT_FILE=" + ca, "GIT_SSL_CAINFO=" + ca, "SATELLE_SERVER=" + w.server, "SATELLE_FACTORY_URL=" + gitURL + "/trial.git",
		"SATELLE_AGENT_SIGNIN_KEY=" + workKey, "SATELLE_GIT_TOKEN=" + gitToken, "CODER_KEY=" + coderKey, "READER_KEY=" + readerKey}
	client := w.client()
	raises := func(title, category string) string {
		t.Helper()
		return client.raises(map[string]any{"key": title, "title": title, "category": category, "repository": "child", "text": "a text"})
	}

	first := w.starts(image, given...)
	w.runs = append(w.runs, first.Program)
	w.await("the page shows the machine, with nothing to do", func() bool { return w.machineWith("Works on nothing") != "" })
	small := raises("a small one", "small")
	w.await("the page shows the first story done", func() bool { return w.pageShows(small, "last") })
	pushed := git(t, filepath.Join(w.remotes, "child.git"), "rev-parse", "refs/heads/by-the-step-"+small)
	select {
	case got := <-statuses:
		if got != strings.TrimSpace(pushed)+" trial success" {
			t.Errorf("the step pushed %s, and the status is %q", pushed, got)
		}
	default:
		t.Error("the step set no status")
	}

	held := raises("a held one", "held")
	var machine string
	w.await("the page shows the machine at the second step", func() bool {
		machine = w.machineWith("Works on a held one step :second")
		return machine != "" && w.pageShows(held, "second")
	})

	if ports := first.listening(); len(ports) != 0 {
		t.Errorf("without a port for its health the worker listens on %v", ports)
	}
	if said := first.satelle("log", "--json"); !strings.Contains(said, "signed in with [hidden]") {
		t.Errorf("the log does not say that gh is signed in in a step:\n%s", said)
	}
	lines := first.commandLines()
	if !strings.Contains(lines, "satelle serve") {
		t.Errorf("satelle serve is not among\n%s", lines)
	}
	places := map[string]string{"a command line": lines, "what the worker printed": first.Said(), "satelle log": first.satelle("log", "--json"),
		"the page": w.open("/f/trial/"), "the stories": w.open("/f/trial/stories"), "the machines": w.open("/f/trial/machines"), "the agents": w.open("/f/trial/agents"),
		"the page of the machine": w.opened("status", machine), "the page of the coder": w.opened("agents", "agent-coder"), "the page of the reader": w.opened("agents", "agent-reader"),
		"the settings of the image": fmt.Sprintf("%+v", image.Config)}
	for name, secret := range map[string]string{"the key for work": workKey, "the token for git": gitToken, "the key of the coder": coderKey, "the key of the reader": readerKey} {
		for where, text := range places {
			if text == "" || secret == "" || strings.Contains(text, secret) {
				t.Errorf("%s holds %s, or one of them is empty", where, name)
			}
		}
		for file, f := range image.Files {
			if strings.Contains(f.Text, secret) {
				t.Errorf("%s of the image holds %s", file, name)
			}
		}
		if files := first.diskHolds(secret); files != "" {
			t.Errorf("%s is on the disk:\n%s", name, files)
		}
	}

	watch.mu.Lock()
	if !watch.seen || watch.leaked != "" {
		t.Errorf("git was seen at work: %v, and this command line holds the token: %q", watch.seen, watch.leaked)
	}
	watch.mu.Unlock()

	w.stop(first.Program)
	w.await("nothing of the worker runs", func() bool { return len(testutil.ProcessesUnder(first.root)) == 0 })
	w.await("the page says that the machine has left", func() bool { return strings.Contains(w.opened("status", machine), "its serve does not run") })

	for _, g := range gates {
		g.close()
	}
	second := w.startsWithAPort(image, given...)
	second.phase(http.StatusOK, "signing in")
	server.open()
	second.phase(http.StatusOK, "cloning")
	repositories.open()
	second.phase(http.StatusOK, "joining")
	hub.open()
	second.phase(http.StatusOK, "installing")
	downloads.open()
	second.phase(http.StatusOK, "working")
	w.await("the page shows another machine at the second step", func() bool {
		next := w.machineWith("Works on a held one step :second")
		return next != "" && next != machine
	})
	if ports := second.listening(); !slices.Equal(ports, []string{second.port}) {
		t.Errorf("the worker listens on %v, and the port for its health is %s", ports, second.port)
	}
	writeFile(t, filepath.Join(m.factory, ".satelle", "tools.toml"), toolsWith("quill-3.3", "3.3"))
	git(t, m.factory, "commit", "-q", "-a", "-m", "A newer quill")
	git(t, m.factory, "push", "-q", "origin", "main")
	w.await("a prime applies the newer tool", func() bool {
		out, err := m.satelle("apply")
		if err != nil && !strings.Contains(out, "apply is refused here: only the prime changes the factory, no machine is prime now, and nothing was changed") {
			t.Fatalf("satelle apply on %s: %v\n%s", m.name, err, out)
		}
		return err == nil
	})
	w.await("the worker installs the newer tool", func() bool { second.Alive(); return strings.Contains(second.Said(), "tool quill 3.3: installed") })
	writeFile(t, filepath.Join(second.home, "open"), "")
	w.await("the page shows the held story done", func() bool { return w.pageShows(held, "last") })
	after := raises("a small one with the newer tool", "small")
	w.await("the page shows the story after it done", func() bool { return w.pageShows(after, "last") })
	if said := git(t, filepath.Join(w.remotes, "child.git"), "show", "refs/heads/by-the-step-"+after+":written"); said != "written with a newer quill" {
		t.Errorf("with the newer tool the step wrote %q", said)
	}
	var log record
	if err := json.Unmarshal([]byte(second.satelle("log", "--json")), &log); err != nil {
		t.Fatal(err)
	}
	w.endedOnce(log, small, held, after)
	for _, c := range []struct {
		did, step string
		times     int
	}{{"lapsed", "first", 0}, {"lapsed", "second", 1}, {"started", "first", 1}, {"started", "second", 2}} {
		if n := log.times(held, c.did, c.step); n != c.times {
			t.Errorf("satelle log holds %q of the step %s %d times and not %d", c.did, c.step, n, c.times)
		}
	}

	server.close()
	hub.close()
	w.runs = slices.DeleteFunc(w.runs, func(p *testutil.Program) bool { return p == second.Program })
	left := make(chan error, 1)
	go func() { left <- second.Stop() }()
	second.phase(http.StatusOK, "stopping")
	server.open()
	hub.open()
	if err := <-left; err != nil {
		t.Errorf("the worker that was asked for its health ended with %v", err)
	}

	third := w.startsWithAPort(image, given...)
	third.phase(http.StatusOK, "working")
	listed := func() bool { return regexp.MustCompile(`(?m)^worker\s.*for work only`).MatchString(m.ok("key", "ls")) }
	if !listed() {
		t.Error("satelle key ls does not show the key for work")
	}
	m.ok("key", "revoke", "worker")
	if listed() {
		t.Error("satelle key ls still shows the key that was revoked")
	}
	third.phase(http.StatusServiceUnavailable, "signed out")
	w.stop(third.Program)

	fourth := w.startsWithAPort(image, "SATELLE_AGENT_SIGNIN_KEY=a-key-and-no-server")
	fourth.phase(http.StatusServiceUnavailable, "ended")
	w.runs = slices.DeleteFunc(w.runs, func(p *testutil.Program) bool { return p == fourth.Program })
	var code *exec.ExitError
	if err := fourth.Stop(); !errors.As(err, &code) || code.ExitCode() != 1 {
		t.Errorf("the worker that ended by itself ended with %v", err)
	}
}
