package main

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	reuseGate   = "(needs.checked.outputs.checked == 'true' || (needs.test.result == 'success' && needs.load.result == 'success'))"
	releaseGate = "if: ${{ !cancelled() && needs.nightly.result == 'success' && needs.checked.result == 'success' && " + reuseGate + " && needs.images.result == 'success' }}"
	imagesGate  = "if: ${{ !cancelled() && needs.nightly.result == 'success' && needs.checked.result == 'success' && " + reuseGate + " }}"
)

func TestAC1APullRequestRunsTheProductionScaleLoadTestBesideTheNativeChecks(t *testing.T) {
	wf := workflow(t, "platforms.yml")
	on := section(t, wf, "on:")
	requireAll(t, "AC1", "platforms.yml triggers", on, "pull_request:")
	native := section(t, wf, "  native:")
	load := section(t, wf, "  load:")
	requireAll(t, "AC1", "the native job", native, "go vet ./...", "go test -count=1 -timeout 25m -json ./...")
	requireAll(t, "AC1", "the load job", load,
		serverLoadRun,
		"|| status=$?",
		`exit "$status"`,
		`git rev-parse 'HEAD^{tree}' > "$RUNNER_TEMP/checked/tree"`,
		"SERVER_LOAD_RECORD: ${{ runner.temp }}/checked/server-load.json",
		"uses: actions/upload-artifact@v4",
		"name: "+checkedName,
		"if-no-files-found: error",
	)
	for name, job := range map[string]string{"native": native, "load": load} {
		if strings.Contains(job, "needs:") || strings.Contains(job, "continue-on-error") || strings.Contains(job, "\n    if:") {
			t.Errorf("AC1: the %s job does not run beside the other as its own required check", name)
		}
	}
	if strings.Count(wf, "-tags serverload") != 1 {
		t.Error("AC1: platforms.yml does not run the server load test exactly once")
	}
	run := strings.Join(strings.Fields(repoFile(t, "docs", "RUN.md")), " ")
	requireAll(t, "AC1", "docs/RUN.md", run, "`native (ubuntu-latest)` and `load`, are required checks")
}

func TestAC2TheReleaseReusesTheMergedPullRequestsChecksAndRunsBothOnACommitNoPullRequestChecked(t *testing.T) {
	wf := workflow(t, "release.yml")
	checked := section(t, wf, "  checked:")
	requireAll(t, "AC2", "the checked job", checked,
		"needs: nightly",
		"actions: read",
		"pull-requests: read",
		"checked: ${{ steps.checked.outputs.checked }}",
		"record: ${{ steps.checked.outputs.record }}",
		`go run ./cmd/regression checked -commit "$COMMIT" | tee -a "$GITHUB_OUTPUT"`,
	)
	for _, job := range []string{"  test:", "  load:"} {
		requireAll(t, "AC2", "the"+job+" job", section(t, wf, job), "needs: [nightly, checked]", "if: needs.checked.outputs.checked != 'true'")
	}
	requireAll(t, "AC2", "the images job", section(t, wf, "  images:"), "needs: [nightly, checked, test, load]", imagesGate)
	requireAll(t, "AC2", "the release job", section(t, wf, "  release:"),
		"needs: [nightly, checked, test, load, images]",
		releaseGate,
		"LOAD: ${{ needs.load.outputs.record || needs.checked.outputs.record }}",
		"CHECKED: ${{ needs.checked.outputs.notes }}",
		"$CHECKED",
	)
	if strings.Contains(checked, "go test") || strings.Contains(checked, "serverload") {
		t.Error("AC2: the checked job runs a test")
	}
}

func merged(number int, commit, head string) pull {
	at := "2026-12-21T00:00:00Z"
	p := pull{Number: number, MergedAt: &at, MergeCommitSHA: commit, HTMLURL: "https://example.com/pull/1"}
	p.Head.SHA = head
	return p
}

func TestAC2DecideReusesOnlyAPassingRunOfTheMergedPullRequestOnTheSameTree(t *testing.T) {
	record := "{\n  \"notes\": \"load ok\"\n}\n"
	runs := []workflowRun{
		{ID: 1, Conclusion: "failure", HTMLURL: "https://example.com/run/1"},
		{ID: 2, Conclusion: "success", HTMLURL: "https://example.com/run/2"},
		{ID: 3, Conclusion: "success", HTMLURL: "https://example.com/run/3"},
	}
	trees := map[int64]string{1: "tree-c\n", 2: "tree-old\n", 3: "tree-c\n"}
	runsOf := func(p pull) ([]workflowRun, error) {
		if p.Head.SHA != "head" {
			t.Errorf("AC2: runs asked for head %q", p.Head.SHA)
		}
		return runs, nil
	}
	artifactOf := func(r workflowRun) (string, string, error) {
		if r.ID == 2 {
			return "", "", errors.New("no artifact")
		}
		return trees[r.ID], record, nil
	}
	open := pull{Number: 9, MergeCommitSHA: "c"}
	got, err := Decide("c", "tree-c", []pull{open, merged(7, "other", "head"), merged(8, "c", "head")}, runsOf, artifactOf)
	if err != nil || !got.Checked || got.Record != `{"notes":"load ok"}` || !strings.Contains(got.Notes, "run 3") || !strings.Contains(got.Notes, "#8") {
		t.Errorf("AC2: a commit its merged pull request checked on the same tree is not reused: %+v %v", got, err)
	}
	for name, c := range map[string]struct {
		tree  string
		pulls []pull
	}{
		"no pull request": {"tree-c", nil},
		"only open":       {"tree-c", []pull{open}},
		"another tree":    {"tree-new", []pull{merged(8, "c", "head")}},
	} {
		got, err := Decide("c", c.tree, c.pulls, runsOf, artifactOf)
		if err != nil || got.Checked || got.Record != "" || !strings.Contains(got.Notes, "ran go test and the server load test") {
			t.Errorf("AC2: %s: the release reuses checks no pull request ran on its tree: %+v %v", name, got, err)
		}
	}
	var out bytes.Buffer
	Reuse{Checked: true, Record: "{}", Notes: "n"}.Write(&out)
	if out.String() != "checked=true\nrecord={}\nnotes=n\n" {
		t.Errorf("AC2: the outputs are %q", out.String())
	}
}

func TestAC2TheCheckedArtifactIsReadAsTheLoadJobWritesIt(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := readChecked(dir); err == nil {
		t.Error("AC2: an empty artifact reads as checked")
	}
	for name, body := range map[string]string{"tree": "abc\n", "server-load.json": "{}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tree, record, err := readChecked(dir)
	if err != nil || tree != "abc\n" || record != "{}" {
		t.Errorf("AC2: read %q %q %v", tree, record, err)
	}
}

var dockerHub = regexp.MustCompile(`docker\.io|(?:^|[\s"'=])(?:postgres|golang|chrislusf/seaweedfs|seaweedfs|library/[a-z]+)[:@][0-9a-z]`)

type mirroredImage struct{ source, mirror, digest string }

func mirrored(t *testing.T) []mirroredImage {
	t.Helper()
	var images []mirroredImage
	sc := bufio.NewScanner(strings.NewReader(repoFile(t, "scripts", "mirrored-images.tsv")))
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) != 3 || !strings.HasPrefix(f[1], "ghcr.io/orbelle/") || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(f[2]) {
			t.Fatalf("AC3: scripts/mirrored-images.tsv line %q is not SOURCE, ghcr.io/orbelle MIRROR and a pinned digest", sc.Text())
		}
		images = append(images, mirroredImage{f[0], f[1], f[2]})
	}
	return images
}

func TestAC3EveryContainerImageComesFromItsGhcrMirrorAtAPinnedDigest(t *testing.T) {
	pinned := map[string]bool{}
	for _, m := range mirrored(t) {
		pinned[m.mirror+"@"+m.digest] = true
	}
	script := repoFile(t, "scripts", "mirror-images.sh")
	requireAll(t, "AC3", "scripts/mirror-images.sh", script,
		`list="$root/scripts/mirrored-images.tsv"`,
		`docker buildx imagetools create --tag "$mirror" "$source@$digest"`,
		`[ "$got" = "$digest" ]`,
	)
	var refs []string
	entries, err := os.ReadDir(filepath.Join("..", "..", ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(?m)^\s+image:\s*(\S+)`)
	for _, e := range entries {
		wf := workflow(t, e.Name())
		for _, m := range image.FindAllStringSubmatch(wf, -1) {
			refs = append(refs, e.Name()+" "+m[1])
		}
		if m := dockerHub.FindString(wf); m != "" {
			t.Errorf("AC3: %s pulls %q from Docker Hub", e.Name(), m)
		}
		if strings.Contains(wf, "image: ghcr.io/orbelle/") && !strings.Contains(wf, "password: ${{ github.token }}") {
			t.Errorf("AC3: %s pulls a mirrored service image without the run's token", e.Name())
		}
	}
	from := regexp.MustCompile(`(?m)^FROM\s+(\S+)`)
	dockerfiles, err := filepath.Glob(filepath.Join("..", "..", "*Dockerfile"))
	if err != nil || len(dockerfiles) == 0 {
		t.Fatal("no Dockerfile", err)
	}
	for _, f := range dockerfiles {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range from.FindAllStringSubmatch(string(raw), -1) {
			if m[1] != "scratch" {
				refs = append(refs, filepath.Base(f)+" "+m[1])
			}
		}
	}
	harness := regexp.MustCompile(`(?m)^const (?:Image|s3Image) = "([^"]+)"`)
	for _, f := range []string{"internal/pgtest/pgtest.go", "blobstore/s3store/s3store_test.go"} {
		ms := harness.FindAllStringSubmatch(repoFile(t, strings.Split(f, "/")...), -1)
		if len(ms) != 1 {
			t.Fatalf("AC3: %s names no image constant", f)
		}
		refs = append(refs, f+" "+ms[0][1])
	}
	if len(refs) < 8 {
		t.Fatalf("AC3: found only %q", refs)
	}
	for _, ref := range refs {
		name := ref[strings.LastIndex(ref, " ")+1:]
		if !pinned[name] {
			t.Errorf("AC3: %s is not a ghcr.io/orbelle mirror at the digest scripts/mirrored-images.tsv pins", ref)
		}
	}
	stack := repoFile(t, "internal", "serverload", "stack.go")
	if dockerHub.MatchString(stack) || strings.Count(stack, "pgtest.Image") < 2 {
		t.Error("AC3: the server stack starts an image other than the pgtest mirror")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return git(t, append([]string{"-C", dir}, args...)...)
}

func TestAC4PushImageRefusesATreeWithChangesAndACommitNotOnOriginMain(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "push-image.sh"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	git(t, "init", "-q", "--bare", "-b", "main", origin)
	git(t, "init", "-q", "-b", "main", work)
	gitIn(t, work, "config", "user.email", "t@example.com")
	gitIn(t, work, "config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(work, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", "a")
	gitIn(t, work, "commit", "-q", "-m", "a")
	gitIn(t, work, "remote", "add", "origin", origin)
	gitIn(t, work, "push", "-q", "origin", "main")
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitBin, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	push := func() (string, error) {
		cmd := exec.Command("sh", script)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "GITHUB_TOKEN=", "GH_TOKEN=", "PATH="+bin)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if err := os.WriteFile(filepath.Join(work, "a"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := push(); err == nil || !strings.Contains(out, "the tree has changes") {
		t.Errorf("AC4: push-image ran on a tree with changes: %v %s", err, out)
	}
	gitIn(t, work, "commit", "-q", "-am", "unlanded")
	if out, err := push(); err == nil || !strings.Contains(out, "is not on origin/main") {
		t.Errorf("AC4: push-image ran on a commit not on origin/main: %v %s", err, out)
	}
	gitIn(t, work, "push", "-q", "origin", "main")
	if out, err := push(); !strings.Contains(out, "docker is not on PATH") {
		t.Errorf("AC4: push-image refused a clean landed commit: %v %s", err, out)
	}
	src := repoFile(t, "scripts", "push-image.sh")
	requireAll(t, "AC4", "scripts/push-image.sh", src,
		"image=ghcr.io/orbelle/satelle-2-server",
		`docker build -f satelle-server.Dockerfile --build-arg COMMIT="$commit"`,
		`-t "$image:$commit" .`,
		`docker push "$image:$commit"`,
		`docker login ghcr.io -u "$user" --password-stdin`,
	)
	readme := strings.Join(strings.Fields(repoFile(t, "README.md")), " ")
	requireAll(t, "AC4", "README.md", readme, "`scripts/push-image.sh`", "when CI is down", "never the default")
}
