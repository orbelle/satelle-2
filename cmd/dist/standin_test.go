package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	standInState  = "SATELLE_STAND_IN"
	registryToken = "the-token-of-the-run"
)

type standInRelease struct {
	Draft, Latest bool
	Target        string
	Assets        map[string]string
}

type standInMachine struct{ ID, State, Image, Commit string }

type standInApp struct {
	Machines []*standInMachine
	Settings string
	BuildArg string
	Drifts   string
	Stuck    bool
}

type standInRun struct{ Status, Conclusion, Workflow, Commit string }

type standInPush struct{ Title, Status, Conclusion string }

type world struct {
	Commit   string
	Tags     map[string]string
	Releases map[string]*standInRelease
	Apps     map[string]*standInApp
	Registry map[string]string
	Runs     []standInRun
	Pushes   []standInPush
	Ends     []string
	Images   map[string]string
	SignedIn bool
	Alters   bool
	Private  bool
	Fail     map[string]int
}

var standIns = []string{"gh", "docker", "flyctl", "curl", "skopeo"}

func isStandIn() bool {
	return os.Getenv(standInState) != "" && slices.Contains(standIns, filepath.Base(os.Args[0]))
}

func standInMain() int {
	dir := os.Getenv(standInState)
	raw, err := os.ReadFile(filepath.Join(dir, "world.json"))
	if err != nil {
		panic(err)
	}
	var w world
	if err := json.Unmarshal(raw, &w); err != nil {
		panic(err)
	}
	call := filepath.Base(os.Args[0]) + " " + strings.Join(os.Args[1:], " ")
	log, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	fmt.Fprintln(log, strings.ReplaceAll(call, "\n", " "))
	log.Close()
	for part, left := range w.Fail {
		if left > 0 && strings.Contains(call, part) {
			w.Fail[part]--
			w.save(dir)
			fmt.Fprintln(os.Stderr, "HTTP 502: the network failed")
			return 1
		}
	}
	err = map[string]func(*world, string, []string) error{"gh": (*world).gh, "docker": (*world).docker, "flyctl": (*world).flyctl, "curl": (*world).curl, "skopeo": (*world).skopeo}[filepath.Base(os.Args[0])](&w, dir, os.Args[1:])
	w.save(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (w *world) save(dir string) {
	raw, err := json.Marshal(w)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "world.json"), raw, 0o600)
	}
	if err != nil {
		panic(err)
	}
}

func after(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func answer(value any, filter string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if filter == "" {
		filter = "."
	}
	jq := exec.Command("jq", "-r", filter)
	jq.Stdin, jq.Stdout, jq.Stderr = strings.NewReader(string(raw)), os.Stdout, os.Stderr
	return jq.Run()
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (w *world) gh(dir string, args []string) error {
	jq := after(args, "--jq")
	what := strings.Join(args[:2], " ")
	tag := ""
	if len(args) > 2 {
		tag = args[2]
	}
	held := w.Releases[tag]
	if strings.HasPrefix(what, "release ") && what != "release create" && held == nil {
		return fmt.Errorf("release not found")
	}
	switch {
	case args[0] == "api" && strings.HasPrefix(args[1], "repos/orbelle/satelle-2/git/matching-refs/tags/"):
		refs := []any{}
		for name, commit := range w.Tags {
			if strings.HasPrefix(name, args[1][strings.LastIndex(args[1], "/")+1:]) {
				refs = append(refs, map[string]any{"ref": "refs/tags/" + name, "object": map[string]string{"type": "commit", "sha": commit}})
			}
		}
		return answer(refs, jq)
	case what == "release view":
		assets := []any{}
		for name, sum := range held.Assets {
			assets = append(assets, map[string]string{"name": name, "digest": sum})
		}
		return answer(map[string]any{"isDraft": held.Draft, "targetCommitish": held.Target, "assets": assets}, jq)
	case what == "release create":
		if held != nil {
			return fmt.Errorf("the release exists")
		}
		w.Releases[tag] = &standInRelease{Draft: slices.Contains(args, "--draft"), Target: after(args, "--target"), Assets: map[string]string{}}
		return nil
	case what == "release upload":
		data, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		name := filepath.Base(args[3])
		held.Assets[name] = digest(data)
		return os.WriteFile(filepath.Join(dir, "files", name), data, 0o600)
	case what == "release edit":
		if slices.Contains(args, "--draft=false") {
			held.Draft = false
			w.Tags[tag] = held.Target
		}
		held.Latest = held.Latest || slices.Contains(args, "--latest")
		return nil
	case what == "release download":
		data, err := os.ReadFile(filepath.Join(dir, "files", after(args, "--pattern")))
		if err != nil {
			return fmt.Errorf("no assets match the file pattern")
		}
		return os.WriteFile(after(args, "--pattern"), data, 0o600)
	case what == "workflow run" && tag == "worker.yml":
		given := map[string]string{}
		for i, arg := range args {
			if arg == "-f" {
				name, value, _ := strings.Cut(args[i+1], "=")
				given[name] = value
			}
		}
		draft := w.Releases[given["tag"]]
		if after(args, "--ref") != "main" || draft == nil || !draft.Draft || draft.Target != given["commit"] ||
			draft.Assets["satelle-2-worker-"+given["commit"]+".oci.tar"] != "sha256:"+given["sha256"] {
			return fmt.Errorf("no draft holds what the run is asked to push: %q", args)
		}
		end := "success"
		if len(w.Ends) > 0 {
			end, w.Ends = w.Ends[0], w.Ends[1:]
		}
		if end != "never begins" {
			w.Pushes = append(w.Pushes, standInPush{"worker " + given["tag"] + " " + given["sha256"], "in_progress", end})
		}
		return nil
	case what == "run list" && after(args, "--workflow") == "worker.yml":
		runs := []any{}
		for i, p := range w.Pushes {
			run := map[string]any{"databaseId": i + 1, "status": p.Status, "conclusion": "", "displayTitle": p.Title, "url": fmt.Sprintf("https://github.example/pushes/%d", i+1)}
			if p.Status == "completed" {
				run["conclusion"] = p.Conclusion
			}
			runs = append(runs, run)
			w.Pushes[i].Status = "completed"
		}
		return answer(runs, jq)
	case what == "run list":
		runs := []any{}
		for i, r := range w.Runs {
			if r.Commit == after(args, "--commit") {
				runs = append(runs, map[string]any{"databaseId": i + 1, "status": r.Status, "conclusion": r.Conclusion, "workflowName": r.Workflow, "url": fmt.Sprintf("https://github.example/runs/%d", i+1)})
			}
		}
		if len(w.Runs) > 0 && w.Runs[0].Status == "in_progress" {
			w.Runs[0].Status = "completed"
		}
		return answer(runs, jq)
	case what == "run view":
		step := func(name, conclusion string) map[string]string {
			return map[string]string{"name": name, "conclusion": conclusion}
		}
		return answer(map[string]any{"jobs": []any{
			map[string]any{"name": "server", "conclusion": "success", "steps": []any{step("Swap the image of satelle-2-server", "success")}},
			map[string]any{"name": "hub", "conclusion": "failure", "steps": []any{step("Set up job", "success"), step("Swap the image of satelle-2-hub", "failure")}},
		}}, jq)
	}
	return fmt.Errorf("the stand-in for gh does not know %q", args)
}

func (w *world) docker(_ string, args []string) error {
	last := args[len(args)-1]
	switch args[0] {
	case "buildx":
		if d := w.Registry[args[3]]; d != "" {
			return answer(map[string]string{"digest": d}, "")
		}
		return fmt.Errorf("%s: not found", args[3])
	case "load":
		fmt.Println("Loaded image: " + strings.TrimSuffix(strings.Replace(last, "-"+w.Commit, ":"+w.Commit, 1), ".oci.tar"))
		return nil
	case "tag":
		return nil
	case "push":
		w.Registry[last] = digest([]byte(last))
		fmt.Printf("%s: digest: %s size: 1234\n", w.Commit, w.Registry[last])
		return nil
	}
	return fmt.Errorf("the stand-in for docker does not know %q", args)
}

func (w *world) flyctl(_ string, args []string) error {
	if os.Getenv("FLY_API_TOKEN") == "" {
		return fmt.Errorf("no access token available")
	}
	app := w.Apps[after(args, "--app")]
	if args[0] == "auth" {
		return nil
	}
	if app == nil {
		return fmt.Errorf("Error: Could not find App %q", after(args, "--app"))
	}
	switch strings.Join(args[:2], " ") {
	case "machines list":
		machines := []any{}
		for _, m := range app.Machines {
			machines = append(machines, map[string]any{"id": m.ID, "state": m.State, "config": map[string]string{"image": m.Image}, "image_ref": map[string]string{"digest": m.Image[strings.Index(m.Image, "@")+1:]}})
		}
		return answer(machines, "")
	case "machine start":
		for _, m := range app.Machines {
			if m.ID == args[2] {
				m.State = "started"
			}
		}
		return nil
	case "config show":
		return answer(map[string]any{"env": map[string]string{"SETTING": app.Settings}, "build": map[string]any{"image": app.Machines[0].Image, "args": map[string]string{"ARG": app.BuildArg}}}, "")
	case "deploy --app":
		for _, m := range app.Machines {
			m.Image = after(args, "--image")
			if !app.Stuck {
				m.Commit = w.Commit
			}
		}
		switch app.Drifts {
		case "env":
			app.Settings += " changed"
		case "build":
			app.BuildArg += " changed"
		}
		return nil
	}
	return fmt.Errorf("the stand-in for flyctl does not know %q", args)
}

func inArchive(path, name string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	for r := tar.NewReader(f); ; {
		h, err := r.Next()
		if err != nil {
			return nil, fmt.Errorf("%s in %s: %w", name, path, err)
		}
		if h.Name == name {
			return io.ReadAll(r)
		}
	}
}

func (w *world) skopeo(_ string, args []string) error {
	last := args[len(args)-1]
	if os.Getenv("REGISTRY_AUTH_FILE") == "" {
		return fmt.Errorf("the sign-in would stay on the machine")
	}
	if args[0] == "login" {
		word, err := io.ReadAll(os.Stdin)
		w.SignedIn = err == nil && args[1] == "ghcr.io" && slices.Contains(args, "--password-stdin") && strings.TrimSpace(string(word)) == os.Getenv("GH_TOKEN")
		if !w.SignedIn {
			return fmt.Errorf("invalid username/password")
		}
		return nil
	}
	ref, ok := strings.CutPrefix(last, "docker://")
	if !ok || !w.SignedIn {
		return fmt.Errorf("unauthorized: %q", args)
	}
	switch strings.Join(args[:2], " ") {
	case "copy --preserve-digests":
		archive := strings.TrimPrefix(args[2], "oci-archive:")
		raw, err := inArchive(archive, "index.json")
		if err != nil {
			return err
		}
		var index struct{ Manifests []struct{ Digest string } }
		if err := json.Unmarshal(raw, &index); err != nil {
			return err
		}
		manifest, err := inArchive(archive, "blobs/"+strings.Replace(index.Manifests[0].Digest, ":", "/", 1))
		if err != nil {
			return err
		}
		w.Images[ref] = string(manifest)
		if w.Alters {
			w.Images[ref] += " "
		}
		return nil
	case "inspect --raw":
		manifest, ok := w.Images[ref]
		if !ok {
			return fmt.Errorf("manifest unknown")
		}
		_, err := io.WriteString(os.Stdout, manifest)
		return err
	}
	return fmt.Errorf("the stand-in for skopeo does not know %q", args)
}

func (w *world) curl(_ string, args []string) error {
	if args[len(args)-1] == "https://ghcr.io/token?service=ghcr.io&scope=repository:orbelle/satelle-2-worker:pull" {
		if w.Private {
			return fmt.Errorf("curl: (22) The requested URL returned error: 403")
		}
		return answer(map[string]string{"token": "for everybody"}, "")
	}
	for _, arg := range args {
		name, ok := strings.CutSuffix(strings.TrimPrefix(arg, "https://"), ".fly.dev/healthz")
		if !ok {
			continue
		}
		app := w.Apps[name]
		if app == nil {
			return fmt.Errorf("curl: (6) Could not resolve host: %s.fly.dev", name)
		}
		for _, m := range app.Machines {
			if h := after(args, "-H"); h == "" || h == "Fly-Force-Instance-Id: "+m.ID {
				if m.State != "started" {
					return fmt.Errorf("curl: (22) The requested URL returned error: 503")
				}
				return answer(map[string]string{"name": name, "version": "2.3.4", "commit": m.Commit, "machine": m.ID}, "")
			}
		}
	}
	return fmt.Errorf("the stand-in for curl does not know %q", args)
}

type stage struct {
	t          *testing.T
	dir, build string
	tag        string
	world      world
}

func packedImage(t *testing.T, kind string) (archive, manifest string) {
	t.Helper()
	image := "the manifest of " + kind
	manifest = digest([]byte(image))
	var all bytes.Buffer
	tarred := tar.NewWriter(&all)
	for _, f := range [][2]string{{"index.json", `{"manifests":[{"digest":"` + manifest + `"}]}`}, {"blobs/" + strings.Replace(manifest, ":", "/", 1), image}} {
		if err := tarred.WriteHeader(&tar.Header{Name: f[0], Mode: 0o600, Size: int64(len(f[1]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tarred, f[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarred.Close(); err != nil {
		t.Fatal(err)
	}
	return all.String(), manifest
}

func newStage(t *testing.T) *stage {
	t.Helper()
	s := &stage{t: t, dir: t.TempDir(), tag: "v2.3.4", world: world{Commit: strings.Repeat("ab12", 10), Tags: map[string]string{}, Releases: map[string]*standInRelease{}, Registry: map[string]string{}, Images: map[string]string{}, Fail: map[string]int{}, Apps: map[string]*standInApp{}}}
	s.build = filepath.Join(s.dir, "build")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"bin", "files", "build"} {
		if err := os.Mkdir(filepath.Join(s.dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range standIns {
		if err := os.Symlink(self, filepath.Join(s.dir, "bin", name)); err != nil {
			t.Fatal(err)
		}
	}
	sums := ""
	for _, name := range []string{"satelle-linux-amd64", "satelle-linux-arm64", "satelle-darwin-amd64", "satelle-darwin-arm64", "install.sh"} {
		s.write(name, "the file "+name)
		sums += strings.TrimPrefix(digest([]byte("the file "+name)), "sha256:") + "  " + name + "\n"
	}
	s.write("SHA256SUMS", sums)
	var images []map[string]string
	for _, kind := range []string{"server", "hub", "worker"} {
		archive := "satelle-2-" + kind + "-" + s.world.Commit + ".oci.tar"
		packed, manifest := packedImage(t, kind)
		s.write(archive, packed)
		images = append(images, map[string]string{"kind": kind, "archive": archive, "sha256": strings.TrimPrefix(digest([]byte(packed)), "sha256:"), "digest": manifest})
		if kind == "worker" {
			continue
		}
		s.world.Apps["satelle-2-"+kind] = &standInApp{Settings: kind, Machines: []*standInMachine{
			{ID: "m1" + kind, State: "started", Image: "registry.fly.io/satelle-2-" + kind + "@sha256:old", Commit: "old"},
			{ID: "m2" + kind, State: "stopped", Image: "registry.fly.io/satelle-2-" + kind + "@sha256:old", Commit: "old"},
		}}
	}
	record, err := json.Marshal(map[string]any{"commit": s.world.Commit, "version": s.tag, "images": images})
	if err != nil {
		t.Fatal(err)
	}
	s.write("release.json", string(record))
	return s
}

func (s *stage) write(name, content string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.build, name), []byte(content), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *stage) run(script string, args ...string) (string, error) {
	s.t.Helper()
	s.world.save(s.dir)
	token := "FLY_API_TOKEN="
	if script == "deploy" {
		token += "a-token"
	}
	script = strings.TrimSuffix(script, "-without-token")
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "..", "scripts", "release", script+".sh"), s.world.Commit}, args...)...)
	cmd.Env = append(os.Environ(), standInState+"="+s.dir, "PATH="+filepath.Join(s.dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_REPO=orbelle/satelle-2",
		"RELEASE_DIR="+s.build, "RELEASE_WAIT=0", "RELEASE_ATTEMPTS=3", "RELEASE_HEALTH_ATTEMPTS=5", "RELEASE_POLL_SECONDS=0", "GITHUB_ACTOR=ann", "GH_TOKEN="+registryToken, token)
	return s.finish(cmd)
}

func (s *stage) finish(cmd *exec.Cmd) (string, error) {
	s.t.Helper()
	out, runErr := cmd.CombinedOutput()
	raw, err := os.ReadFile(filepath.Join(s.dir, "world.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.world = world{}
	if err := json.Unmarshal(raw, &s.world); err != nil {
		s.t.Fatal(err)
	}
	return string(out), runErr
}

func (s *stage) calls(parts ...string) []string {
	s.t.Helper()
	f, err := os.Open(filepath.Join(s.dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if err != nil {
		s.t.Fatal(err)
	}
	var found []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(line, p) }) {
			found = append(found, line)
		}
	}
	return found
}

func (s *stage) forget() { _ = os.Remove(filepath.Join(s.dir, "calls")) }
