package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/release"
)

const dockerStandIn = `#!/bin/sh
set -eu
echo "$*" >>"$DOCKER_CALLS"
case $1 in
build)
	case $* in
	*satelle-hub.Dockerfile*)
		for src; do :; done
		cd "$src" && go build -o "$DOCKER_CALLS.hub" ./cmd/satelle-hub
		;;
	esac
	;;
run)
	[ "$2 $3 $4 $5 $6" = "--rm --platform linux/amd64 --entrypoint /satelle-hub" ]
	case $7 in satelle-2-hub:*) ;; *) exit 1 ;; esac
	shift 7
	exec "$DOCKER_CALLS.hub" "$@"
	;;
save)
	dir=$(mktemp -d)
	echo "$4" >"$dir/index.json"
	tar -cf "$3" -C "$dir" index.json
	;;
*) exit 1 ;;
esac
`

func TestAC2AC9AReleaseIsBuiltInOneDirectoryAndInstalledIntoANewHome(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := copyRepoTree(repoRoot(t), src); err != nil {
		t.Fatal(err)
	}
	git(t, src, "checkout", "-q", "-b", "released")
	land(t, src, "landing 1")
	commit := land(t, src, "landing 2")
	version := publishedLine + ".2"

	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	if err := writeLocked(filepath.Join(bin, "docker"), []byte(dockerStandIn), 0o755); err != nil {
		t.Fatal(err)
	}
	built := builtRelease{dir: filepath.Join(t.TempDir(), "release"), version: version, line: "satelle " + version + " commit " + commit + " release"}
	build := func() string {
		t.Helper()
		cmd := exec.Command("sh", filepath.Join(src, "scripts", "release", "build.sh"), commit)
		cmd.Env = toolchainEnv("PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "DOCKER_CALLS="+calls, "RELEASE_DIR="+built.dir, "RELEASE_BRANCH=released")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("AC2: build.sh: %v\n%s", err, out)
		}
		return string(out)
	}
	build()

	want := []string{"SHA256SUMS", "install.sh", "release.json", "satelle-darwin-amd64", "satelle-darwin-arm64", "satelle-linux-amd64", "satelle-linux-arm64"}
	var record struct {
		Commit, Version string
		Schema          int
		Images          []struct{ Kind, Archive, SHA256 string }
	}
	if err := json.Unmarshal(readBytes(t, filepath.Join(built.dir, "release.json")), &record); err != nil {
		t.Fatal(err)
	}
	if record.Commit != commit || record.Version != "v"+version || len(record.Images) != 3 {
		t.Fatalf("AC2: the record is %+v, not of v%s at %s", record, version, commit)
	}
	if record.Schema != len(store.Schema) {
		t.Errorf("AC3 of the schema: the record names version %d, and the programs know %d", record.Schema, len(store.Schema))
	}
	docker := mustRead(t, calls)
	for i, kind := range []string{"hub", "server", "site"} {
		image := record.Images[i]
		sum := fmt.Sprintf("%x", sha256.Sum256(readBytes(t, filepath.Join(built.dir, image.Archive))))
		if image.Kind != kind || image.SHA256 != sum {
			t.Errorf("AC2: the record names %+v for %s, whose sha256 is %s", image, kind, sum)
		}
		want = append(want, image.Archive)
		if step := "satelle-" + kind + ".Dockerfile --build-arg COMMIT=" + commit + " --build-arg VERSION=" + version + " "; !strings.Contains(docker, step) {
			t.Errorf("AC2: docker did not build %q:\n%s", step, docker)
		}
	}
	entries, err := os.ReadDir(built.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("AC2: the directory holds %q, not %q", names, want)
	}
	if out := build(); !strings.Contains(out, "is already built") || mustRead(t, calls) != docker {
		t.Errorf("AC2: a second run built again:\n%s", out)
	}

	fixturePlatform(t)
	srv := serveRelease(t, built)
	host := newInstallHost(t)
	if out, err := host.install(built, "SATELLE_RELEASE_BASE="+srv.URL+"/releases"); err != nil {
		t.Fatalf("AC9: install.sh: %v\n%s", err, out)
	}
	got, err := fixtureCommand(t, filepath.Join(host.home, ".local", "bin", "satelle"), "version").Output()
	if err != nil || strings.TrimSpace(string(got)) != built.line {
		t.Errorf("AC9: satelle version says %q (%v), not %q", got, err, built.line)
	}
	if asset := release.Asset(fixturePlatform(t)); !slices.Contains(srv.asked(), "/releases/latest/download/"+asset) {
		t.Errorf("AC9: %s was not downloaded: %q", asset, srv.asked())
	}
}
