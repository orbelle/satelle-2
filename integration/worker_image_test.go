package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	coderKey  = "the-key-of-the-coder-4711"
	readerKey = "the-key-of-the-reader-0815"
	gitToken  = "the-token-for-git-2718"
)

const agentStandIn = `#!/bin/sh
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

func agentProgram(program, own, right, other string) string {
	return strings.NewReplacer("PROGRAM", program, "OWN", own, "RIGHT", fmt.Sprintf("%x", sha256.Sum256([]byte(right))), "OTHER", other).Replace(agentStandIn)
}

const quill = "#!/bin/sh\ntest \"${1-}\" = version && echo quill 3.2 || echo written with a quill\n"

func dockerCommand(args ...string) *exec.Cmd {
	cmd := toolchainCommand("docker", args...)
	for _, name := range []string{"DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_CONFIG", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd
}

func detached(t *testing.T, named []string, args ...string) (id string, remove func()) {
	t.Helper()
	id, remove, err := pgtest.Run(t.Context(), append(dockerCommand().Env, named...), "satelle-worker-test-"+strings.ToLower(rand.Text()), args...)
	if err != nil {
		t.Fatal(err)
	}
	return id, remove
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

func workerImage(t *testing.T) (image string) {
	t.Helper()
	context := t.TempDir()
	build := toolchainCommand("go", "build", "-o", filepath.Join(context, "satelle-linux-amd64"), "./cmd/satelle")
	build.Env, build.Dir = toolchainEnv("CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"), repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	image = "satelle-worker-test:" + strings.ToLower(t.Name()+"-"+rand.Text())
	dockerOK(t, "build", "--quiet", "--platform", "linux/amd64", "--file", filepath.Join(repoRoot(t), "satelle-worker.Dockerfile"), "--tag", image, context)
	t.Cleanup(func() { docker(t, "rmi", "--force", image) })
	return image
}

type yard struct {
	*installed
	server  string
	browser *browsertest.Browser
	image   string
	relay   string
	ca      string
	from    string
	key     string
	bare    string
	trial   string
}

type container struct {
	*yard
	id string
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

func newYard(t *testing.T, grokSum string, changes ...func(files map[string]string)) (y *yard) {
	t.Helper()
	y = &yard{installed: install(t), image: workerImage(t)}
	y.server, y.browser = y.signInService()

	files := map[string]string{"claude": agentProgram("claude", "CODER_KEY", coderKey, "READER_KEY"),
		"grok.tar.gz": packed(t, "grok-7.1/bin/grok", agentProgram("grok", "READER_KEY", readerKey, "CODER_KEY")), "quill": quill}
	tools := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, files[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	t.Cleanup(tools.Close)
	y.ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(y.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tools.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := func(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(files[name]))) }
	if grokSum == "" {
		grokSum = sum("grok.tar.gz")
	}

	repositories := t.TempDir()
	at, err := fixtureCommand(t, "git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(at)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + repositories, "GIT_HTTP_EXPORT_ALL=1"}}
	gits := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, word, _ := r.BasicAuth(); word != gitToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(gits.Close)
	y.from, y.bare, y.trial = gits.URL+"/trial.git", filepath.Join(repositories, "child.git"), filepath.Join(repositories, "trial.git")

	child := filepath.Join(t.TempDir(), "child")
	writeFile(t, filepath.Join(child, "README"), "a child\n")
	git(t, child, "init", "-q", "-b", "main")
	git(t, child, "add", "--all")
	git(t, child, "commit", "-q", "-m", "Start")
	git(t, child, "clone", "-q", "--bare", child, y.bare)
	git(t, y.bare, "config", "http.receivepack", "true")

	flow := func(name, more string) string {
		return fmt.Sprintf("name = %q\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\n%s\npass = \"last\"\n[steps.last]\nend = true\n", name, more)
	}
	substrate := map[string]string{
		".gitignore":   "/runtime/\n",
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\n[repositories.child]\npath = \"../child\"\nbranch = \"main\"\nurl = \"" + gits.URL + "/child.git\"\n[people]\nann = [\"owner\"]\n",
		"agents.toml": "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"one\"\nlimit = \"60s\"\nsign_in = [\"CODER_KEY\"]\n" +
			"[agents.reader]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"two\"\nlimit = \"60s\"\nsign_in = [\"READER_KEY\"]\n",
		"tools.toml": fmt.Sprintf("[tools.claude]\nversion = \"7.1\"\nurl = %q\nsha256 = %q\n[tools.grok]\nversion = \"7.1\"\nurl = %q\nsha256 = %q\nbin = [\"grok-7.1/bin/grok\"]\n[tools.quill]\nversion = \"3.2\"\nurl = %q\nsha256 = %q\ncheck = [\"version\"]\n",
			tools.URL+"/claude", sum("claude"), tools.URL+"/grok.tar.gz", grokSum, tools.URL+"/quill", sum("quill")),
		"skills/do.md":         "Do it.\n",
		"workflows/small.toml": flow("small", "command = \"work\"\ngates = [\"seen\"]"),
		"workflows/held.toml":  flow("held", "command = \"hold\""),
		"workflows/read.toml":  "name = \"read\"\nstart = \"first\"\n[steps.first]\nagent = \"reader\"\nskill = \"do\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.seen]\nreview = \"do\"\nagents = [\"reader\"]\n[[workflows.rule]]\nworkflow = \"held\"\ncategory = \"held\"\n[[workflows.rule]]\nworkflow = \"read\"\ncategory = \"read\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
		"scripts/work":         "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\nquill > written\ngit add written\ngit commit --quiet -m written\n",
		"scripts/hold":         "#!/bin/sh\nset -e\ntest -e \"made-$SATELLE_ITEM\"\nwhile test ! -e /tmp/open; do sleep 0.1; done\n",
	}
	for _, change := range changes {
		change(substrate)
	}
	for name, text := range substrate {
		path := filepath.Join(y.factory, ".satelle", name)
		writeFile(t, path, text)
		if strings.HasPrefix(name, "scripts/") {
			if err := os.Chmod(path, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	git(t, y.factory, "init", "-q", "-b", "main")
	git(t, y.factory, "add", "--all")
	git(t, y.factory, "commit", "-q", "-m", "Start")
	git(t, filepath.Dir(y.factory), "clone", "-q", child, filepath.Join(filepath.Dir(y.factory), "child"))
	y.ok("apply")
	git(t, y.factory, "clone", "-q", "--bare", y.factory, y.trial)
	y.login(y.server, y.browser)
	y.ok("join")

	given := filepath.Join(t.TempDir(), "key")
	cmd := y.command("satelle", "VAULT="+given)("key", "new", "worker", "--work", "--factory", "trial", "--to", `umask 077; cat > "$VAULT"`)
	p, _ := y.confirmed(y.server, y.browser, cmd)
	if err := p.wait(); err != nil {
		t.Fatalf("%v\n%s", err, p.log.String())
	}
	y.key = strings.TrimSpace(string(readBytes(t, given)))

	var signedIn struct{ Hub string }
	if err := json.Unmarshal(readBytes(t, filepath.Join(y.home, ".config", "satelle", "sign-ins", url.PathEscape(y.server)+".json")), &signedIn); err != nil {
		t.Fatal(err)
	}
	y.connect(y.server, signedIn.Hub, gits.URL, tools.URL)
	return y
}

func (y *yard) connect(addresses ...string) {
	t := y.t
	t.Helper()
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
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				from, err := l.Accept()
				if err != nil {
					return
				}
				go pass(from, to.Host)
			}
		}()
	}
	program := filepath.Join(t.TempDir(), "relay")
	build := toolchainCommand("go", "build", "-o", program, "./integration/testdata/relay")
	build.Env, build.Dir = toolchainEnv("CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"), repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	id, remove := detached(t, nil, "--user", "0", "--network", "none", "--volume", sockets+":/sockets", "--volume", program+":/relay:ro", "--entrypoint", "/relay", y.image, "/sockets")
	y.relay = id
	t.Cleanup(remove)
}

func (y *yard) begin(named ...string) *container {
	t := y.t
	t.Helper()
	env := append([]string{"SATELLE_SERVER=" + y.server, "SATELLE_FACTORY_URL=" + y.from, "SATELLE_AGENT_SIGNIN_KEY=" + y.key, "SATELLE_GIT_TOKEN=" + gitToken,
		"CODER_KEY=" + coderKey, "READER_KEY=" + readerKey}, named...)
	id, remove := detached(t, env, "--network", "container:"+y.relay, "--volume", y.ca+":/ca.pem:ro", "--env", "SSL_CERT_FILE=/ca.pem", "--env", "GIT_SSL_CAINFO=/ca.pem",
		"--env", "SATELLE_SERVER", "--env", "SATELLE_FACTORY_URL", "--env", "SATELLE_AGENT_SIGNIN_KEY", "--env", "SATELLE_GIT_TOKEN", "--env", "CODER_KEY", "--env", "READER_KEY", y.image)
	c := &container{y, id}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the container says:\n%s", c.logs())
		}
		remove()
	})
	return c
}

func (c *container) logs() string {
	out, _ := docker(c.t, "logs", c.id)
	return out
}

func (c *container) status() string {
	c.t.Helper()
	out, _ := docker(c.t, "exec", c.id, "satelle", "status")
	return out
}

func (c *container) open() {
	c.t.Helper()
	dockerOK(c.t, "exec", c.id, "touch", "/tmp/open")
}

func (y *yard) raise(category string) (id string) {
	y.t.Helper()
	title := fmt.Sprintf("a %s one, %s", category, rand.Text())
	at, typed := cloud.PageOf("trial")+"new", url.Values{"title": {title}, "category": {category}, "repository": {"child"}, "text": {"a text"}}
	var form *browsertest.Page
	y.comes("the page takes a story", func() bool {
		form = y.browser.Open(y.server + at)
		return strings.Contains(form.Body, `value="child"`)
	})
	preview := y.browser.Submit(form, at, typed)
	typed.Set("do", "send")
	if sent := y.browser.Submit(preview, at, typed); sent.Status != http.StatusSeeOther {
		y.t.Fatalf("the page answers %d:\n%s", sent.Status, sent.Body)
	}
	y.comes("the story is raised", func() bool {
		for _, e := range y.readBack(y.browser, y.server) {
			if e.Operation == engine.OpCreated && strings.Contains(e.Evidence, title) {
				id = e.Subject
			}
		}
		return id != ""
	})
	return id
}

func (y *yard) comes(what string, done func() bool) {
	y.t.Helper()
	testutil.Until(y.t, 200*time.Millisecond, what, done, y.page)
}

func (y *yard) page() string {
	y.t.Helper()
	return shown(y.browser.Open(y.server + cloud.PageOf("trial")).Body)
}

func (y *yard) opened(key string) string {
	y.t.Helper()
	body := y.browser.Open(y.server + cloud.PageOf("trial") + "?open=" + key).Body
	_, row, _ := strings.Cut(body, `<tr class="row" id="`+key+`"`)
	head, detail, found := strings.Cut(row, `<tr class="detail">`)
	if !found || strings.Contains(head, `<tr class="row"`) {
		return ""
	}
	detail, _, _ = strings.Cut(detail, "</tr>")
	return shown(detail)
}

func (y *yard) machine(who string) string {
	y.t.Helper()
	return y.opened("machine-" + strings.TrimPrefix(who, "host "))
}

func shown(body string) string {
	return strings.Join(strings.Fields(html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(body, " "))), " ")
}

func (y *yard) of(id, operation string) (found []ledger.Event) {
	y.t.Helper()
	for _, e := range y.readBack(y.browser, y.server) {
		if e.Subject == id && e.Operation == operation {
			found = append(found, e)
		}
	}
	return found
}

func (y *yard) ended(id string) bool {
	y.t.Helper()
	_, state, err := engine.Fold(y.readBack(y.browser, y.server))
	if err != nil {
		y.t.Fatal(err)
	}
	it := state.Items[id]
	return it != nil && it.Ended && it.Step == "last"
}

func (y *yard) pushed(files ...string) bool {
	y.t.Helper()
	for line := range strings.Lines(git(y.t, y.bare, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)")) {
		commit, ok := strings.CutPrefix(strings.TrimSpace(line), "commit ")
		if !ok {
			continue
		}
		held := strings.Fields(git(y.t, y.bare, "ls-tree", "--name-only", commit))
		if !slices.ContainsFunc(files, func(name string) bool { return !slices.Contains(held, name) }) {
			return true
		}
	}
	return false
}

func (y *yard) worker(id, step string) (who string) {
	y.t.Helper()
	for _, e := range y.of(id, engine.OpStarted) {
		var a engine.Action
		if err := json.Unmarshal([]byte(e.Evidence), &a); err != nil {
			y.t.Fatal(err)
		}
		if e.Station == step {
			who = a.Worker
		}
	}
	return who
}

func TestAC1TheImageHoldsNoAgentToolFactoryOrSecret(t *testing.T) {
	t.Parallel()
	image := workerImage(t)
	inside := func(script string) string {
		return dockerOK(t, "run", "--rm", "--network", "none", "--entrypoint", "sh", image, "-c", script)
	}
	if out := inside(`satelle version && git --version && ps --version && tini --version && xz --version && id -u`); !strings.HasPrefix(out, "satelle ") || !strings.HasSuffix(out, "\n10001") {
		t.Errorf("AC1: the image says\n%s", out)
	}
	if out := inside(`for name in claude grok agy gh go node npm python3 docker curl wget; do ! command -v $name; done; find / -xdev \( -name .satelle -o -name .git -o -name satelle.toml -o -name agents.toml -o -name "*.ts" \) 2> /dev/null; find /home /tmp -type f ! -name ".bash*" ! -name .profile`); out != "/home/satelle/.local/bin/satelle" {
		t.Errorf("AC1: the image also holds\n%s", out)
	}
	var said []struct {
		Config struct {
			Env     []string
			Volumes map[string]any
		}
	}
	if err := json.Unmarshal([]byte(dockerOK(t, "image", "inspect", image)), &said); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range said[0].Config.Env {
		name, _, _ := strings.Cut(e, "=")
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"HOME", "PATH", "SATELLE_FACTORY"}) || len(said[0].Config.Volumes) != 0 {
		t.Errorf("AC1: the image names %v and the volumes %v", names, said[0].Config.Volumes)
	}
}

func TestAC2AC8AContainerJoinsAndDrivesAStoryWithNobodyPresent(t *testing.T) {
	t.Parallel()
	y := newYard(t, "")
	c := y.begin()
	id := y.raise("small")
	y.comes("the story ends", func() bool { return y.ended(id) })
	if who := y.worker(id, "first"); who == "" || who != y.worker(id, "second") {
		t.Errorf("AC2: the steps were done by %q and %q", who, y.worker(id, "second"))
	}
	var gates []string
	for _, e := range y.of(id, engine.OpFinished) {
		if strings.Contains(e.Evidence, `"seen"`) && strings.Contains(e.Evidence, "grok did it") {
			gates = append(gates, e.Station)
		}
	}
	if len(gates) != 1 {
		t.Errorf("AC8: the gate was asked %d times", len(gates))
	}
	if !y.pushed("made-"+id, "written") {
		t.Error("AC8: the work of the agent and of the script did not reach the remote")
	}
	if machine := y.machine(y.worker(id, "first")); !strings.Contains(machine, "Works on") || strings.Contains(machine, "has not got") {
		t.Errorf("AC4: the page says of the machine %s", machine)
	}
	if coder := y.opened("agent-coder"); !strings.Contains(coder, "works, checked") {
		t.Errorf("AC4: the page says of the agent %s", coder)
	}
	if status := c.status(); strings.Contains(status, "lack") || strings.Contains(status, "not working") {
		t.Errorf("AC4: status says\n%s", status)
	}
}

func TestAC4AC8AMissingAgentIsNamedOnThePageAndInStatus(t *testing.T) {
	t.Parallel()
	wrong := strings.Repeat("ab", 32)
	y := newYard(t, wrong)
	c := y.begin()
	read, held := y.raise("read"), y.raise("held")
	c.comes("the container works", func() bool { return y.worker(held, "second") != "" })
	c.open()
	y.comes("the work of the other agent ends", func() bool { return y.ended(held) })
	why := regexp.MustCompile(`grok is not installed on this machine: the sha256 of https://\S+/grok.tar.gz is [0-9a-f]{64}, and tools.toml says ` + wrong)
	y.comes("the page names the agent and the cause", func() bool {
		return regexp.MustCompile(`fails: ` + why.String() + `, checked `).MatchString(y.opened("agent-reader"))
	})
	if status := c.status(); !regexp.MustCompile(`agents not working.*\n +reader +failing +` + why.String()).MatchString(status) {
		t.Errorf("AC4: status says\n%s", status)
	}
	if who := y.worker(read, "first"); who != "" {
		t.Errorf("AC4: %s took the work of an agent that it has not got", who)
	}
}

func TestAC4AC8AWrongKeyIsNamed(t *testing.T) {
	t.Parallel()
	y := newYard(t, "")
	random := make([]byte, 32)
	rand.Read(random)
	stranger := y.begin("SATELLE_AGENT_SIGNIN_KEY=" + base64.StdEncoding.EncodeToString(random))
	y.comes("the log names the step and the cause", func() bool { return strings.Contains(stranger.logs(), "start: sign in failed, and is tried again in ") })
	y.comes("status names the step and the cause", func() bool {
		return regexp.MustCompile(`this machine still starts: sign in\nthat failed, and is tried again: \S+`).MatchString(stranger.status())
	})
	if running := dockerOK(t, "inspect", "--format", "{{.State.Running}}", stranger.id); running != "true" {
		t.Error("AC4: the container with a wrong key for work cannot be reached")
	}
	c := y.begin("CODER_KEY=a-wrong-key-of-the-coder")
	id := y.raise("small")
	y.comes("the page names the agent and what it said", func() bool {
		return regexp.MustCompile(`fails: .*Invalid API key.*, checked `).MatchString(y.opened("agent-coder"))
	})
	y.comes("status names the agent, and why the story waits", func() bool {
		status := c.status()
		return regexp.MustCompile(`agents not working.*\n +coder +failing +.*Invalid API key`).MatchString(status) && strings.Contains(status, "it has not got agent coder: ")
	})
	if who := y.worker(id, "first"); who != "" {
		t.Errorf("AC4: %s took the work of an agent that cannot sign in", who)
	}
}

func TestAC5NoSecretIsInTheImageALogTheLedgerOrACommandLine(t *testing.T) {
	t.Parallel()
	y := newYard(t, "")
	c := y.begin()
	id := y.raise("held")
	y.comes("the story is held", func() bool { return y.worker(id, "second") != "" })
	lines := dockerOK(t, "exec", c.id, "ps", "-eo", "args")
	if !strings.Contains(lines, "satelle serve") {
		t.Errorf("AC5: serve is not among\n%s", lines)
	}
	c.open()
	y.comes("the story ends", func() bool { return y.ended(id) })
	events, err := json.Marshal(y.readBack(y.browser, y.server))
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"a command line": lines, "the log": c.logs(), "the ledger": string(events), "the page": y.page() + y.machine(y.worker(id, "first")) + y.opened("agent-coder") + y.opened("agent-reader"),
		"the image": dockerOK(t, "image", "inspect", y.image) + dockerOK(t, "history", "--no-trunc", y.image)} {
		for name, secret := range map[string]string{"the key for work": y.key, "the token for git": gitToken, "the key of the coder": coderKey, "the key of the reader": readerKey} {
			if strings.Contains(text, secret) {
				t.Errorf("AC5: %s holds %s", where, name)
			}
		}
	}
	for _, secret := range []string{y.key, gitToken, coderKey, readerKey} {
		if out, err := docker(t, "exec", c.id, "grep", "-rlF", "-e", secret, "/home/satelle", "/tmp"); err == nil {
			t.Errorf("AC5: a secret is on the disk in\n%s", out)
		}
	}
}

func TestAC6AStoppedContainerHandsItsWorkBackAndLeaves(t *testing.T) {
	t.Parallel()
	y := newYard(t, "")
	first := y.begin()
	id := y.raise("held")
	y.comes("the story is held", func() bool { return y.worker(id, "second") != "" })
	who := y.worker(id, "second")
	dockerOK(t, "stop", "-t", "30", first.id)
	if code := dockerOK(t, "inspect", "--format", "{{.State.ExitCode}}", first.id); code != "0" {
		t.Errorf("AC6: it did not end by itself, but with %s", code)
	}
	if lapsed := y.of(id, engine.OpLapsed); len(lapsed) != 1 {
		t.Errorf("AC6: the step was handed back %d times", len(lapsed))
	}
	if machine := y.machine(who); !strings.Contains(machine, "its serve does not run") {
		t.Errorf("AC6: the page says of the machine %s", machine)
	}
	second := y.begin()
	y.comes("the next takes the step", func() bool { now := y.worker(id, "second"); return now != who })
	second.open()
	y.comes("the story ends", func() bool { return y.ended(id) })
	if n := len(y.of(id, engine.OpStarted)); n != 3 {
		t.Errorf("AC6: %d steps were started and not 3: what was done was done again", n)
	}
}

func TestAC6AC7TheWorkOfAKilledContainerEndsOnTheOther(t *testing.T) {
	t.Parallel()
	y := newYard(t, "", func(files map[string]string) {
		files["satelle.toml"] = strings.Replace(files["satelle.toml"], "items = 1\n", "items = 1\nwork_grace = \"0s\"\n", 1)
	})
	both := []*container{y.begin(), y.begin()}
	ids := []string{y.raise("held"), y.raise("held")}
	var who [2]string
	y.comes("each works on a story", func() bool {
		who = [2]string{y.worker(ids[0], "second"), y.worker(ids[1], "second")}
		return who[0] != "" && who[1] != ""
	})
	if who[0] == who[1] {
		t.Fatalf("AC7: %s works on both", who[0])
	}
	for _, c := range both {
		if mounts := dockerOK(t, "inspect", "--format", "{{range .Mounts}}{{.Destination}} {{end}}", c.id); mounts != "/ca.pem" {
			t.Errorf("AC7: the container has the disks %s", mounts)
		}
	}
	killed, left := both[0], both[1]
	dockerOK(t, "kill", killed.id)
	left.open()
	y.comes("both stories end", func() bool { return y.ended(ids[0]) && y.ended(ids[1]) })
	if one, two := y.worker(ids[0], "second"), y.worker(ids[1], "second"); one != two {
		t.Errorf("AC6: the steps ended on %s and %s", one, two)
	}
	for _, id := range ids {
		if !y.pushed("made-" + id) {
			t.Errorf("AC6: the work of %s did not reach the remote", id)
		}
	}
}

func TestAC5TheGitTokenGoesOnlyToTheHostOfTheFactoryOverHttps(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "satelle-worker.Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	set := regexp.MustCompile(`git config --system (credential\.helper '.*')`).FindStringSubmatch(string(raw))
	if set == nil {
		t.Fatal("AC5: the image sets no credential helper")
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	if out, err := fixtureCommand(t, "sh", "-c", `git config --file "$0" `+set[1], config).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range []struct {
		factory, protocol, host string
		given                   bool
	}{
		{"https://git.example.com/team/factory.git", "https", "git.example.com", true},
		{"https://git.example.com:8443/factory.git", "https", "git.example.com:8443", true},
		{"https://git.example.com/team/factory.git", "http", "git.example.com", false},
		{"https://git.example.com/team/factory.git", "https", "git.example.com:8443", false},
		{"https://git.example.com/team/factory.git", "https", "git.example", false},
		{"https://git.example.com/team/factory.git", "https", "other.example.com", false},
		{"https://git.example.com/team/factory.git", "https", "*", false},
		{"http://git.example.com/team/factory.git", "http", "git.example.com", false},
	} {
		ask := fixtureCommand(t, "git", "credential", "fill")
		ask.Dir = t.TempDir()
		ask.Env = append(ask.Env, "GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
			"SATELLE_FACTORY_URL="+c.factory, "SATELLE_GIT_TOKEN=the-token")
		ask.Stdin = strings.NewReader("protocol=" + c.protocol + "\nhost=" + c.host + "\n\n")
		out, err := ask.CombinedOutput()
		if given := strings.Contains(string(out), "password=the-token\n"); given != c.given || given != (err == nil) {
			t.Errorf("AC5: for the factory %s, %s://%s is given the token: %t (%v)\n%s", c.factory, c.protocol, c.host, given, err, out)
		}
	}
}

func TestARunThatIsToBeKilled(t *testing.T) {
	if !testutil.ToBeKilled() {
		return
	}
	id, _ := detached(t, nil, pgtest.Image, "sleep", "300")
	testutil.Started(t, id)
}

func TestAC5AContainerOfAKilledRunIsRemoved(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGKILL, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			run := toolchainCommand(os.Args[0], "-test.run=^TestARunThatIsToBeKilled$", "-test.count=1", "-test.timeout=10m")
			run.Env = append(dockerCommand().Env, "TMPDIR="+t.TempDir())
			id := testutil.Killed(t, run, sig)
			t.Cleanup(func() { docker(t, "rm", "--force", "--volumes", id) })
			there := func() string { return dockerOK(t, "ps", "--all", "--quiet", "--no-trunc", "--filter", "id="+id) }
			testutil.Until(t, 200*time.Millisecond, "AC5: the container "+id+" is removed with its run", func() bool { return there() == "" }, nil)
		})
	}
}
