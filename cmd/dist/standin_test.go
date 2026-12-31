package main

import (
	"archive/tar"
	"bytes"
	"cmp"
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
	flyToken      = "the-token-of-the-app"
	flyRegistry   = "registry" + ".fly.io"
	flyApp        = "app-of-somebody"
	flyAddress    = "https://satelle.example"
	privateValue  = "ann@satelle.example"
)

type standInRelease struct {
	Draft, Latest bool
	Target, Notes string
	Assets        map[string]string
}

type standInPush struct{ Title, Status, Conclusion string }

type standInHealth struct {
	Version, Commit string
	Database        bool
}

type standInFly struct {
	App      string
	Address  string
	Org      string
	Settings map[string]any
	Machines []map[string]any
	Releases []string
	Health   map[string]standInHealth
	Changes  string
	Leaks    string
}

func (f *standInFly) machine(id string) map[string]any {
	for _, m := range f.Machines {
		if m["id"] == id {
			return m
		}
	}
	return nil
}

type world struct {
	Commit   string
	Tags     map[string]string
	Releases map[string]*standInRelease
	Pushes   []standInPush
	Ends     []string
	Images   map[string]string
	SignedIn string
	Alters   bool
	Private  bool
	Fail     map[string]int
	Fly      *standInFly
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
	err = map[string]func(*world, string, []string) error{"gh": (*world).gh, "docker": (*world).refuse, "flyctl": (*world).flyctl, "curl": (*world).curl, "skopeo": (*world).skopeo}[filepath.Base(os.Args[0])](&w, dir, os.Args[1:])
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

func keep(dir, tag, name string, data []byte) error {
	folder := filepath.Join(dir, "files", tag)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, name), data, 0o600)
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (w *world) gh(dir string, args []string) error {
	jq := after(args, "--jq")
	what := strings.Join(args[:2], " ")
	tag := ""
	if len(args) > 2 {
		tag = args[2]
	}
	if what == "release download" && strings.HasPrefix(tag, "-") {
		tag = ""
		for name, r := range w.Releases {
			if r.Latest && !r.Draft {
				tag = name
			}
		}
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
	case args[0] == "api" && strings.HasPrefix(args[1], "repos/orbelle/satelle-2/commits/tags/"):
		commit, ok := w.Tags[filepath.Base(args[1])]
		if !ok {
			return fmt.Errorf("HTTP 422: no commit found")
		}
		return answer(map[string]string{"sha": commit}, jq)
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
		w.Releases[tag] = &standInRelease{Draft: slices.Contains(args, "--draft"), Target: after(args, "--target"), Notes: after(args, "--notes"), Assets: map[string]string{}}
		return nil
	case what == "release upload":
		data, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		name := filepath.Base(args[3])
		held.Assets[name] = digest(data)
		return keep(dir, tag, name, data)
	case what == "release edit":
		if slices.Contains(args, "--draft=false") {
			held.Draft = false
			w.Tags[tag] = held.Target
		}
		if slices.Contains(args, "--notes") {
			held.Notes = after(args, "--notes")
		}
		if slices.Contains(args, "--latest") {
			for _, r := range w.Releases {
				r.Latest = r == held
			}
		}
		return nil
	case what == "release download":
		data, err := os.ReadFile(filepath.Join(dir, "files", tag, after(args, "--pattern")))
		if err != nil {
			return fmt.Errorf("no assets match the file pattern")
		}
		return os.WriteFile(cmp.Or(after(args, "--output"), after(args, "--pattern")), data, 0o600)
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
	}
	return fmt.Errorf("the stand-in for gh does not know %q", args)
}

func (w *world) refuse(_ string, args []string) error {
	return fmt.Errorf("a release needs no such program, and it was asked %q", args)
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
		token := map[string]string{"ghcr.io": os.Getenv("GH_TOKEN"), flyRegistry: os.Getenv("FLY_API_TOKEN")}[args[1]]
		if err != nil || token == "" || !slices.Contains(args, "--password-stdin") || strings.TrimSpace(string(word)) != token {
			return fmt.Errorf("invalid username/password")
		}
		w.SignedIn = args[1]
		return nil
	}
	ref, ok := strings.CutPrefix(last, "docker://")
	if !ok || w.SignedIn == "" || !strings.HasPrefix(ref, w.SignedIn+"/") {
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
	if w.Fly != nil && args[len(args)-1] == w.Fly.Address+"/healthz" {
		id := strings.TrimPrefix(after(args, "-H"), "Fly-Force-Instance-Id: ")
		m := w.Fly.machine(id)
		if m == nil || m["state"] != "started" {
			return fmt.Errorf("curl: (22) The requested URL returned error: 502")
		}
		image := m["config"].(map[string]any)["image"].(string)
		h := w.Fly.Health[image[strings.Index(image, "@")+1:]]
		if err := answer(map[string]any{"version": h.Version, "commit": h.Commit, "machine": id, "database": h.Database}, ""); err != nil {
			return err
		}
		if !h.Database {
			return fmt.Errorf("curl: (22) The requested URL returned error: 503")
		}
		return nil
	}
	return fmt.Errorf("the stand-in for curl does not know %q", args)
}

func (w *world) flyctl(dir string, args []string) error {
	f := w.Fly
	if f == nil {
		return w.refuse(dir, args)
	}
	if os.Getenv("FLY_API_TOKEN") != flyToken {
		return fmt.Errorf("unauthorized")
	}
	if here, err := os.ReadDir("."); err != nil || len(here) != 0 {
		return fmt.Errorf("a configuration could be taken from this folder: %v %v", here, err)
	}
	call := strings.Join(args, " ")
	if f.Leaks != "" && strings.HasPrefix(call, f.Leaks) {
		fmt.Println(flyToken, privateValue)
		return fmt.Errorf("%s %s", flyToken, privateValue)
	}
	of := " --app " + f.App
	switch {
	case call == "status"+of+" --json":
		return answer(map[string]any{"Name": f.App, "Organization": map[string]string{"Slug": f.Org}}, "")
	case call == "machines list"+of+" --json":
		return answer(f.Machines, "")
	case call == "config show"+of:
		return answer(f.Settings, "")
	case args[0] == "machine" && len(args) == 5 && f.machine(args[2]) != nil && strings.HasSuffix(call, of):
		m := f.machine(args[2])
		was, is := "stopped", "started"
		if args[1] == "stop" {
			was, is = is, was
		} else if args[1] != "start" {
			break
		}
		if m["state"] != was {
			return fmt.Errorf("machine %s is %s", args[2], m["state"])
		}
		m["state"] = is
		return nil
	case args[0] == "deploy":
		return f.deploy(call, after(args, "--image"), after(args, "--only-machines"), w.Images)
	}
	return fmt.Errorf("the stand-in for flyctl does not know %q", args)
}

func (f *standInFly) deploy(call, image, id string, images map[string]string) error {
	m := f.machine(id)
	repo, sum, _ := strings.Cut(image, "@")
	held := false
	for ref, manifest := range images {
		held = held || strings.HasPrefix(ref, repo+":") && digest([]byte(manifest)) == sum
	}
	want := "deploy --app " + f.App + " --image " + image + " --only-machines " + id + " --update-only --ha=false --deploy-retries 0 --yes"
	if call != want || m == nil || !held || repo != flyRegistry+"/"+f.App {
		return fmt.Errorf("this is no deployment of one machine to an image that is there: %q", call)
	}
	f.Releases = append(f.Releases, image)
	f.Settings["build"] = map[string]any{"image": image}
	config := m["config"].(map[string]any)
	config["image"] = image
	config["metadata"] = map[string]any{"fly_process_group": "app", "fly_flyctl_version": "0.5.39", "fly_release_id": image,
		"fly_release_version": fmt.Sprint(len(f.Releases)), "fly_flyctl_deploy_update_id": fmt.Sprint("update ", len(f.Releases))}
	switch f.Changes {
	case "a machine is new":
		f.Machines = append(f.Machines, flyMachine("m3", "started", image))
	case "a machine is gone":
		f.Machines = slices.DeleteFunc(f.Machines, func(m map[string]any) bool { return m["id"] == "m1" })
	case "the size":
		config["guest"].(map[string]any)["cpus"] = 8
	case "the region":
		m["region"] = "private-region"
	case "a setting of a machine":
		config["env"].(map[string]any)["OWNER"] = "bob@satelle.example"
	case "a setting of the app":
		f.Settings["env"].(map[string]any)["OWNER"] = "bob@satelle.example"
	}
	return nil
}

func flyMachine(id, state, image string) map[string]any {
	return map[string]any{"id": id, "state": state, "region": "sin", "host_status": "ok", "config": map[string]any{
		"image": image, "guest": map[string]any{"cpu_kind": "shared", "cpus": 4, "memory_mb": 1024}, "env": map[string]any{"OWNER": privateValue},
		"metadata": map[string]any{"fly_process_group": "app", "fly_release_id": "before", "fly_release_version": "1", "fly_flyctl_version": "0.5.38"},
	}}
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
	s := &stage{t: t, dir: t.TempDir(), tag: "v2.3.4", world: world{Commit: strings.Repeat("ab12", 10), Tags: map[string]string{}, Releases: map[string]*standInRelease{}, Images: map[string]string{}, Fail: map[string]int{}}}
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
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "..", "scripts", "release", script+".sh"), s.world.Commit}, args...)...)
	cmd.Env = append(os.Environ(), standInState+"="+s.dir, "PATH="+filepath.Join(s.dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_REPO=orbelle/satelle-2",
		"RELEASE_DIR="+s.build, "RELEASE_WAIT=0", "RELEASE_ATTEMPTS=3", "RELEASE_POLL_SECONDS=0", "GITHUB_ACTOR=ann", "GH_TOKEN="+registryToken, "FLY_API_TOKEN=")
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
