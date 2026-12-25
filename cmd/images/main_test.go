package main

import (
	"archive/tar"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/imagetest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const commit = "26cf1cd3d4b095a942cb52b327a9465dab04ef43"

func built(t *testing.T, a *imagetest.Archive, kinds ...string) (out string, err error) {
	t.Helper()
	dir := t.TempDir()
	o := options{description: filepath.Join(dir, "images.toml"), programs: filepath.Join(dir, "programs"), out: filepath.Join(dir, "out"), cache: filepath.Join(dir, "cache"),
		commit: commit, version: "2.3.206", arch: a.Arch, created: time.Unix(1766650000, 0), kinds: kinds}
	for _, folder := range []string{o.programs, o.out} {
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"satelle", "satelle-server", "satelle-hub"} {
		if err := os.WriteFile(filepath.Join(o.programs, name), []byte("the program "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.Describe(t, filepath.Join("..", "..", "images.toml"), o.description)
	return o.out, build(t.Context(), o)
}

func builtImage(t *testing.T, a *imagetest.Archive, kind string) imagetest.Image {
	t.Helper()
	out, err := built(t, a, kind)
	if err != nil {
		t.Fatal(err)
	}
	return imagetest.Read(t, filepath.Join(out, "satelle-2-"+kind+"-"+commit+".oci.tar"))
}

func TestEachImageStartsWithItsUserEnvironmentFolderCommandPortsAndLabels(t *testing.T) {
	t.Parallel()
	out, err := built(t, imagetest.New(t, "amd64"), "server", "hub", "worker")
	if err != nil {
		t.Fatal(err)
	}
	service := func(program string) (want imagetest.Image) {
		want.Config.User, want.Config.WorkingDir = "10001:10001", "/"
		want.Config.ExposedPorts = map[string]struct{}{"8080/tcp": {}}
		want.Config.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
		want.Config.Entrypoint = []string{program, "serve"}
		want.Config.Cmd = []string{"--behind-proxy", "--addr", "private:8080", "--metrics-addr", "private:9091"}
		return want
	}
	var worker imagetest.Image
	worker.Config.User, worker.Config.WorkingDir = "10001:10001", "/home/satelle"
	worker.Config.Env = []string{"PATH=/home/satelle/.local/bin:/usr/local/bin:/usr/bin:/bin", "HOME=/home/satelle", "SATELLE_FACTORY=/home/satelle/work/factory"}
	worker.Config.Entrypoint = []string{"/usr/bin/tini", "--", "/home/satelle/.local/bin/satelle", "worker", "--start"}
	worker.Config.Labels = map[string]string{"org.opencontainers.image.revision": commit, "org.opencontainers.image.version": "2.3.206"}
	for kind, want := range map[string]imagetest.Image{"server": service("/satelle-server"), "hub": service("/satelle-hub"), "worker": worker} {
		got := imagetest.Read(t, filepath.Join(out, "satelle-2-"+kind+"-"+commit+".oci.tar"))
		if !reflect.DeepEqual(got.Config, want.Config) {
			t.Errorf("the image %s starts with\n%+v, not\n%+v", kind, got.Config, want.Config)
		}
		if got.Tag != "satelle-2-"+kind+":"+commit {
			t.Errorf("the image %s is loaded as %s", kind, got.Tag)
		}
	}
}

func TestTheServicesImagesHoldOnlyTheirProgramTheRootsAndTheServerAnEmptyTmp(t *testing.T) {
	t.Parallel()
	a := imagetest.New(t, "amd64")
	out, err := built(t, a, "server", "hub")
	if err != nil {
		t.Fatal(err)
	}
	roots := a.Packages[0].Files[0].Text + a.Packages[0].Files[1].Text
	for kind, more := range map[string][]imagetest.File{"server": {{Kind: tar.TypeDir, Name: "tmp", Mode: 0o1777}}, "hub": nil} {
		want := map[string]imagetest.File{}
		for _, f := range append(more, imagetest.Folder("etc"), imagetest.Folder("etc/ssl"), imagetest.Folder("etc/ssl/certs"),
			imagetest.Text("etc/ssl/certs/ca-certificates.crt", roots), imagetest.Program("satelle-"+kind, "the program satelle-"+kind)) {
			want[f.Name] = f
		}
		if got := imagetest.Read(t, filepath.Join(out, "satelle-2-"+kind+"-"+commit+".oci.tar")).Files; !maps.Equal(got, want) {
			t.Errorf("the image %s holds\n%v, not\n%v", kind, got, want)
		}
	}
}

func TestTheWorkerIsAUserWithAHomeAndItsProgram(t *testing.T) {
	t.Parallel()
	files := builtImage(t, imagetest.New(t, "amd64"), "worker").Files
	for name, line := range map[string]string{"etc/passwd": "satelle:x:10001:10001::/home/satelle:/bin/bash", "etc/group": "satelle:x:10001:", "etc/shadow": "satelle:!:20447:0:99999:7:::"} {
		if lines := strings.Split(strings.TrimSpace(files[name].Text), "\n"); len(lines) != 2 || lines[1] != line {
			t.Errorf("%s holds %q", name, lines)
		}
	}
	if shadow := files["etc/shadow"]; shadow.Mode != 0o640 || shadow.GID != 42 {
		t.Errorf("the passwords can be read as %o by the group %d", shadow.Mode, shadow.GID)
	}
	var held []string
	for name, f := range files {
		if strings.HasPrefix(name, "home/satelle") {
			held = append(held, name)
			if f.UID != 10001 || f.GID != 10001 {
				t.Errorf("%s belongs to %d:%d", name, f.UID, f.GID)
			}
		}
	}
	slices.Sort(held)
	if want := []string{"home/satelle", "home/satelle/.local", "home/satelle/.local/bin", "home/satelle/.local/bin/satelle", "home/satelle/.profile"}; !slices.Equal(held, want) {
		t.Errorf("the home holds %q", held)
	}
	if program := files["home/satelle/.local/bin/satelle"]; program.Mode != 0o755 || program.Text != "the program satelle" {
		t.Errorf("the program is %+v", program)
	}
}

func TestAC5TheGitTokenGoesOnlyToTheHostOfTheFactoryOverHttps(t *testing.T) {
	t.Parallel()
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, []byte(builtImage(t, imagetest.New(t, "amd64"), "worker").Files["etc/gitconfig"].Text), 0o600); err != nil {
		t.Fatal(err)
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
		ask := exec.Command("git", "credential", "fill")
		ask.Dir = t.TempDir()
		ask.Env = append(testutil.ToolchainEnv(), "GIT_CONFIG_GLOBAL="+config, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
			"SATELLE_FACTORY_URL="+c.factory, "SATELLE_GIT_TOKEN=the-token")
		ask.Stdin = strings.NewReader("protocol=" + c.protocol + "\nhost=" + c.host + "\n\n")
		out, err := ask.CombinedOutput()
		if given := strings.Contains(string(out), "password=the-token\n"); given != c.given || given != (err == nil) {
			t.Errorf("AC5: for the factory %s, %s://%s is given the token: %t (%v)\n%s", c.factory, c.protocol, c.host, given, err, out)
		}
	}
}
