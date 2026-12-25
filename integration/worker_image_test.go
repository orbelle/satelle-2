package integration

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/pgtest"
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
	quill = "#!/bin/sh\ntest \"${1-}\" = version && echo quill 3.2 || echo written with a quill\n"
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

func dockerCommand(args ...string) *exec.Cmd {
	cmd := toolchainCommand("docker", args...)
	for _, name := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd
}

func docker(t *testing.T, args ...string) (string, error) {
	t.Helper()
	out, err := dockerCommand(args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func dockerOK(t *testing.T, args ...string) string {
	t.Helper()
	out, err := docker(t, args...)
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return out
}

func dockerRun(t *testing.T, named []string, args ...string) (id string) {
	t.Helper()
	counters := os.Getenv(testutil.CoverEnv)
	if counters != "" {
		args = append([]string{"--volume", counters + ":/counters", "--env", testutil.CoverEnv + "=/counters"}, args...)
	}
	id, remove, err := pgtest.Run(t.Context(), append(dockerCommand().Env, named...), "satelle-worker-test-"+strings.ToLower(rand.Text()), args...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			said, _ := docker(t, "logs", id)
			t.Logf("the container %s says:\n%s", id, said)
		}
		if counters != "" {
			docker(t, "stop", id)
		}
		remove()
	})
	return id
}

func (w *world) workerImage() (image string) {
	t := w.t
	t.Helper()
	programs, out := t.TempDir(), t.TempDir()
	for _, program := range []string{"satelle", "satelle-server", "satelle-hub"} {
		if err := os.Link(w.newer.program, filepath.Join(programs, program)); err != nil {
			t.Fatal(err)
		}
	}
	serving, port, remove, err := pgtest.Publish(t.Context(), dockerCommand().Env, "satelle-registry-test-", 5000,
		"--tmpfs", "/var/lib/registry:size=1g", "--env", "OTEL_TRACES_EXPORTER=none", "registry:3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remove)
	registry := fmt.Sprintf("127.0.0.1:%d", port)
	w.await("the registry answers", func() bool {
		said, err := http.Get("http://" + registry + "/v2/")
		if err != nil {
			return false
		}
		said.Body.Close()
		return said.StatusCode == http.StatusOK
	})
	name := strings.ToLower(rand.Text())
	image = registry + "/satelle-2-worker:" + name
	build := toolchainCommand("go", "run", "./cmd/images", "-programs", programs, "-commit", name, "-version", "2.3.0", "-created", time.Now().Format(time.RFC3339),
		"-arch", runtime.GOARCH, "-out", out, "server", "hub", "worker")
	build.Dir = repoRoot(t)
	if said, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the images cannot be built: %v\n%s", err, said)
	}
	for _, kind := range []string{"server", "hub", "worker"} {
		archive := "satelle-2-" + kind + "-" + name + ".oci.tar"
		dockerOK(t, "run", "--rm", "--user", "1001:1001", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--network", "container:"+serving,
			"--volume", out+":/archives:ro", "quay.io/skopeo/stable:v1.20.0", "copy", "--preserve-digests", "--dest-tls-verify=false",
			"oci-archive:/archives/"+archive, "docker://127.0.0.1:5000/satelle-2-"+kind+":"+name)
		var index struct{ Manifests []struct{ Digest string } }
		if said, err := toolchainCommand("tar", "-xOf", filepath.Join(out, archive), "index.json").Output(); err != nil || json.Unmarshal(said, &index) != nil || len(index.Manifests) != 1 {
			t.Fatalf("%s does not name one image: %v\n%s", archive, err, said)
		}
		if got, want := manifestDigest(t, "http://"+registry+"/v2/satelle-2-"+kind+"/manifests/"+name), index.Manifests[0].Digest; got != want {
			t.Errorf("skopeo copied the image of the %s as %s, and its archive names %s", kind, got, want)
		}
	}
	for _, kind := range []string{"server", "hub"} {
		loaded := "satelle-2-" + kind + ":" + name
		t.Cleanup(func() { docker(t, "rmi", "--force", loaded) })
		if said := dockerOK(t, "load", "--input", filepath.Join(out, "satelle-2-"+kind+"-"+name+".oci.tar")); !strings.Contains(said, "Loaded image: "+loaded) {
			t.Errorf("docker load does not name %s:\n%s", loaded, said)
		}
	}
	t.Cleanup(func() { docker(t, "rmi", "--force", image) })
	if out, err := docker(t, "image", "inspect", image); err == nil {
		t.Fatalf("docker still holds %s, so nothing would be pulled:\n%s", image, out)
	}
	return image
}

func manifestDigest(t *testing.T, url string) string {
	t.Helper()
	asked, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	asked.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json")
	said, err := http.DefaultClient.Do(asked)
	if err != nil {
		t.Fatal(err)
	}
	defer said.Body.Close()
	body, err := io.ReadAll(said.Body)
	if err != nil || said.StatusCode != http.StatusOK {
		t.Fatalf("%s answers %s: %v\n%s", url, said.Status, err, body)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body))
}

type gate struct {
	mu    sync.Mutex
	free  *sync.Cond
	shut  bool
	conns map[net.Conn]bool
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

func (w *world) reachable(image string, addresses ...string) (relay string, gates map[string]*gate) {
	t := w.t
	t.Helper()
	gates = map[string]*gate{}
	sockets, err := os.MkdirTemp("", "relay")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	for _, address := range addresses {
		to, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		l, err := net.Listen("unix", filepath.Join(sockets, to.Port()+".sock"))
		if err != nil {
			t.Fatal(err)
		}
		g := &gate{conns: map[net.Conn]bool{}}
		g.free = sync.NewCond(&g.mu)
		gates[address] = g
		t.Cleanup(func() { l.Close(); g.open() })
		go func() {
			for {
				from, err := l.Accept()
				if err != nil {
					return
				}
				go g.pass(from, to.Host)
			}
		}()
	}
	program := filepath.Join(t.TempDir(), "relay")
	build := toolchainCommand("go", "build", "-o", program, "./integration/testdata/relay")
	build.Env, build.Dir = toolchainEnv("CGO_ENABLED=0"), repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return dockerRun(t, nil, "--user", "0", "--network", "none", "--volume", sockets+":/sockets", "--volume", program+":/relay:ro", "--entrypoint", "/relay", image, "/sockets"), gates
}

func listening(t *testing.T, relay string) (addresses []string) {
	t.Helper()
	for _, line := range strings.Split(dockerOK(t, "exec", relay, "cat", "/proc/net/tcp", "/proc/net/tcp6"), "\n") {
		if at := strings.Fields(line); len(at) > 3 && at[3] == "0A" {
			addresses = append(addresses, at[1])
		}
	}
	slices.Sort(addresses)
	return addresses
}

func healthOf(t *testing.T, relay string) (status int, body string) {
	t.Helper()
	out, err := docker(t, "exec", relay, "bash", "-c", `exec 3<> /dev/tcp/127.0.0.1/8080 && printf 'GET /healthz HTTP/1.0\r\n\r\n' >&3 && cat <&3`)
	if err != nil {
		return 0, out
	}
	said, err := http.ReadResponse(bufio.NewReader(strings.NewReader(out)), nil)
	if err != nil {
		return 0, out
	}
	defer said.Body.Close()
	text, _ := io.ReadAll(said.Body)
	return said.StatusCode, strings.TrimSpace(string(text))
}

func (w *world) phase(relay string, status int, phase string) {
	w.t.Helper()
	w.await(fmt.Sprintf("the worker answers %d and %s", status, phase), func() bool {
		got, said := healthOf(w.t, relay)
		return got == status && said == `{"phase":"`+phase+`"}`
	})
}

func gitHost(t *testing.T, repositories string) *httptest.Server {
	t.Helper()
	at, err := fixtureCommand(t, "git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + repositories, "GIT_HTTP_EXPORT_ALL=1"}}
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, word, _ := r.BasicAuth(); word != gitToken {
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

func TestAMachineWithNobodyPresentBecomesAWorkerDoesAStoryAndLeaves(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	image := w.workerImage()

	files := map[string]string{"claude": agentProgram("claude", "CODER_KEY", coderKey, "READER_KEY"),
		"grok.tar.gz": packed(t, "grok-7.1/bin/grok", agentProgram("grok", "READER_KEY", readerKey, "CODER_KEY")), "quill": quill}
	tools := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, files[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	t.Cleanup(tools.Close)
	gits := gitHost(t, w.remotes)
	tool := func(name, file, more string) string {
		return fmt.Sprintf("[tools.%s]\nurl = \"%s/%s\"\nsha256 = \"%x\"\n%s\n", name, tools.URL, file, sha256.Sum256([]byte(files[file])), more)
	}
	flow := func(name, second string) string {
		return fmt.Sprintf("name = %q\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\n%s\npass = \"last\"\n[steps.last]\nend = true\n", name, second)
	}

	m := w.machine("laptop", w.newer)
	child, bare := filepath.Join(m.home, "child"), filepath.Join(w.remotes, "child.git")
	writeFile(t, filepath.Join(child, "README"), "a child\n")
	git(t, child, "init", "-q", "-b", "main")
	git(t, child, "add", "--all")
	git(t, child, "commit", "-q", "-m", "Start")
	git(t, child, "clone", "-q", "--bare", child, bare)
	git(t, child, "remote", "add", "origin", bare)
	git(t, bare, "config", "http.receivepack", "true")
	m.makeFactory("trial", map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nurl = \"" + gits.URL + "/child.git\"\n[people]\nann = [\"owner\"]\n",
		"agents.toml": "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"one\"\nlimit = \"2h\"\nsign_in = [\"CODER_KEY\"]\n" +
			"[agents.reader]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"two\"\nlimit = \"2h\"\nsign_in = [\"READER_KEY\"]\n",
		"tools.toml":           tool("claude", "claude", "version = \"7.1\"") + tool("grok", "grok.tar.gz", "version = \"7.1\"\nbin = [\"grok-7.1/bin/grok\"]") + tool("quill", "quill", "version = \"3.2\"\ncheck = [\"version\"]"),
		"workflows/small.toml": flow("small", "command = \"work\"\ngates = [\"seen\"]"),
		"workflows/held.toml":  flow("held", "command = \"hold\""),
		"workflows/rules.toml": "[gates.seen]\nreview = \"do\"\nagents = [\"reader\"]\n[[workflows.rule]]\nworkflow = \"held\"\ncategory = \"held\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		"scripts/work":         "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\nquill > written\ngit add written\ngit commit --quiet -m written\n",
		"scripts/hold":         "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\nwhile test ! -e /tmp/open; do sleep 0.1; done\n",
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

	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tools.Certificate().Raw})
	addresses := []string{gits.URL, tools.URL}
	for _, s := range w.services {
		addresses = append(addresses, s.URL)
	}
	relay, gates := w.reachable(image, addresses...)
	network, server, hub := "container:"+relay, gates[w.services[0].URL], gates[w.services[1].URL]
	beginSignedOut := func(more ...string) (id string) {
		t.Helper()
		server.close()
		args := append(more, "--network", network, "--env", "SSL_CERT_FILE=/ca.pem", "--env", "GIT_SSL_CAINFO=/ca.pem",
			"--env", "SATELLE_SERVER="+w.server, "--env", "SATELLE_FACTORY_URL="+gits.URL+"/trial.git",
			"--env", "SATELLE_AGENT_SIGNIN_KEY", "--env", "SATELLE_GIT_TOKEN", "--env", "CODER_KEY", "--env", "READER_KEY", image)
		id = dockerRun(t, []string{"SATELLE_AGENT_SIGNIN_KEY=" + workKey, "SATELLE_GIT_TOKEN=" + gitToken, "CODER_KEY=" + coderKey, "READER_KEY=" + readerKey}, args...)
		write := dockerCommand("exec", "--interactive", "--user", "0", id, "sh", "-c", "cat > /ca.pem")
		write.Stdin = bytes.NewReader(ca)
		if out, err := write.CombinedOutput(); err != nil {
			t.Fatalf("the certificate cannot be written: %v\n%s", err, out)
		}
		return id
	}
	client := w.client()
	raises := func(title, category string) string {
		t.Helper()
		return client.raises(map[string]any{"key": title, "title": title, "category": category, "repository": "child", "text": "a text"})
	}

	if held := strings.Fields(dockerOK(t, "exec", relay, "find", "/home/satelle", "-type", "f")); !slices.Equal(slices.Sorted(slices.Values(held)),
		[]string{"/home/satelle/.bash_logout", "/home/satelle/.bashrc", "/home/satelle/.local/bin/satelle", "/home/satelle/.profile"}) {
		t.Errorf("the home of the image holds %q", held)
	}
	lacks := func(container string, programs ...string) {
		t.Helper()
		for _, program := range programs {
			if out, err := docker(t, "exec", container, "bash", "-c", `! type -P "$0"`, program); err != nil {
				t.Errorf("the container finds %s: %v\n%s", program, err, out)
			}
		}
	}
	lacks(relay, "claude", "grok", "quill", "docker")

	unused := listening(t, relay)
	first := beginSignedOut()
	server.open()
	lacks(first, "docker")
	dockerOK(t, "exec", first, "test", "!", "-e", "/var/run/docker.sock")
	if mounts := dockerOK(t, "inspect", "--format", "{{json .Mounts}}", first); mounts != "[]" && os.Getenv(testutil.CoverEnv) == "" {
		t.Errorf("the worker was given the volumes %s", mounts)
	}
	w.await("the page shows the machine, with nothing to do", func() bool { return w.machineWith("Works on nothing") != "" })
	small := raises("a small one", "small")
	w.await("the page shows the first story done", func() bool { return w.pageShows(small, "last") })

	held := raises("a held one", "held")
	var machine string
	w.await("the page shows the machine at the second step", func() bool {
		machine = w.machineWith("Works on a held one step :second")
		return machine != "" && w.pageShows(held, "second")
	})

	if now := listening(t, relay); !slices.Equal(now, unused) {
		t.Errorf("without a port for its health the worker listens: %v and before %v", now, unused)
	}
	lines := dockerOK(t, "exec", first, "ps", "-eo", "args")
	if !strings.Contains(lines, "satelle serve") {
		t.Errorf("satelle serve is not among\n%s", lines)
	}
	places := map[string]string{"a command line": lines, "docker logs": dockerOK(t, "logs", first), "satelle log": dockerOK(t, "exec", first, "satelle", "log", "--json"),
		"the page": w.open("/f/trial/"), "the stories": w.open("/f/trial/stories"), "the machines": w.open("/f/trial/machines"), "the agents": w.open("/f/trial/agents"),
		"the page of the machine": w.opened("status", machine), "the page of the coder": w.opened("agents", "agent-coder"), "the page of the reader": w.opened("agents", "agent-reader"),
		"the image": dockerOK(t, "image", "inspect", image), "the history of the image": dockerOK(t, "history", "--no-trunc", image)}
	for name, secret := range map[string]string{"the key for work": workKey, "the token for git": gitToken, "the key of the coder": coderKey, "the key of the reader": readerKey} {
		for where, text := range places {
			if text == "" || secret == "" || strings.Contains(text, secret) {
				t.Errorf("%s holds %s, or one of them is empty", where, name)
			}
		}
		var out string
		var code int
		w.await("the disk is searched for "+name+" while no file goes away", func() bool {
			var err error
			out, err = docker(t, "exec", first, "grep", "-rlF", "-e", secret, "/home/satelle", "/tmp")
			code = 0
			if left, ok := err.(*exec.ExitError); ok {
				code = left.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			return code != 2
		})
		if code != 1 {
			t.Errorf("%s is on the disk, or the disk cannot be searched: grep ended with %d\n%s", name, code, out)
		}
	}

	dockerOK(t, "stop", "-t", "-1", first)
	if code := dockerOK(t, "inspect", "--format", "{{.State.ExitCode}}", first); code != "0" {
		t.Errorf("the container did not end by itself, but with %s", code)
	}
	w.await("the page says that the machine has left", func() bool { return strings.Contains(w.opened("status", machine), "its serve does not run") })

	for _, g := range gates {
		g.close()
	}
	port := []string{"--env", "SATELLE_HEALTH_PORT=8080"}
	second := beginSignedOut(port...)
	w.phase(relay, http.StatusOK, "signing in")
	server.open()
	w.phase(relay, http.StatusOK, "cloning")
	gates[gits.URL].open()
	w.phase(relay, http.StatusOK, "joining")
	hub.open()
	w.phase(relay, http.StatusOK, "installing")
	gates[tools.URL].open()
	w.phase(relay, http.StatusOK, "working")
	w.await("the page shows another machine at the second step", func() bool {
		next := w.machineWith("Works on a held one step :second")
		return next != "" && next != machine
	})
	dockerOK(t, "exec", second, "touch", "/tmp/open")
	w.await("the page shows the held story done", func() bool { return w.pageShows(held, "last") })
	var log record
	if err := json.Unmarshal([]byte(dockerOK(t, "exec", second, "satelle", "log", "--json")), &log); err != nil {
		t.Fatal(err)
	}
	w.endedOnce(log, small, held)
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
	dockerOK(t, "kill", "--signal", "TERM", second)
	w.phase(relay, http.StatusOK, "stopping")
	server.open()
	hub.open()
	if code := dockerOK(t, "wait", second); code != "0" {
		t.Errorf("the container that was asked for its health ended with %s", code)
	}
	if now := listening(t, relay); !slices.Equal(now, unused) {
		t.Errorf("after the worker has stopped something listens: %v and before %v", now, unused)
	}

	third := beginSignedOut(port...)
	server.open()
	w.phase(relay, http.StatusOK, "working")
	listed := func() bool { return regexp.MustCompile(`(?m)^worker\s.*for work only`).MatchString(m.ok("key", "ls")) }
	if !listed() {
		t.Error("satelle key ls does not show the key for work")
	}
	m.ok("key", "revoke", "worker")
	if listed() {
		t.Error("satelle key ls still shows the key that was revoked")
	}
	w.phase(relay, http.StatusServiceUnavailable, "signed out")
	dockerOK(t, "stop", "-t", "-1", third)

	fourth := dockerRun(t, nil, append(port, "--env", "SATELLE_AGENT_SIGNIN_KEY=a-key-and-no-server", "--network", network, image)...)
	w.phase(relay, http.StatusServiceUnavailable, "ended")
	dockerOK(t, "stop", "-t", "-1", fourth)
	if code := dockerOK(t, "inspect", "--format", "{{.State.ExitCode}}", fourth); code != "1" {
		t.Errorf("the container whose worker ended by itself ended with %s", code)
	}
}
