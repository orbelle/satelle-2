package integration

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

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

const stubTool = `#!/bin/sh
printf '%s %s\n' "$(basename "$0")" "$*" >>"$RELEASE_TEST_LOG"
case $(basename "$0") in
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
*)
	echo "the release ran $(basename "$0")" >&2
	exit 1
	;;
esac
`

type releaseHost struct {
	t      *testing.T
	root   string
	repo   string
	commit string
	dir    string
	log    string
	stubs  string
	images []string
}

func newReleaseHost(t *testing.T) *releaseHost {
	t.Helper()
	root := t.TempDir()
	x := &releaseHost{t: t, root: root, repo: filepath.Join(root, "repo"), dir: filepath.Join(root, "build"), log: filepath.Join(root, "calls.log"), stubs: filepath.Join(root, "stubs")}
	for _, d := range []string{x.repo, x.stubs, filepath.Join(x.repo, "scripts", "release"), filepath.Join(x.repo, "cmd", "dist")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"lib.sh", "build.sh", "publish.sh"} {
		raw := readBytes(t, filepath.Join(repoRoot(t), "scripts", "release", name))
		if err := os.WriteFile(filepath.Join(x.repo, "scripts", "release", name), raw, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(x.repo, "go.mod"), "module fixture\n\ngo 1.22\n")
	writeFile(t, filepath.Join(x.repo, "scripts", "cost-gate.sh"), costGatePasses)
	writeFile(t, filepath.Join(x.repo, "cmd", "dist", "main.go"), fakeDist)
	writeFile(t, filepath.Join(x.repo, "satelle-server.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY server.txt /server.txt\n")
	writeFile(t, filepath.Join(x.repo, "satelle-site.Dockerfile"), "FROM scratch\nARG COMMIT\nARG VERSION\nLABEL commit=$COMMIT version=$VERSION\nCOPY site.txt /site.txt\n")
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	writeFile(t, filepath.Join(x.repo, "server.txt"), "server "+hex.EncodeToString(nonce)+"\n")
	writeFile(t, filepath.Join(x.repo, "site.txt"), "site "+hex.EncodeToString(nonce)+"\n")
	for _, tool := range []string{"gh", "flyctl", "fly", "infisical"} {
		if err := os.WriteFile(filepath.Join(x.stubs, tool), []byte(stubTool), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	git(t, root, "init", "-q", "-b", "main", x.repo)
	x.commit = x.commitAll("fixture")
	t.Cleanup(func() {
		for _, ref := range x.images {
			_ = dockerCommand("image", "rm", "-f", ref).Run()
		}
	})
	return x
}

func (x *releaseHost) commitAll(message string) string {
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
		for _, tool := range []string{"gh release create ", "flyctl ", "fly ", "infisical "} {
			if strings.HasPrefix(line, tool) {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

func (x *releaseHost) costGates() []string {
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

func (x *releaseHost) resetCalls() {
	_ = os.Remove(x.log)
}

func (x *releaseHost) requireNoFly(ac string) {
	x.t.Helper()
	for _, line := range x.calls() {
		for _, tool := range []string{"flyctl ", "fly ", "infisical "} {
			if strings.HasPrefix(line, tool) {
				x.t.Errorf("%s: the release ran %q", ac, line)
			}
		}
	}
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
	Commit  string `json:"commit"`
	Version string `json:"version"`
	Images  []struct {
		Kind    string `json:"kind"`
		App     string `json:"app"`
		Image   string `json:"image"`
		Archive string `json:"archive"`
		SHA256  string `json:"sha256"`
		ID      string `json:"id"`
	} `json:"images"`
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	sum := sha256.Sum256(readBytes(t, path))
	return hex.EncodeToString(sum[:])
}

func archiveEntries(t *testing.T, path string) map[string]bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	entries := map[string]bool{}
	r := tar.NewReader(f)
	for {
		h, err := r.Next()
		if err == io.EOF {
			return entries
		}
		if err != nil {
			t.Fatalf("%s is not a tar archive: %v", path, err)
		}
		entries[h.Name] = true
	}
}

func TestSto_e93d01dbAC1ReleaseScriptsHaveBuildAndPublishOnly(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(repoRoot(t), "scripts", "release")
	read := func(name string) string { return string(readBytes(t, filepath.Join(dir, name))) }
	for _, name := range []string{"build.sh", "publish.sh"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("AC1: %v", err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("AC1: scripts/release/%s is not executable", name)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != "build.sh lib.sh publish.sh" {
		t.Errorf("AC1 AC2: scripts/release holds %v, want build.sh, lib.sh and publish.sh", names)
	}
	for name, wants := range map[string][]string{
		"build.sh": {
			`go run ./cmd/dist -release -main "$MAIN" -out "$DIR/assets"`,
			"sha256sum -c SHA256SUMS",
			`docker build -f "$SRC/satelle-$kind.Dockerfile" --build-arg COMMIT="$COMMIT" --build-arg VERSION="${TAG#v}" -t "$(image "$app")" "$SRC"`,
			`docker save -o "$DIR/images/$(archive "$app")" "$(image "$app")"`,
			`git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT"`,
			"is built once",
		},
		"publish.sh": {`gh release create "$TAG" --target "$COMMIT" "$mark"`, `"$DIR"/assets/* "$@" "$DIR/images/$RECORD"`},
		"lib.sh":     {"SERVER_APP=${RELEASE_SERVER_APP:-satelle-2-server}", "SITE_APP=${RELEASE_SITE_APP:-satelle-2-site}", "RECORD=release.json"},
	} {
		body := read(name)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("AC1: scripts/release/%s lacks %q", name, want)
			}
		}
	}
}

func TestSto_e93d01dbAC1AC4BuildAndPublishTheReleaseAtACommit(t *testing.T) {
	x := newReleaseHost(t)

	r := x.runCommit("build", strings.Repeat("ab", 20))
	requireOneLineFailure(t, "AC4 build of an unknown commit", r, "release build", "checking the commit", "satelle-2-server and satelle-2-site", "is not a commit of")
	if _, err := os.Stat(x.dir); !os.IsNotExist(err) {
		t.Errorf("AC4: a refused build left %s (%v)", x.dir, err)
	}
	r = x.run("publish")
	requireOneLineFailure(t, "AC4 publish before build", r, "release publish", "reading the build", "build.sh")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC4: a refused publish ran %q", calls)
	}

	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC1: build failed: %s %s", r.stdout, r.stderr)
	}
	for _, want := range []string{"assets/SHA256SUMS", "assets/satelle-linux-amd64", "built", "images/release.json"} {
		if _, err := os.Stat(filepath.Join(x.dir, want)); err != nil {
			t.Errorf("AC1: the build lacks %s: %v", want, err)
		}
	}
	for _, app := range []string{"satelle-2-server", "satelle-2-site"} {
		out, err := dockerCommand("image", "inspect", "--format", "{{index .Config.Labels \"version\"}} {{index .Config.Labels \"commit\"}}", app+":"+x.commit).Output()
		if err != nil {
			t.Fatalf("AC1: docker image inspect %s: %v", app, err)
		}
		if got, want := strings.TrimSpace(string(out)), "2.2.7 "+x.commit; got != want {
			t.Errorf("AC1: the %s image was built with version and commit %q, want %q", app, got, want)
		}
	}
	var record releaseRecord
	if err := json.Unmarshal(readBytes(t, filepath.Join(x.dir, "images", "release.json")), &record); err != nil {
		t.Fatalf("AC1: the release record is not JSON: %v", err)
	}
	if record.Commit != x.commit || record.Version != "v2.2.7" || len(record.Images) != 2 {
		t.Fatalf("AC1: the release record names commit %q, version %q and %d images", record.Commit, record.Version, len(record.Images))
	}
	for i, app := range []string{"satelle-2-server", "satelle-2-site"} {
		img := record.Images[i]
		archive := filepath.Join(x.dir, "images", img.Archive)
		if img.Kind != []string{"server", "site"}[i] || img.App != app || img.Image != app+":"+x.commit || img.Archive != app+"-"+x.commit+".oci.tar" || !strings.HasPrefix(img.ID, "sha256:") {
			t.Errorf("AC1: the record's %s entry is %+v", app, img)
		}
		if got := fileSHA256(t, archive); got != img.SHA256 {
			t.Errorf("AC1: %s has sha256 %s, the record names %s", img.Archive, got, img.SHA256)
		}
		entries := archiveEntries(t, archive)
		if !entries["oci-layout"] || !entries["index.json"] {
			t.Errorf("AC1: %s is not an OCI image layout archive: %v", img.Archive, entries)
		}
	}

	r = x.run("build")
	requireOneLineFailure(t, "AC1 a second build", r, "release build", "is built once")

	x.resetCalls()
	r = x.run("publish", "STUB_GH_FAIL=1")
	requireOneLineFailure(t, "AC4 publish refused by GitHub", r, "release publish", "publishing v2.2.7", "satelle-2-server and satelle-2-site", "HTTP 422")
	if _, err := os.Stat(filepath.Join(x.dir, "published")); !os.IsNotExist(err) {
		t.Error("AC4: a failed publish recorded the release as published")
	}

	site := filepath.Join(x.dir, "images", record.Images[1].Archive)
	kept := readBytes(t, site)
	writeFile(t, site, "tampered\n")
	x.resetCalls()
	r = x.run("publish")
	requireOneLineFailure(t, "AC4 an archive that is not the build's", r, "release publish", "checking the site archive", "satelle-2-site", "not the built "+record.Images[1].SHA256)
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC4: publish ran %q after an archive check failed", calls)
	}
	if err := os.WriteFile(site, kept, 0o644); err != nil {
		t.Fatal(err)
	}

	x.resetCalls()
	if r := x.run("publish"); r.code != 0 {
		t.Fatalf("AC1: publish failed: %s %s", r.stdout, r.stderr)
	}
	got := x.calls()
	if len(got) != 1 || !strings.HasPrefix(got[0], "gh release create v2.2.7 --target "+x.commit+" --latest --title Satelle v2.2.7 ") {
		t.Fatalf("AC1: publish ran %q, want one gh release create of v2.2.7 at %s", got, x.commit)
	}
	got = []string{string(readBytes(t, x.log))}
	for _, want := range []string{
		filepath.Join(x.dir, "assets", "SHA256SUMS"),
		filepath.Join(x.dir, "assets", "satelle-linux-amd64"),
		filepath.Join(x.dir, "images", record.Images[0].Archive),
		filepath.Join(x.dir, "images", record.Images[1].Archive),
		filepath.Join(x.dir, "images", "release.json"),
	} {
		if !strings.Contains(got[0], want) {
			t.Errorf("AC1: the release does not attach %s: %s", want, got[0])
		}
	}
	x.requireNoFly("AC2")
}

func TestSto_e93d01dbAC4AFailedImageBuildNamesTheStepAndSavesNothing(t *testing.T) {
	x := newReleaseHost(t)
	writeFile(t, filepath.Join(x.repo, "satelle-site.Dockerfile"), "FROM scratch\nCOPY missing.txt /missing.txt\n")
	broken := x.commitAll("a site image that does not build")
	r := x.runCommit("build", broken)
	requireOneLineFailure(t, "AC4 the site image fails to build", r, "release build", "building the site image", "satelle-2-site")
	if _, err := os.Stat(filepath.Join(x.dir, "built")); !os.IsNotExist(err) {
		t.Errorf("AC4: a failed build recorded the build (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(x.dir, "images")); !os.IsNotExist(err) {
		t.Errorf("AC4: a failed image build saved archives (%v)", err)
	}
	r = x.runCommit("publish", broken)
	requireOneLineFailure(t, "AC4 publish of a failed build", r, "release publish", "reading the build")
	if calls := x.calls(); len(calls) != 0 {
		t.Errorf("AC4: publish of a failed build ran %q", calls)
	}
}

func TestSto_300b8267AC3AFailedCostGateStopsTheBuildAndNothingIsPublished(t *testing.T) {
	x := newReleaseHost(t)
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
	for _, never := range []string{"built", "assets", "images", "tag"} {
		if _, err := os.Stat(filepath.Join(x.dir, never)); !os.IsNotExist(err) {
			t.Errorf("AC3: a failed cost gate left %s (%v)", never, err)
		}
	}
	for _, ref := range []string{"satelle-2-server:" + over, "satelle-2-site:" + over} {
		if dockerCommand("image", "inspect", ref).Run() == nil {
			t.Errorf("AC3: a failed cost gate built %s", ref)
		}
	}
	if gates := x.costGates(); len(gates) != 1 {
		t.Errorf("AC3: the failed build ran the cost gate in %q, want once", gates)
	}
	r = x.runCommit("publish", over)
	requireOneLineFailure(t, "AC3 publish after a failed cost gate", r, "release publish", "reading the build")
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
