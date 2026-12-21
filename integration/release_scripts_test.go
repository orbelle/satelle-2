package integration

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const trainDist = `package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	version := flag.Bool("version", false, "")
	assets := flag.Bool("assets", false, "")
	rel := flag.Bool("release", false, "")
	flag.String("main", "", "")
	flag.String("out", "", "")
	flag.Parse()
	log, err := os.OpenFile(os.Getenv("RELEASE_TEST_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer log.Close()
	switch {
	case *version:
		fmt.Fprintln(log, "dist -version")
		v := os.Getenv("FAKE_DIST_VERSION")
		if v == "" {
			v = "2.2.7"
		}
		fmt.Println(v)
	case *assets:
		fmt.Fprintln(log, "dist -assets")
		fmt.Println("satelle-linux-amd64\nsatelle-darwin-arm64\ninstall.sh\nSHA256SUMS")
	case *rel:
		fmt.Fprintln(log, "dist -release")
		os.Exit(3)
	default:
		os.Exit(2)
	}
}
`

const costGatePasses = `#!/bin/sh
printf 'cost-gate %s\n' "$(cd "$(dirname "$0")/.." && pwd)" >>"$RELEASE_TEST_LOG"
echo "cost-gate: the cost tests passed under cpu.max 6250 100000 (6.25% of one core)"
`

const costGateFails = `#!/bin/sh
printf 'cost-gate %s\n' "$(cd "$(dirname "$0")/.." && pwd)" >>"$RELEASE_TEST_LOG"
echo "--- FAIL: TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget"
echo "cost-gate: the cost tests failed under cpu.max 6250 100000 (6.25% of one core) in: server"
exit 1
`

const trainWrap = `#!/bin/sh
printf '%s %s\n' "$(basename "$0")" "$*" >>"$RELEASE_TEST_LOG"
exec REAL "$@"
`

const trainGh = `#!/bin/sh
printf 'gh %s\n' "$*" >>"$RELEASE_TEST_LOG"
case $* in
"release view "*" --json assets --jq .assets[].name")
	[ -n "${STUB_GH_ASSETS:-}" ] || { echo "release not found" >&2; exit 1; }
	printf '%s\n' $STUB_GH_ASSETS
	;;
*)
	echo "the stub gh does not answer $*" >&2
	exit 1
	;;
esac
`

type ociRegistry struct {
	mu        sync.Mutex
	blobs     map[string][]byte
	uploads   map[string][]byte
	manifests map[string][]byte
	types     map[string]string
	tags      map[string]string
	next      int
}

var registryPath = regexp.MustCompile(`^/v2/(.+)/(blobs/uploads/?(.*)|blobs/(sha256:[0-9a-f]{64})|manifests/([^/]+))$`)

func newOCIRegistry() *ociRegistry {
	return &ociRegistry{blobs: map[string][]byte{}, uploads: map[string][]byte{}, manifests: map[string][]byte{}, types: map[string]string{}, tags: map[string]string{}}
}

func digestOf(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (g *ociRegistry) tag(name, tag string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tags[name+":"+tag]
}

func (g *ociRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	if r.URL.Path == "/v2/" || r.URL.Path == "/v2" {
		w.WriteHeader(http.StatusOK)
		return
	}
	m := registryPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	name := m[1]
	body, _ := io.ReadAll(r.Body)
	switch {
	case strings.HasPrefix(m[2], "blobs/uploads"):
		id := m[3]
		switch r.Method {
		case http.MethodPost:
			g.next++
			id = strconv.Itoa(g.next)
			g.uploads[id] = body
		case http.MethodPatch:
			g.uploads[id] = append(g.uploads[id], body...)
		case http.MethodPut:
			data := append(g.uploads[id], body...)
			delete(g.uploads, id)
			want := r.URL.Query().Get("digest")
			if digestOf(data) != want {
				http.Error(w, "digest mismatch", http.StatusBadRequest)
				return
			}
			g.blobs[want] = data
			w.Header().Set("Location", "/v2/"+name+"/blobs/"+want)
			w.Header().Set("Docker-Content-Digest", want)
			w.WriteHeader(http.StatusCreated)
			return
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Location", "/v2/"+name+"/blobs/uploads/"+id)
		w.Header().Set("Docker-Upload-UUID", id)
		w.Header().Set("Range", fmt.Sprintf("0-%d", max(len(g.uploads[id])-1, 0)))
		w.WriteHeader(http.StatusAccepted)
	case m[4] != "":
		data, ok := g.blobs[m[4]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Docker-Content-Digest", m[4])
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	default:
		ref := m[5]
		if r.Method == http.MethodPut {
			d := digestOf(body)
			g.manifests[d] = body
			g.types[d] = r.Header.Get("Content-Type")
			if !strings.HasPrefix(ref, "sha256:") {
				g.tags[name+":"+ref] = d
			}
			w.Header().Set("Location", "/v2/"+name+"/manifests/"+d)
			w.Header().Set("Docker-Content-Digest", d)
			w.WriteHeader(http.StatusCreated)
			return
		}
		d := ref
		if !strings.HasPrefix(ref, "sha256:") {
			d = g.tags[name+":"+ref]
		}
		data, ok := g.manifests[d]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", g.types[d])
		w.Header().Set("Docker-Content-Digest", d)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	}
}

type stubService struct {
	mu     sync.Mutex
	code   int
	commit string
}

func (s *stubService) set(code int, commit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code, s.commit = code, commit
}

type trainHost struct {
	t        *testing.T
	root     string
	repo     string
	remote   string
	commit   string
	dir      string
	log      string
	stubs    string
	registry *ociRegistry
	regAddr  string
	server   *stubService
	site     *stubService
	urls     map[string]string
	images   []string
}

func newTrainHost(t *testing.T) *trainHost {
	t.Helper()
	root := t.TempDir()
	x := &trainHost{t: t, root: root, repo: filepath.Join(root, "repo"), remote: filepath.Join(root, "remote.git"), dir: filepath.Join(root, "build"), log: filepath.Join(root, "calls.log"), stubs: filepath.Join(root, "stubs"), registry: newOCIRegistry(), server: &stubService{code: 503}, site: &stubService{code: 503}, urls: map[string]string{}}
	for _, d := range []string{x.repo, x.stubs, filepath.Join(x.repo, "scripts", "release"), filepath.Join(x.repo, "cmd", "dist")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"lib.sh", "build.sh", "tag.sh", "verify.sh"} {
		raw := readBytes(t, filepath.Join(repoRoot(t), "scripts", "release", name))
		if err := os.WriteFile(filepath.Join(x.repo, "scripts", "release", name), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(x.repo, "go.mod"), "module fixture\n\ngo 1.22\n")
	writeFile(t, filepath.Join(x.repo, "scripts", "cost-gate.sh"), costGatePasses)
	writeFile(t, filepath.Join(x.repo, "cmd", "dist", "main.go"), trainDist)
	writeFile(t, filepath.Join(x.repo, "satelle-server.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY server.txt /server.txt\n")
	writeFile(t, filepath.Join(x.repo, "satelle-site.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY site.txt /site.txt\n")
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	writeFile(t, filepath.Join(x.repo, "server.txt"), "server "+hex.EncodeToString(nonce)+"\n")
	writeFile(t, filepath.Join(x.repo, "site.txt"), "site "+hex.EncodeToString(nonce)+"\n")
	for _, tool := range []string{"git", "docker"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Fatalf("%s is not installed: %v", tool, err)
		}
		writeExec(t, filepath.Join(x.stubs, tool), strings.Replace(trainWrap, "REAL", real, 1))
	}
	writeExec(t, filepath.Join(x.stubs, "gh"), trainGh)
	for _, tool := range []string{"flyctl", "fly"} {
		writeExec(t, filepath.Join(x.stubs, tool), "#!/bin/sh\nprintf '%s %s\\n' \"$(basename \"$0\")\" \"$*\" >>\"$RELEASE_TEST_LOG\"\nexit 1\n")
	}
	reg := httptest.NewServer(x.registry)
	t.Cleanup(reg.Close)
	x.regAddr = strings.TrimPrefix(reg.URL, "http://")
	for app, svc := range map[string]*stubService{"satelle-2-server": x.server, "satelle-2-site": x.site} {
		srv := httptest.NewServer(x.serve(app, svc))
		t.Cleanup(srv.Close)
		x.urls[app] = srv.URL
	}
	git(t, root, "init", "-q", "-b", "main", x.repo)
	git(t, root, "init", "-q", "--bare", x.remote)
	git(t, x.repo, "remote", "add", "origin", x.remote)
	x.commit = x.commitAll("fixture")
	t.Cleanup(func() {
		for _, ref := range x.images {
			_ = dockerCommand("image", "rm", "-f", ref).Run()
		}
	})
	return x
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (x *trainHost) serve(app string, svc *stubService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		x.note("healthz " + app)
		svc.mu.Lock()
		code, commit := svc.code, svc.commit
		svc.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"name": app, "commit": commit})
	})
}

func (x *trainHost) note(line string) {
	f, err := os.OpenFile(x.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

func (x *trainHost) commitAll(message string) string {
	x.t.Helper()
	git(x.t, x.repo, "add", "-A")
	git(x.t, x.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "-m", message)
	commit := strings.TrimSpace(git(x.t, x.repo, "rev-parse", "HEAD"))
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		x.images = append(x.images, app+":"+commit)
	}
	return commit
}

type releaseRun struct {
	code           int
	stdout, stderr string
}

func (x *trainHost) run(command string, env ...string) releaseRun {
	x.t.Helper()
	return x.runCommit(command, x.commit, env...)
}

func (x *trainHost) runCommit(command, commit string, env ...string) releaseRun {
	x.t.Helper()
	cmd := exec.Command("sh", filepath.Join(x.repo, "scripts", "release", command+".sh"), commit)
	cmd.Dir = x.repo
	cmd.Env = append(toolchainEnv(dockerNamed()...),
		"PATH="+x.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"RELEASE_DIR="+x.dir,
		"RELEASE_MAIN=refs/heads/main",
		"RELEASE_SERVER_URL="+x.urls["satelle-2-server"],
		"RELEASE_SITE_URL="+x.urls["satelle-2-site"],
		"RELEASE_VERIFY_ATTEMPTS=1",
		"RELEASE_VERIFY_INTERVAL=0",
		"RELEASE_TEST_LOG="+x.log,
		"GH_REPO=orbelle/satelle-2-fixture",
	)
	cmd.Env = append(cmd.Env, env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		x.t.Fatalf("%s.sh: %v", command, err)
	}
	return releaseRun{code: code, stdout: out.String(), stderr: errb.String()}
}

var (
	trainCall = regexp.MustCompile(`^(dist -\w+|docker (build|push)|gh release|healthz \S+|flyctl|fly )`)
	gitPush   = regexp.MustCompile(`^git (-C \S+ )?push\b`)
)

func (x *trainHost) calls() []string {
	raw, err := os.ReadFile(x.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		x.t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if gitPush.MatchString(line) {
			lines = append(lines, "git push")
		} else if m := trainCall.FindString(line); m != "" {
			lines = append(lines, strings.TrimSpace(m))
		}
	}
	return lines
}

func (x *trainHost) costGates() []string {
	x.t.Helper()
	raw, err := os.ReadFile(x.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		x.t.Fatal(err)
	}
	var dirs []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if dir, ok := strings.CutPrefix(line, "cost-gate "); ok {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func (x *trainHost) resetCalls() {
	_ = os.Remove(x.log)
}

func (x *trainHost) remoteTag(tag string) string {
	out, err := fixtureCommand(x.t, "git", "-C", x.remote, "rev-parse", "-q", "--verify", "refs/tags/"+tag+"^{commit}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func requireOneLineFailure(t *testing.T, ac string, r releaseRun, wants ...string) {
	t.Helper()
	if r.code == 0 {
		t.Fatalf("%s: exit 0, want a failure; stdout %q", ac, r.stdout)
	}
	line := strings.TrimRight(r.stderr, "\n")
	if line == "" || strings.Contains(line, "\n") {
		t.Fatalf("%s: stderr is not one line: %q", ac, r.stderr)
	}
	for _, want := range wants {
		if !strings.Contains(line, want) {
			t.Errorf("%s: %q lacks %q", ac, line, want)
		}
	}
}

type releaseRecord struct {
	Commit  string   `json:"commit"`
	Version string   `json:"version"`
	CLI     []string `json:"cli"`
	Images  []struct {
		Kind    string `json:"kind"`
		App     string `json:"app"`
		URL     string `json:"url"`
		Archive string `json:"archive"`
		SHA256  string `json:"sha256"`
	} `json:"images"`
}

func (x *trainHost) record() releaseRecord {
	x.t.Helper()
	var r releaseRecord
	if err := json.Unmarshal(readBytes(x.t, filepath.Join(x.dir, "release.json")), &r); err != nil {
		x.t.Fatalf("the release record is not JSON: %v", err)
	}
	return r
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	sum := sha256.Sum256(readBytes(t, path))
	return hex.EncodeToString(sum[:])
}

func requireAbsent(t *testing.T, ac, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s: %s exists (%v)", ac, path, err)
	}
}

func TestSto_6eb5ac00AC1BuildBuildsTheServiceImagesOnceAndRecordsEachDigestAndNoCLI(t *testing.T) {
	x := newTrainHost(t)
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC1: build failed: %s %s", r.stdout, r.stderr)
	}
	if got := strings.Join(x.calls(), "\n"); got != "dist -version\ndist -assets\ndocker build\ndocker build" {
		t.Errorf("AC1: build ran\n%s\nwant the version, the asset names, then each image built once and pushed nowhere (sto_fbeba1e1 AC1)", got)
	}
	rec := x.record()
	if rec.Commit != x.commit || rec.Version != "v2.2.7" {
		t.Errorf("AC1: the record names commit %q and version %q", rec.Commit, rec.Version)
	}
	if strings.Join(rec.CLI, " ") != "satelle-linux-amd64 satelle-darwin-arm64 install.sh SHA256SUMS" {
		t.Errorf("AC1: the record names CLI assets %q", rec.CLI)
	}
	if len(rec.Images) != 2 {
		t.Fatalf("AC1: the record names %d images", len(rec.Images))
	}
	written := map[string]bool{"release.json": true, "cost-gate.log": true}
	for i, app := range []string{"satelle-2-server", "satelle-2-site"} {
		svc := rec.Images[i]
		if svc.Kind != []string{"server", "site"}[i] || svc.App != app || svc.URL != x.urls[app] {
			t.Errorf("AC1: the record's %s entry is %+v", app, svc)
		}
		if svc.Archive != app+"-"+x.commit+".oci.tar" || fileSHA256(t, filepath.Join(x.dir, svc.Archive)) != svc.SHA256 {
			t.Errorf("AC1: the record names the %s archive %q with sha256 %q", app, svc.Archive, svc.SHA256)
		}
		written[svc.Archive] = true
		out, err := dockerCommand("image", "inspect", "--format", "{{index .Config.Labels \"version\"}} {{index .Config.Labels \"commit\"}}", app+":"+x.commit).Output()
		if err != nil {
			t.Fatalf("AC1: docker image inspect %s: %v", app, err)
		}
		if got, want := strings.TrimSpace(string(out)), "2.2.7 "+x.commit; got != want {
			t.Errorf("AC1: the %s image is stamped %q, want %q", app, got, want)
		}
	}
	entries, err := os.ReadDir(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !written[e.Name()] {
			t.Errorf("AC1: the build wrote %s beside the release record and the image archives; it builds no CLI binary", e.Name())
		}
	}
	x.resetCalls()
	r := x.run("build")
	requireOneLineFailure(t, "AC1 a second build", r, "release build", "is built once")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC1: a refused second build ran %q", calls)
	}
}

func TestSto_6eb5ac00AC2TagPushesTheVersionTagAtTheCommit(t *testing.T) {
	x := newTrainHost(t)
	r := x.run("tag")
	requireOneLineFailure(t, "AC2 tag before build", r, "release tag", "reading the release record", "build.sh")
	if got := x.remoteTag("v2.2.7"); got != "" {
		t.Fatalf("AC2: a refused tag pushed v2.2.7 at %s", got)
	}
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC2: build failed: %s %s", r.stdout, r.stderr)
	}
	x.resetCalls()
	if r := x.run("tag"); r.code != 0 {
		t.Fatalf("AC2: tag failed: %s %s", r.stdout, r.stderr)
	}
	if got := x.remoteTag("v2.2.7"); got != x.commit {
		t.Errorf("AC2: the remote holds v2.2.7 at %q, want %s", got, x.commit)
	}
	if got := x.calls(); strings.Join(got, "\n") != "git push" {
		t.Errorf("AC2: tag ran %q, want one git push", got)
	}
	x.resetCalls()
	if r := x.run("tag"); r.code != 0 || !strings.Contains(r.stdout, "already on origin at "+x.commit) {
		t.Errorf("AC2: a second tag of the same commit: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if got := x.calls(); len(got) != 0 {
		t.Errorf("AC2: a second tag ran %q", got)
	}
}

func TestSto_6eb5ac00AC3VerifyChecksEachServiceAndTheCLIRelease(t *testing.T) {
	x := newTrainHost(t)
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC3: build failed: %s %s", r.stdout, r.stderr)
	}
	all := "STUB_GH_ASSETS=satelle-linux-amd64 satelle-darwin-arm64 install.sh SHA256SUMS"
	x.server.set(200, x.commit)
	x.site.set(200, x.commit)
	if r := x.run("verify", all); r.code != 0 {
		t.Fatalf("AC3: verify failed: %s %s", r.stdout, r.stderr)
	}
	if got := readBytes(t, filepath.Join(x.dir, "verified")); !strings.Contains(string(got), "commit="+x.commit) {
		t.Errorf("AC3: verify recorded %q", got)
	}
	_ = os.Remove(filepath.Join(x.dir, "verified"))
	for _, c := range []struct {
		name   string
		setup  func()
		env    string
		wants  []string
		absent string
	}{
		{"the server answers 503", func() { x.server.set(503, x.commit); x.site.set(200, x.commit) }, all, []string{"checking the service", "satelle-2-server", "answers 503, not 200"}, ""},
		{"the site names another commit", func() { x.server.set(200, x.commit); x.site.set(200, strings.Repeat("0", 40)) }, all, []string{"checking the service", "satelle-2-site", "naming commit " + strings.Repeat("0", 40) + ", not " + x.commit}, ""},
		{"the release is missing", func() { x.server.set(200, x.commit); x.site.set(200, x.commit) }, "STUB_GH_ASSETS=", []string{"checking the CLI release", "v2.2.7", "is missing"}, ""},
		{"the release lacks SHA256SUMS", func() {}, "STUB_GH_ASSETS=satelle-linux-amd64 satelle-darwin-arm64 install.sh", []string{"checking the CLI release", "v2.2.7", "lacks SHA256SUMS"}, ""},
		{"the release lacks a binary", func() {}, "STUB_GH_ASSETS=satelle-linux-amd64 install.sh SHA256SUMS", []string{"checking the CLI release", "lacks satelle-darwin-arm64"}, ""},
	} {
		c.setup()
		r := x.run("verify", c.env)
		requireOneLineFailure(t, "AC3 "+c.name, r, append([]string{"release verify"}, c.wants...)...)
		requireAbsent(t, "AC3 "+c.name, filepath.Join(x.dir, "verified"))
	}
	x.server.set(200, x.commit)
	path := filepath.Join(x.dir, "release.json")
	var raw map[string]any
	if err := json.Unmarshal(readBytes(t, path), &raw); err != nil {
		t.Fatal(err)
	}
	raw["images"].([]any)[1].(map[string]any)["url"] = "http://127.0.0.1:1"
	body, _ := json.Marshal(raw)
	writeFile(t, path, string(body))
	r := x.run("verify", all)
	requireOneLineFailure(t, "AC3 an unreachable service", r, "release verify", "checking the service", "satelle-2-site", "http://127.0.0.1:1/healthz is unreachable")
	requireAbsent(t, "AC3 an unreachable service", filepath.Join(x.dir, "verified"))
}

func TestSto_6eb5ac00AC5TheTrainOrderBuildTagVerifyAndEveryRefusal(t *testing.T) {
	x := newTrainHost(t)
	all := "STUB_GH_ASSETS=satelle-linux-amd64 satelle-darwin-arm64 install.sh SHA256SUMS"

	r := x.runCommit("build", strings.Repeat("ab", 20))
	requireOneLineFailure(t, "AC5 build of an unknown commit", r, "release build", "checking the commit", "is not a commit of")
	r = x.runCommit("build", "abc")
	requireOneLineFailure(t, "AC5 build of a short commit", r, "release build", "reading the commit", "is not a full 40-hex commit")
	git(t, x.repo, "checkout", "-q", "-b", "side")
	writeFile(t, filepath.Join(x.repo, "side.txt"), "side\n")
	side := x.commitAll("off main")
	git(t, x.repo, "checkout", "-q", "main")
	r = x.runCommit("build", side)
	requireOneLineFailure(t, "AC5 build of a commit off main", r, "release build", "checking the commit", "is not a commit of refs/heads/main")
	r = x.run("build", "FAKE_DIST_VERSION=2.2.7-dev")
	requireOneLineFailure(t, "AC5 build of a dev version", r, "release build", "reading the version", "2.2.7-dev")
	r = x.run("tag")
	requireOneLineFailure(t, "AC5 tag before build", r, "release tag", "reading the release record", "run scripts/release/build.sh")
	r = x.run("verify", all)
	requireOneLineFailure(t, "AC5 verify before build", r, "release verify", "reading the release record", "run scripts/release/build.sh")
	for _, call := range x.calls() {
		if strings.HasPrefix(call, "docker") || call == "git push" || strings.HasPrefix(call, "gh") || strings.HasPrefix(call, "healthz") {
			t.Errorf("AC5: a refused command ran %q", call)
		}
	}
	requireAbsent(t, "AC5 refusals", filepath.Join(x.dir, "release.json"))
	if len(x.registry.tags) != 0 {
		t.Errorf("AC5: a refused build pushed %v", x.registry.tags)
	}

	writeFile(t, filepath.Join(x.repo, "satelle-site.Dockerfile"), "FROM scratch\nCOPY missing.txt /missing.txt\n")
	broken := x.commitAll("a site image that does not build")
	r = x.runCommit("build", broken)
	requireOneLineFailure(t, "AC5 a site image that does not build", r, "release build", "building the site image", "satelle-2-site")
	requireAbsent(t, "AC5 a failed image build", filepath.Join(x.dir, "release.json"))
	r = x.runCommit("tag", broken)
	requireOneLineFailure(t, "AC5 tag of a failed build", r, "release tag", "reading the release record")

	git(t, x.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "revert", "--no-edit", "HEAD")
	x.commit = strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	x.images = append(x.images, "satelle-2-server:"+x.commit, "satelle-2-site:"+x.commit)
	git(t, x.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "tag", "v2.2.7", side)
	git(t, x.repo, "push", "-q", "origin", "refs/tags/v2.2.7")
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC5: build failed: %s %s", r.stdout, r.stderr)
	}
	r = x.run("tag")
	requireOneLineFailure(t, "AC5 a tag already on another commit", r, "release tag", "tagging v2.2.7", "already exists on origin at "+side)
	git(t, x.remote, "tag", "-d", "v2.2.7")
	git(t, x.repo, "tag", "-d", "v2.2.7")

	x.resetCalls()
	x.server.set(200, x.commit)
	x.site.set(200, x.commit)
	if err := os.Remove(filepath.Join(x.dir, "release.json")); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"build", "tag", "verify"} {
		if r := x.run(step, all); r.code != 0 {
			t.Fatalf("AC5: %s failed in train order: %s %s", step, r.stdout, r.stderr)
		}
	}
	want := []string{"dist -version", "dist -assets", "docker build", "docker build", "git push", "healthz satelle-2-server", "healthz satelle-2-site", "gh release"}
	if got := x.calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("AC5: the train ran\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	rec := x.record()
	if rec.Commit != x.commit || rec.Version != "v2.2.7" || len(rec.Images) != 2 || rec.Images[0].SHA256 == "" || rec.Images[1].SHA256 == "" {
		t.Errorf("AC5: the release record is %+v", rec)
	}
	if got := x.remoteTag("v2.2.7"); got != x.commit {
		t.Errorf("AC5: the remote holds v2.2.7 at %q, want %s", got, x.commit)
	}
	if got := readBytes(t, filepath.Join(x.dir, "verified")); !strings.Contains(string(got), "tag=v2.2.7") {
		t.Errorf("AC5: verify recorded %q", got)
	}
}

func TestSto_6eb5ac00AC4NoFileRunsFlyOrFlyctlOrReadsFlyAPIToken(t *testing.T) {
	for _, rel := range []string{"scripts/release/build.sh", "scripts/release/tag.sh", "scripts/release/verify.sh", "scripts/release/lib.sh", ".github/workflows/cli-release.yml", "cmd/dist/main.go", "satelle-server.Dockerfile", "Makefile"} {
		if !scannedForFly(rel) {
			t.Errorf("AC4: the scan skips %s", rel)
		}
	}
	t.Run("finds each breach", TestSto_e93d01dbAC2TheScanFindsEachFlyBreach)
	t.Run("finds none in the tree", TestSto_e93d01dbAC2NoFileRunsFlyPushesToFlysRegistryOrReadsTheFlyToken)
}

func TestSto_300b8267AC3AFailedCostGateStopsTheBuildAndNothingIsPublished(t *testing.T) {
	x := newTrainHost(t)
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC3: build failed: %s %s", r.stdout, r.stderr)
	}
	if gates := x.costGates(); len(gates) != 1 || gates[0] == x.repo || strings.HasPrefix(gates[0], x.repo+string(os.PathSeparator)) {
		t.Errorf("AC3: the build ran the cost gate in %q, want once in the commit's scratch worktree", gates)
	}
	if !strings.Contains(string(readBytes(t, filepath.Join(x.dir, "cost-gate.log"))), "cost-gate: the cost tests passed") {
		t.Error("AC3: the build keeps no record of the cost gate")
	}

	x.resetCalls()
	x.dir = filepath.Join(x.root, "failed")
	writeFile(t, filepath.Join(x.repo, "scripts", "cost-gate.sh"), costGateFails)
	over := x.commitAll("a commit over its cost budget")
	r := x.runCommit("build", over)
	requireOneLineFailure(t, "AC3 the cost gate fails", r, "release build", "running the cost gate", "satelle-2-server", "the cost tests failed under cpu.max 6250 100000 (6.25% of one core) in: server")
	requireAbsent(t, "AC3 a failed cost gate", filepath.Join(x.dir, "release.json"))
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		requireAbsent(t, "AC3 a failed cost gate", filepath.Join(x.dir, app+"-"+over+".oci.tar"))
		if pushed := x.registry.tag(app, over); pushed != "" {
			t.Errorf("AC3: a failed cost gate pushed %s:%s", app, over)
		}
		if dockerCommand("image", "inspect", app+":"+over).Run() == nil {
			t.Errorf("AC3: a failed cost gate built %s", app)
		}
	}
	if gates := x.costGates(); len(gates) != 1 {
		t.Errorf("AC3: the failed build ran the cost gate in %q, want once", gates)
	}
	r = x.runCommit("tag", over)
	requireOneLineFailure(t, "AC3 tag after a failed cost gate", r, "release tag", "reading the release record")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC3: after a failed cost gate the release ran %q", calls)
	}
}

var (
	runsFly       = regexp.MustCompile(`(^|[\s;&|({"'` + "`" + `])(flyctl|fly)\s+[a-z-]+|exec\.Command(Context)?\([^)]*"(flyctl|fly)"|\$\{?FLYCTL\b|command -v (flyctl|fly)\b|superfly/`)
	pushesFly     = regexp.MustCompile(`registry\.fly\.io`)
	readsFlyToken = regexp.MustCompile(`\$\{?FLY_API_TOKEN|(Getenv|LookupEnv)\("FLY_API_TOKEN"\)|secrets\.FLY_API_TOKEN`)
)

func flyBreaches(name, text string) []string {
	var breaches []string
	for i, line := range strings.Split(text, "\n") {
		for what, re := range map[string]*regexp.Regexp{"runs fly": runsFly, "pushes to registry.fly.io": pushesFly, "reads FLY_API_TOKEN": readsFlyToken} {
			if m := re.FindString(line); m != "" {
				breaches = append(breaches, name+":"+strconv.Itoa(i+1)+": "+what+": "+strings.TrimSpace(m))
			}
		}
	}
	return breaches
}

func scannedForFly(rel string) bool {
	switch {
	case strings.HasSuffix(rel, "_test.go"), strings.HasSuffix(rel, ".md"):
		return false
	case strings.HasPrefix(rel, "policy/packs/"), strings.HasPrefix(rel, "integration/testdata/satelle-2-infra/"):
		return false
	}
	return true
}

func TestSto_e93d01dbAC2TheScanFindsEachFlyBreach(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		`flyctl deploy --app "$app" --image "$ref"`,
		`"$FLYCTL" machines list --app "$app" --json`,
		`fly deploy --image x`,
		`FLYCTL=$(command -v flyctl || command -v fly || true)`,
		`docker push registry.fly.io/satelle-2-server:abc`,
		`REGISTRY=${RELEASE_REGISTRY:-registry.fly.io}`,
		`printf '%s' "$FLY_API_TOKEN" | docker login`,
		`case ${FLY_API_TOKEN:-} in`,
		`token := os.Getenv("FLY_API_TOKEN")`,
		`cmd := exec.Command("flyctl", "deploy")`,
		`FLY_API_TOKEN: ${{ secrets.FLY_API_TOKEN }}`,
		`- uses: superfly/flyctl-actions/setup-flyctl@v1`,
	} {
		if len(flyBreaches("sample", line)) == 0 {
			t.Errorf("AC2: the scan passes %q", line)
		}
	}
	for _, line := range []string{
		`docker build -f satelle-server.Dockerfile .`,
		`gh release create "$TAG" --target "$COMMIT"`,
		`name each program once, such as flyctl, or its absolute path`,
		`"name the variable, such as FLY_API_TOKEN or FLY_CONFIG_DIR"`,
		`# satelle-2-infra deploys the images`,
	} {
		if got := flyBreaches("sample", line); len(got) > 0 {
			t.Errorf("AC2: the scan fails a clean line %q: %q", line, got)
		}
	}
}

func TestSto_e93d01dbAC2NoFileRunsFlyPushesToFlysRegistryOrReadsTheFlyToken(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	if _, err := os.Stat(filepath.Join(root, "scripts", "release", "deploy.sh")); !os.IsNotExist(err) {
		t.Errorf("AC2: scripts/release/deploy.sh is not removed (%v)", err)
	}
	var breaches []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !scannedForFly(rel) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.IndexByte(raw, 0) >= 0 {
			return nil
		}
		breaches = append(breaches, flyBreaches(rel, string(raw))...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(breaches) > 0 {
		t.Errorf("AC2: satelle-2 runs fly, pushes to registry.fly.io or reads FLY_API_TOKEN; satelle-2-infra owns every change to Fly:\n%s", strings.Join(breaches, "\n"))
	}
}

var dockerVariables = []string{"DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY", "DOCKER_BUILDKIT", "BUILDX_CONFIG", "XDG_RUNTIME_DIR"}

func dockerNamed() []string {
	var named []string
	for _, k := range dockerVariables {
		if v, ok := os.LookupEnv(k); ok {
			named = append(named, k+"="+v)
		}
	}
	return named
}

func dockerCommand(args ...string) *exec.Cmd {
	cmd := exec.Command("docker", args...)
	cmd.Env = toolchainEnv(dockerNamed()...)
	return cmd
}

var dockerPushes = regexp.MustCompile(`^docker (push|image push|tag|image tag|login)\b`)

func (x *trainHost) dockerPushes() []string {
	x.t.Helper()
	raw, err := os.ReadFile(x.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		x.t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if dockerPushes.MatchString(line) {
			lines = append(lines, line)
		}
	}
	return lines
}

func (x *trainHost) requireUnpushedRecord(ac string) {
	x.t.Helper()
	if got := strings.Join(x.calls(), "\n"); got != "dist -version\ndist -assets\ndocker build\ndocker build" {
		x.t.Errorf("%s: build ran\n%s\nwant the version, the asset names and each image built once", ac, got)
	}
	if pushes := x.dockerPushes(); len(pushes) > 0 {
		x.t.Errorf("%s: build pushed: %q", ac, pushes)
	}
	if len(x.registry.tags) != 0 {
		x.t.Errorf("%s: the registry holds %v", ac, x.registry.tags)
	}
	var raw struct {
		Images []map[string]any `json:"images"`
	}
	if err := json.Unmarshal(readBytes(x.t, filepath.Join(x.dir, "release.json")), &raw); err != nil {
		x.t.Fatalf("%s: release.json is not JSON: %v", ac, err)
	}
	if len(raw.Images) != 2 {
		x.t.Fatalf("%s: release.json names %d images, want 2", ac, len(raw.Images))
	}
	for i, app := range []string{"satelle-2-server", "satelle-2-site"} {
		img := raw.Images[i]
		var keys []string
		for k := range img {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if got := strings.Join(keys, " "); got != "app archive kind sha256 url" {
			x.t.Errorf("%s: the %s entry names %q, want app archive kind sha256 url and no registry or digest", ac, app, got)
		}
		archive := app + "-" + x.commit + ".oci.tar"
		if img["kind"] != []string{"server", "site"}[i] || img["app"] != app || img["url"] != x.urls[app] || img["archive"] != archive {
			x.t.Errorf("%s: the %s entry is %v", ac, app, img)
			continue
		}
		if got := fileSHA256(x.t, filepath.Join(x.dir, archive)); img["sha256"] != got {
			x.t.Errorf("%s: the %s entry gives sha256 %v, the archive has %s", ac, app, img["sha256"], got)
		}
		if err := dockerCommand("image", "inspect", app+":"+x.commit).Run(); err != nil {
			x.t.Errorf("%s: build tagged no image %s:%s: %v", ac, app, x.commit, err)
		}
	}
}

func TestSto_fbeba1e1AC1AC5BuildWithNoRegistryPushesNothingAndRecordsEachArchive(t *testing.T) {
	x := newTrainHost(t)
	r := x.run("build")
	if r.code != 0 {
		t.Fatalf("AC1: build with no RELEASE_REGISTRY failed: %s %s", r.stdout, r.stderr)
	}
	x.requireUnpushedRecord("AC1")
	if strings.Contains(r.stdout+r.stderr, "push") {
		t.Errorf("AC5: build says it pushes: %s%s", r.stdout, r.stderr)
	}
}

func TestSto_fbeba1e1AC3ASetRegistryIsIgnoredAndNothingIsPushed(t *testing.T) {
	x := newTrainHost(t)
	r := x.run("build", "RELEASE_REGISTRY="+x.regAddr)
	if r.code != 0 {
		t.Fatalf("AC3: build with RELEASE_REGISTRY set failed: %s %s", r.stdout, r.stderr)
	}
	x.requireUnpushedRecord("AC3")
	if strings.Contains(r.stdout+r.stderr, x.regAddr) || strings.Contains(string(readBytes(t, filepath.Join(x.dir, "release.json"))), x.regAddr) {
		t.Errorf("AC3: build used RELEASE_REGISTRY %s: %s%s", x.regAddr, r.stdout, r.stderr)
	}
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		if dockerCommand("image", "inspect", x.regAddr+"/"+app+":"+x.commit).Run() == nil {
			t.Errorf("AC3: build tagged %s/%s:%s", x.regAddr, app, x.commit)
		}
	}
}

func TestSto_fbeba1e1AC5TheReleaseScriptsRunNoDockerPush(t *testing.T) {
	for _, name := range []string{"build.sh", "lib.sh", "tag.sh", "verify.sh"} {
		text := readRepo(t, repoRoot(t), "scripts", "release", name)
		for _, banned := range []string{"docker push", "docker image push", "docker login", "RELEASE_REGISTRY"} {
			if strings.Contains(text, banned) {
				t.Errorf("AC5: scripts/release/%s names %q", name, banned)
			}
		}
	}
}

func TestSto_fbeba1e1AC4TheReleaseDocsNameNoRegistryAndSayInfraPushesToFly(t *testing.T) {
	root := repoRoot(t)
	for _, doc := range [][]string{{"docs", "RUN.md"}, {"docs", "HOSTING.md"}, {"help", "topics", "release.md"}} {
		name := filepath.ToSlash(filepath.Join(doc...))
		text := strings.Join(strings.Fields(strings.ReplaceAll(readRepo(t, root, doc...), "`", "")), " ")
		for _, banned := range []string{"RELEASE_REGISTRY", "ghcr.io"} {
			if strings.Contains(text, banned) {
				t.Errorf("AC4: %s names %s", name, banned)
			}
		}
		if !strings.Contains(text, "satelle-2-infra pushes each image to registry.fly.io") {
			t.Errorf("AC4: %s does not say satelle-2-infra pushes each image to registry.fly.io", name)
		}
	}
}
