package integration

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

type localRegistry struct {
	mu        sync.Mutex
	log       string
	blobs     map[string][]byte
	uploads   map[string][]byte
	manifests map[string][]byte
	types     map[string]string
	tags      map[string]string
	refuse    string
}

func (r *localRegistry) record(line string) {
	f, err := os.OpenFile(r.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}

func (r *localRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
	path := strings.TrimPrefix(req.URL.Path, "/v2/")
	if path == "" || req.URL.Path == "/v2" {
		w.WriteHeader(http.StatusOK)
		return
	}
	body, _ := io.ReadAll(req.Body)
	if i := strings.Index(path, "/blobs/uploads/"); i >= 0 {
		name, id := path[:i], path[i+len("/blobs/uploads/"):]
		if r.refuse != "" && name == r.refuse {
			http.Error(w, "refused by the local registry", http.StatusInternalServerError)
			return
		}
		switch req.Method {
		case http.MethodPost:
			buf := make([]byte, 8)
			_, _ = rand.Read(buf)
			id = hex.EncodeToString(buf)
			r.uploads[id] = body
			if d := req.URL.Query().Get("digest"); d != "" {
				r.blobs[d] = body
				delete(r.uploads, id)
				w.Header().Set("Location", "/v2/"+name+"/blobs/"+d)
				w.Header().Set("Docker-Content-Digest", d)
				w.WriteHeader(http.StatusCreated)
				return
			}
		case http.MethodPatch:
			r.uploads[id] = append(r.uploads[id], body...)
		case http.MethodPut:
			data := append(r.uploads[id], body...)
			d := req.URL.Query().Get("digest")
			r.blobs[d] = data
			delete(r.uploads, id)
			w.Header().Set("Location", "/v2/"+name+"/blobs/"+d)
			w.Header().Set("Docker-Content-Digest", d)
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.Header().Set("Location", "/v2/"+name+"/blobs/uploads/"+id)
		w.Header().Set("Docker-Upload-UUID", id)
		w.Header().Set("Range", fmt.Sprintf("0-%d", max(len(r.uploads[id])-1, 0)))
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if i := strings.Index(path, "/blobs/"); i >= 0 {
		data, ok := r.blobs[path[i+len("/blobs/"):]]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.WriteHeader(http.StatusOK)
		if req.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
		return
	}
	if i := strings.Index(path, "/manifests/"); i >= 0 {
		name, ref := path[:i], path[i+len("/manifests/"):]
		if req.Method == http.MethodPut {
			if r.refuse != "" && name == r.refuse {
				http.Error(w, "refused by the local registry", http.StatusInternalServerError)
				return
			}
			sum := sha256.Sum256(body)
			d := "sha256:" + hex.EncodeToString(sum[:])
			r.manifests[d] = body
			r.types[d] = req.Header.Get("Content-Type")
			if !strings.HasPrefix(ref, "sha256:") {
				r.tags[name+":"+ref] = d
				r.record("registry push " + name + ":" + ref + " " + d)
			}
			w.Header().Set("Docker-Content-Digest", d)
			w.Header().Set("Location", "/v2/"+name+"/manifests/"+d)
			w.WriteHeader(http.StatusCreated)
			return
		}
		d := ref
		if !strings.HasPrefix(ref, "sha256:") {
			d = r.tags[name+":"+ref]
		}
		data, ok := r.manifests[d]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", r.types[d])
		w.Header().Set("Docker-Content-Digest", d)
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.WriteHeader(http.StatusOK)
		if req.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (r *localRegistry) digest(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tags[name]
}

func (r *localRegistry) refuseName(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refuse = name
}

const fakeDist = `package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	rel := flag.Bool("release", false, "")
	commands := flag.Bool("commands", false, "")
	out := flag.String("out", "", "")
	flag.String("main", "", "")
	flag.Parse()
	if *commands {
		fmt.Println("42")
		return
	}
	if !*rel {
		os.Exit(2)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		panic(err)
	}
	var sums string
	for _, name := range []string{"satelle-linux-amd64", "install.sh"} {
		body := []byte("fixture " + name + "\n")
		if err := os.WriteFile(filepath.Join(*out, name), body, 0o755); err != nil {
			panic(err)
		}
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256(body), name)
	}
	if err := os.WriteFile(filepath.Join(*out, "SHA256SUMS"), []byte(sums), 0o644); err != nil {
		panic(err)
	}
	fmt.Println("v2.2.7")
}
`

const stubTool = `#!/bin/sh
printf '%s %s\n' "$(basename "$0")" "$*" >>"$RELEASE_TEST_LOG"
case $(basename "$0") in
flyctl)
	printf 'token=%s\n' "${FLY_API_TOKEN:-}" >>"$RELEASE_TEST_TOKENS"
	[ ! -e fly.toml ] || { echo "Error: a fly.toml in the working directory"; exit 1; }
	if [ "$1 $2" = "machines list" ]; then
		[ -z "${STUB_FLY_LIST_FAIL:-}" ] || { echo "Error: $STUB_FLY_LIST_FAIL" >&2; exit 1; }
		for a in ${STUB_FLY_MISSING:-}; do
			[ "$a" != "$4" ] || { echo "Error: failed to list VMs: app not found (Request ID: stub)" >&2; exit 1; }
		done
		for a in ${STUB_FLY_EMPTY:-}; do
			[ "$a" != "$4" ] || { echo "[]"; exit 0; }
		done
		echo '[{"id":"m1"},{"id":"m2"}]'
		exit 0
	fi
	case " $* " in
	*" --app $STUB_FLYCTL_FAIL "*) echo "Error: the stub refuses $STUB_FLYCTL_FAIL"; exit 1 ;;
	esac
	echo "deployed"
	;;
gh)
	case $* in
	"release view --json tagName --jq .tagName") echo v2.2.6 ;;
	"release view "*) exit 1 ;;
	"release create "*)
		[ -z "${STUB_GH_FAIL:-}" ] || { echo "HTTP 422: the stub refuses the release"; exit 1; }
		echo "https://github.com/$GH_REPO/releases/tag/v2.2.7"
		;;
	esac
	;;
infisical)
	[ -n "${STUB_INFISICAL_TOKEN:-}" ] || { echo "error: you must be logged in" >&2; exit 1; }
	printf '%s\n' "$STUB_INFISICAL_TOKEN"
	;;
esac
`

type releaseHost struct {
	t        *testing.T
	repo     string
	commit   string
	dir      string
	log      string
	tokens   string
	stubs    string
	registry *localRegistry
	host     string
	health   map[string]string
	hmu      sync.Mutex
	server   string
	site     string
}

func newReleaseHost(t *testing.T) *releaseHost {
	t.Helper()
	root := t.TempDir()
	x := &releaseHost{t: t, repo: filepath.Join(root, "repo"), dir: filepath.Join(root, "build"), log: filepath.Join(root, "calls.log"), tokens: filepath.Join(root, "tokens.log"), stubs: filepath.Join(root, "stubs"), health: map[string]string{}}
	for _, d := range []string{x.repo, x.stubs, filepath.Join(x.repo, "scripts", "release"), filepath.Join(x.repo, "cmd", "dist")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"lib.sh", "build.sh", "publish.sh", "deploy.sh", "verify.sh"} {
		raw := readBytes(t, filepath.Join(repoRoot(t), "scripts", "release", name))
		if err := os.WriteFile(filepath.Join(x.repo, "scripts", "release", name), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(x.repo, "go.mod"), "module fixture\n\ngo 1.22\n")
	writeFile(t, filepath.Join(x.repo, "cmd", "dist", "main.go"), fakeDist)
	writeFile(t, filepath.Join(x.repo, "satelle-server.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY server.txt /server.txt\n")
	writeFile(t, filepath.Join(x.repo, "satelle-site.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY site.txt /site.txt\n")
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	writeFile(t, filepath.Join(x.repo, "server.txt"), "server "+hex.EncodeToString(nonce)+"\n")
	writeFile(t, filepath.Join(x.repo, "site.txt"), "site "+hex.EncodeToString(nonce)+"\n")
	for _, tool := range []string{"flyctl", "gh", "infisical"} {
		if err := os.WriteFile(filepath.Join(x.stubs, tool), []byte(stubTool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(t, root, "init", "-q", "-b", "main", x.repo)
	git(t, x.repo, "add", "-A")
	git(t, x.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-q", "-m", "fixture")
	x.commit = strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))

	x.registry = &localRegistry{log: x.log, blobs: map[string][]byte{}, uploads: map[string][]byte{}, manifests: map[string][]byte{}, types: map[string]string{}, tags: map[string]string{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reg := &httptest.Server{Listener: ln, Config: &http.Server{Handler: x.registry}}
	reg.Start()
	t.Cleanup(reg.Close)
	x.host = ln.Addr().String()
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		app := app
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			x.hmu.Lock()
			commit := x.health[app]
			x.hmu.Unlock()
			switch req.URL.Path {
			case "/healthz":
				fmt.Fprintf(w, `{"status":"ok","commit":%q}`, commit)
			case "/v1/hub":
				fmt.Fprint(w, `{"commands":42}`)
			default:
				http.NotFound(w, req)
			}
		}))
		t.Cleanup(srv.Close)
		if app == "satelle-2-server" {
			x.server = srv.URL
		} else {
			x.site = srv.URL
		}
	}
	t.Cleanup(func() {
		for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
			_ = dockerCommand("image", "rm", "-f", x.host+"/"+app+":"+x.commit).Run()
		}
	})
	return x
}

func (x *releaseHost) setHealth(app, commit string) {
	x.hmu.Lock()
	defer x.hmu.Unlock()
	x.health[app] = commit
}

type releaseRun struct {
	code           int
	stdout, stderr string
}

func (x *releaseHost) run(command string, env ...string) releaseRun {
	x.t.Helper()
	return x.runCommit(command, x.commit, env...)
}

func (x *releaseHost) runCommit(command, commit string, env ...string) releaseRun {
	x.t.Helper()
	cmd := exec.Command("sh", filepath.Join(x.repo, "scripts", "release", command+".sh"), commit)
	cmd.Dir = x.repo
	cmd.Env = append(toolchainEnv(dockerNamed()...),
		"PATH="+x.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"RELEASE_DIR="+x.dir,
		"RELEASE_MAIN=refs/heads/main",
		"RELEASE_REGISTRY="+x.host,
		"RELEASE_SERVER_URL="+x.server,
		"RELEASE_SITE_URL="+x.site,
		"RELEASE_VERIFY_ATTEMPTS=2",
		"RELEASE_VERIFY_INTERVAL=0",
		"RELEASE_TEST_LOG="+x.log,
		"RELEASE_TEST_TOKENS="+x.tokens,
		"GH_REPO=orbelle/satelle-2-fixture",
		"STUB_FLYCTL_FAIL=",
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

func (x *releaseHost) calls() []string {
	raw, err := os.ReadFile(x.log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		x.t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(line, "registry ") || strings.HasPrefix(line, "flyctl deploy ") || strings.HasPrefix(line, "gh release create") {
			lines = append(lines, line)
		}
	}
	return lines
}

func (x *releaseHost) resetCalls() {
	_ = os.Remove(x.log)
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

func TestAC1ReleaseScriptsHaveBuildPublishDeployAndVerify(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(repoRoot(t), "scripts", "release")
	read := func(name string) string { return string(readBytes(t, filepath.Join(dir, name))) }
	for _, name := range []string{"build.sh", "publish.sh", "deploy.sh", "verify.sh"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("AC1: %v", err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("AC1: scripts/release/%s is not executable", name)
		}
	}
	for name, wants := range map[string][]string{
		"build.sh": {
			`go run ./cmd/dist -release -main "$MAIN" -out "$DIR/assets"`,
			"sha256sum -c SHA256SUMS",
			`docker build -f "$SRC/satelle-$kind.Dockerfile" --build-arg COMMIT="$COMMIT" --build-arg VERSION="${TAG#v}" -t "$(image "$app")" "$SRC"`,
			`git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT"`,
			"is built once",
		},
		"publish.sh": {`gh release create "$TAG" --target "$COMMIT" "$mark"`, `"$DIR"/assets/*`},
		"deploy.sh": {
			`docker push "$(image "$app")"`,
			`"$FLYCTL" deploy --app "$app" --image "$ref"`,
			`eval "${kind}_ref=\$REGISTRY/\$app@\$digest"`,
			`for pair in "server $SERVER_APP" "site $SITE_APP"; do`,
			`"$FLYCTL" machines list --app "$app" --json`,
		},
		"verify.sh": {`"$url/healthz"`, `fail "checking /healthz" "$app"`},
		"lib.sh":    {"REGISTRY=${RELEASE_REGISTRY:-registry.fly.io}", "SERVER_APP=${RELEASE_SERVER_APP:-satelle-2-server}", "SITE_APP=${RELEASE_SITE_APP:-satelle-2-site}", `printf '%s/%s:%s' "$REGISTRY" "$1" "$COMMIT"`},
	} {
		body := read(name)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("AC1: scripts/release/%s lacks %q", name, want)
			}
		}
	}
	flyLine := regexp.MustCompile(`(?m)^.*\$FLYCTL.*$`)
	for _, name := range []string{"build.sh", "publish.sh", "deploy.sh", "verify.sh", "lib.sh"} {
		for _, line := range flyLine.FindAllString(read(name), -1) {
			if regexp.MustCompile(`--config|\s-c\s|--env|\s-e\s|secrets`).MatchString(line) {
				t.Errorf("AC1: scripts/release/%s runs flyctl with config, env or secrets: %s", name, strings.TrimSpace(line))
			}
		}
	}
}

func TestAC2AC3AC5TheFourReleaseCommandsRunInOrderAgainstALocalRegistry(t *testing.T) {
	x := newReleaseHost(t)
	const token = "FlyV1 fm2_fixture-deploy-token"

	r := x.runCommit("build", strings.Repeat("ab", 20))
	requireOneLineFailure(t, "AC3 build of an unknown commit", r, "release build", "checking the commit", "satelle-2-server and satelle-2-site", "is not a commit of")
	if _, err := os.Stat(x.dir); !os.IsNotExist(err) {
		t.Errorf("AC3: a refused build left %s (%v)", x.dir, err)
	}

	r = x.run("deploy", "FLY_API_TOKEN="+token)
	requireOneLineFailure(t, "AC3 deploy before build", r, "release deploy", "reading the build", "build.sh")

	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC5: build failed: %s %s", r.stdout, r.stderr)
	}
	for _, want := range []string{"assets/SHA256SUMS", "assets/satelle-linux-amd64", "built"} {
		if _, err := os.Stat(filepath.Join(x.dir, want)); err != nil {
			t.Errorf("AC5: the build lacks %s: %v", want, err)
		}
	}
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		out, err := dockerCommand("image", "inspect", "--format", "{{index .Config.Labels \"version\"}} {{index .Config.Labels \"commit\"}}", x.host+"/"+app+":"+x.commit).Output()
		if err != nil {
			t.Fatalf("AC1: docker image inspect %s: %v", app, err)
		}
		if got, want := strings.TrimSpace(string(out)), "2.2.7 "+x.commit; got != want {
			t.Errorf("AC1: the %s image was built with version and commit %q, want %q", app, got, want)
		}
	}
	r = x.run("build")
	requireOneLineFailure(t, "AC5 a second build", r, "release build", "is built once")

	r = x.run("publish", "STUB_GH_FAIL=1")
	requireOneLineFailure(t, "AC3 publish refused by GitHub", r, "release publish", "publishing v2.2.7", "satelle-2-server and satelle-2-site", "HTTP 422")
	if _, err := os.Stat(filepath.Join(x.dir, "published")); !os.IsNotExist(err) {
		t.Error("AC3: a failed publish recorded the release as published")
	}
	x.resetCalls()
	if r := x.run("publish"); r.code != 0 {
		t.Fatalf("AC5: publish failed: %s %s", r.stdout, r.stderr)
	}
	if got := x.calls(); len(got) != 1 || !strings.HasPrefix(got[0], "gh release create v2.2.7 --target "+x.commit+" --latest --title Satelle v2.2.7 ") || !strings.Contains(string(readBytes(t, x.log)), filepath.Join(x.dir, "assets", "SHA256SUMS")) || !strings.Contains(string(readBytes(t, x.log)), filepath.Join(x.dir, "assets", "satelle-linux-amd64")) {
		t.Errorf("AC5: publish ran %q, want one gh release create of v2.2.7 at %s with the built assets", got, x.commit)
	}

	x.resetCalls()
	r = x.run("deploy")
	requireOneLineFailure(t, "AC2 no token and no Infisical login", r, "release deploy", "reading FLY_API_TOKEN", "infisical login")
	r = x.run("deploy", "FLY_API_TOKEN=fo1_personal")
	requireOneLineFailure(t, "AC2 a personal token", r, "release deploy", "not a Fly macaroon")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC2: a refused deploy pushed or deployed: %q", calls)
	}

	x.resetCalls()
	x.registry.refuseName("satelle-2-server")
	r = x.run("deploy", "STUB_INFISICAL_TOKEN="+token)
	requireOneLineFailure(t, "AC3 the server push fails", r, "release deploy", "pushing the server image", "satelle-2-server")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC3: a failed server push still pushed or swapped: %q", calls)
	}
	x.registry.refuseName("")

	x.resetCalls()
	r = x.run("deploy", "STUB_INFISICAL_TOKEN="+token, "STUB_FLYCTL_FAIL=satelle-2-server")
	requireOneLineFailure(t, "AC3 the server swap fails", r, "release deploy", "swapping in the server image", "satelle-2-server", "the stub refuses satelle-2-server")
	server := x.registry.digest("satelle-2-server:" + x.commit)
	site := x.registry.digest("satelle-2-site:" + x.commit)
	if server == "" || site == "" || server == site {
		t.Fatalf("AC5: the registry holds server %q and site %q", server, site)
	}
	serverSwap := "flyctl deploy --app satelle-2-server --image " + x.host + "/satelle-2-server@" + server
	siteSwap := "flyctl deploy --app satelle-2-site --image " + x.host + "/satelle-2-site@" + site
	want := []string{
		"registry push satelle-2-server:" + x.commit + " " + server,
		"registry push satelle-2-site:" + x.commit + " " + site,
		serverSwap,
	}
	if got := x.calls(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("AC3 AC5: a failed server swap ran\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	x.resetCalls()
	_ = os.Remove(x.tokens)
	r = x.run("deploy", "STUB_INFISICAL_TOKEN="+token)
	if r.code != 0 {
		t.Fatalf("AC5: deploy failed: %s %s", r.stdout, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "fm2_fixture") {
		t.Error("AC2: deploy printed the token")
	}
	tokens := string(readBytes(t, x.tokens))
	if strings.Count(tokens, "token="+token+"\n") != 4 || strings.Count(tokens, "token=") != 4 {
		t.Errorf("AC2: flyctl did not run with the token read from Infisical: %q", tokens)
	}
	if got := x.calls(); strings.Join(got, "\n") != serverSwap+"\n"+siteSwap {
		t.Errorf("AC5: the deploy ran\n%s\nwant the server swapped and then the site, each by its registry digest\n%s\n%s", strings.Join(got, "\n"), serverSwap, siteSwap)
	}

	x.setHealth("satelle-2-server", x.commit)
	x.setHealth("satelle-2-site", strings.Repeat("0", 40))
	r = x.run("verify")
	requireOneLineFailure(t, "AC3 the site names another commit", r, "release verify", "checking /healthz", "satelle-2-site", "names commit "+strings.Repeat("0", 40))
	x.setHealth("satelle-2-site", x.commit)
	if r := x.run("verify"); r.code != 0 || !strings.Contains(r.stdout, "satelle-2-site") {
		t.Fatalf("AC5: verify failed: %s %s", r.stdout, r.stderr)
	}
}

func TestAC3VerifyWithoutABuildRecordsTheVerification(t *testing.T) {
	x := newReleaseHost(t)
	x.setHealth("satelle-2-server", x.commit)
	x.setHealth("satelle-2-site", x.commit)
	r := x.run("verify")
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("AC3: verify with no build directory exited %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if got := string(readBytes(t, filepath.Join(x.dir, "verified"))); got != "commit="+x.commit+"\n" {
		t.Errorf("AC3: verify recorded %q", got)
	}

	blocked := filepath.Join(t.TempDir(), "file")
	writeFile(t, blocked, "")
	r = x.run("verify", "RELEASE_DIR="+filepath.Join(blocked, "build"))
	requireOneLineFailure(t, "AC3 the verification cannot be recorded", r, "release verify", "recording the verification", "satelle-2-server and satelle-2-site", "cannot write")
}

func (x *releaseHost) built() {
	x.t.Helper()
	if r := x.run("build"); r.code != 0 {
		x.t.Fatalf("build failed: %s %s", r.stdout, r.stderr)
	}
}

func linesNaming(text, app string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, app) {
			out = append(out, line)
		}
	}
	return out
}

func requireSkipLine(t *testing.T, ac, stdout, app, why string) {
	t.Helper()
	lines := linesNaming(stdout, app)
	if len(lines) != 1 {
		t.Fatalf("%s: deploy prints %d lines naming %s, not one:\n%s", ac, len(lines), app, stdout)
	}
	for _, want := range []string{"skipped " + app, "not provisioned in Fly", why, "nothing pushed or swapped", "satelle-2-infra's first deploy of " + app} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("%s: the skip line %q lacks %q", ac, lines[0], want)
		}
	}
}

func TestSto10f3c127AC1AC3DeploySkipsAnAppNotProvisionedInFlyAndDeploysTheOther(t *testing.T) {
	const token = "FlyV1 fm2_fixture-deploy-token"
	for _, tc := range []struct {
		name, env, skipped, deployed, kind, why string
	}{
		{"the site has no Fly app", "STUB_FLY_MISSING=satelle-2-site", "satelle-2-site", "satelle-2-server", "server", "no app named satelle-2-site exists"},
		{"the site has no machines", "STUB_FLY_EMPTY=satelle-2-site", "satelle-2-site", "satelle-2-server", "server", "the app has no machines"},
		{"the server has no Fly app", "STUB_FLY_MISSING=satelle-2-server", "satelle-2-server", "satelle-2-site", "site", "no app named satelle-2-server exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newReleaseHost(t)
			x.built()
			x.resetCalls()
			r := x.run("deploy", "FLY_API_TOKEN="+token, tc.env)
			if r.code != 0 {
				t.Fatalf("AC3: deploy exits %d with %s not provisioned: %s %s", r.code, tc.skipped, r.stdout, r.stderr)
			}
			requireSkipLine(t, "AC1", r.stdout, tc.skipped, tc.why)
			digest := x.registry.digest(tc.deployed + ":" + x.commit)
			want := []string{
				"registry push " + tc.deployed + ":" + x.commit + " " + digest,
				"flyctl deploy --app " + tc.deployed + " --image " + x.host + "/" + tc.deployed + "@" + digest,
			}
			if got := x.calls(); digest == "" || strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("AC1 AC3: deploy ran\n%s\nwant only %s pushed and swapped\n%s", strings.Join(got, "\n"), tc.deployed, strings.Join(want, "\n"))
			}
			if x.registry.digest(tc.skipped+":"+x.commit) != "" {
				t.Errorf("AC1: %s was pushed though it is not provisioned", tc.skipped)
			}
			record := string(readBytes(t, filepath.Join(x.dir, "deployed")))
			if !strings.Contains(record, "skipped="+tc.skipped+"\n") || !strings.Contains(record, tc.kind+"_ref="+x.host+"/"+tc.deployed+"@"+digest+"\n") {
				t.Errorf("AC3: the deploy record does not hold the swapped %s and the skipped %s:\n%s", tc.deployed, tc.skipped, record)
			}
		})
	}
}

func TestSto10f3c127AC1DeployRefusesWhenFlyCannotSayWhetherAnAppExists(t *testing.T) {
	x := newReleaseHost(t)
	x.built()
	x.resetCalls()
	r := x.run("deploy", "FLY_API_TOKEN=FlyV1 fm2_fixture-deploy-token", "STUB_FLY_LIST_FAIL=unauthorized")
	requireOneLineFailure(t, "AC1 Fly refuses the machines list", r, "release deploy", "finding satelle-2-server in Fly", "satelle-2-server", "unauthorized")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC1: deploy pushed or swapped after Fly could not say whether an app exists: %q", calls)
	}
}

func TestSto10f3c127AC2VerifyChecksOnlyTheDeployedAppAndReportsTheSkippedOne(t *testing.T) {
	x := newReleaseHost(t)
	x.built()
	if r := x.run("deploy", "FLY_API_TOKEN=FlyV1 fm2_fixture-deploy-token", "STUB_FLY_MISSING=satelle-2-site"); r.code != 0 {
		t.Fatalf("AC2: deploy failed: %s %s", r.stdout, r.stderr)
	}
	x.setHealth("satelle-2-server", x.commit)
	x.setHealth("satelle-2-site", strings.Repeat("0", 40))
	r := x.run("verify")
	if r.code != 0 {
		t.Fatalf("AC2: verify fails on the skipped site: %s %s", r.stdout, r.stderr)
	}
	site := linesNaming(r.stdout, "satelle-2-site")
	if len(site) != 1 || !strings.Contains(site[0], "skipped satelle-2-site") || !strings.Contains(site[0], "not deployed") {
		t.Errorf("AC2: verify does not report the skipped site in one line:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "satelle-2-server ("+x.server+"/healthz) names commit "+x.commit) {
		t.Errorf("AC2: verify does not report the server's commit:\n%s", r.stdout)
	}
	x.setHealth("satelle-2-server", strings.Repeat("0", 40))
	r = x.run("verify")
	requireOneLineFailure(t, "AC2 the deployed server names another commit", r, "release verify", "checking /healthz", "satelle-2-server")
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
