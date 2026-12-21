package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const infraRevision = "e050b648443dc4fd856dc9d39eb5c327339e9155"

var infraPinned = map[string]string{
	"scripts/lib.sh":            "ee4f7dc2f38cffbd37de9317cb1308fef567bf05461ebb1e01cc4a09a577f6c5",
	"scripts/release-deploy.sh": "6388ca8365544978c8268fbb55a429fa215e2b23092cc2d287cc16feeb003c7c",
}

const infraServerToml = `app = "satelle-2-server"
primary_region = "sin"

[env]
SATELLE_SERVER_BASE_URL = "https://server.example.invalid"
SATELLE_SERVER_OIDC_ISSUER = "https://issuer.example.invalid"
SATELLE_SERVER_OIDC_CLIENT_ID = "fixture-client"
SATELLE_SERVER_OIDC_NAMESPACE = "fixture"
SATELLE_SERVER_OWNER_EMAIL = "owner@example.invalid"
SATELLE_SERVER_OWNER_PRINCIPAL = "owner"
SATELLE_SERVER_FACTORY = "fixture-factory"
`

const infraSiteToml = `app = "satelle-2-site"
primary_region = "sin"

[env]
SATELLE_SITE_SERVER_URL = "https://server.example.invalid"

[deploy]
strategy = "rolling"
`

type infraHost struct {
	t    *testing.T
	root string
}

func newInfraHost(t *testing.T) *infraHost {
	t.Helper()
	pinned := filepath.Join(repoRoot(t), "integration", "testdata", "satelle-2-infra")
	if got := strings.TrimSpace(string(readBytes(t, filepath.Join(pinned, "REVISION")))); got != infraRevision {
		t.Fatalf("AC2: the pinned satelle-2-infra copy names revision %q, want %s", got, infraRevision)
	}
	h := &infraHost{t: t, root: filepath.Join(t.TempDir(), "satelle-2-infra")}
	for rel, sum := range infraPinned {
		src := filepath.Join(pinned, filepath.FromSlash(rel))
		if got := fileSHA256(t, src); got != sum {
			t.Fatalf("AC2: %s has sha256 %s, not %s as satelle-2-infra holds it at %s", rel, got, sum, infraRevision)
		}
		dst := filepath.Join(h.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, readBytes(t, src), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(h.root, "fly", "org"), "satelle-2\n")
	writeFile(t, filepath.Join(h.root, "fly", "allow-list"), "satelle-2-server\nsatelle-2-site site\n")
	writeFile(t, filepath.Join(h.root, "fly", "regions"), "sin\n")
	writeFile(t, filepath.Join(h.root, "fly", "apps", "satelle-2-server", "fly.toml"), infraServerToml)
	writeFile(t, filepath.Join(h.root, "fly", "apps", "satelle-2-site", "fly.toml"), infraSiteToml)
	return h
}

func (h *infraHost) dryRun(dir string) releaseRun {
	h.t.Helper()
	home := h.t.TempDir()
	cmd := exec.Command("sh", filepath.Join(h.root, "scripts", "release-deploy.sh"), "--dry-run", dir)
	cmd.Dir = h.root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		h.t.Fatalf("release-deploy.sh: %v", err)
	}
	return releaseRun{code: code, stdout: out.String(), stderr: errb.String()}
}

func copyRelease(t *testing.T, from string) string {
	t.Helper()
	to := t.TempDir()
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.WriteFile(filepath.Join(to, e.Name()), readBytes(t, filepath.Join(from, e.Name())), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return to
}

func TestSto_90526904AC1AC2AC3TheReleaseRecordIsTheOneReleaseDeployReads(t *testing.T) {
	x := newTrainHost(t)
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC1: build failed: %s %s", r.stdout, r.stderr)
	}
	images := x.dir
	if _, err := os.Stat(filepath.Join(images, "satelle-2-release.json")); !os.IsNotExist(err) {
		t.Errorf("AC1: build still writes satelle-2-release.json (%v)", err)
	}
	var record map[string]any
	if err := json.Unmarshal(readBytes(t, filepath.Join(images, "release.json")), &record); err != nil {
		t.Fatalf("AC1: release.json is not JSON: %v", err)
	}
	if c, _ := record["commit"].(string); c != x.commit || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(c) {
		t.Errorf("AC1: release.json names commit %v, want %s", record["commit"], x.commit)
	}
	if v, _ := record["version"].(string); v != "v2.2.7" {
		t.Errorf("AC1: release.json names version %v, want v2.2.7", record["version"])
	}
	list, _ := record["images"].([]any)
	if len(list) != 2 {
		t.Fatalf("AC1: release.json names %d images, want 2", len(list))
	}
	for i, want := range []struct{ kind, app string }{{"server", "satelle-2-server"}, {"site", "satelle-2-site"}} {
		img, _ := list[i].(map[string]any)
		archive, _ := img["archive"].(string)
		if img["kind"] != want.kind || archive != want.app+"-"+x.commit+".oci.tar" {
			t.Errorf("AC1: release.json image %d is %v, want kind %s and archive %s-%s.oci.tar", i, img, want.kind, want.app, x.commit)
			continue
		}
		if got := fileSHA256(t, filepath.Join(images, archive)); img["sha256"] != got {
			t.Errorf("AC1: release.json gives %s the sha256 %v, the archive has %s", archive, img["sha256"], got)
		}
	}

	infra := newInfraHost(t)
	r := infra.dryRun(images)
	if r.code != 0 {
		t.Fatalf("AC2: release-deploy.sh --dry-run refused the record build.sh wrote: %s%s", r.stdout, r.stderr)
	}
	for _, want := range []string{"record   v2.2.7 at commit " + x.commit, "dry run: nothing pushed or deployed"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("AC2: release-deploy.sh --dry-run printed no %q:\n%s", want, r.stdout)
		}
	}
	for i, app := range []string{"satelle-2-server", "satelle-2-site"} {
		img := list[i].(map[string]any)
		want := "verify   " + app + ": " + img["archive"].(string) + " sha256 " + img["sha256"].(string) + ", as the record names"
		if !strings.Contains(r.stdout, want) {
			t.Errorf("AC2: release-deploy.sh did not verify the %s archive (%q):\n%s", app, want, r.stdout)
		}
	}

	type missing struct {
		name  string
		image int
		field string
	}
	cases := []missing{{"commit", -1, "commit"}, {"version", -1, "version"}, {"images", -1, "images"}}
	for i, kind := range []string{"server", "site"} {
		for _, field := range []string{"kind", "archive", "sha256"} {
			cases = append(cases, missing{kind + " " + field, i, field})
		}
	}
	for _, c := range cases {
		t.Run("AC3 "+c.name, func(t *testing.T) {
			dir := copyRelease(t, images)
			var rec map[string]any
			if err := json.Unmarshal(readBytes(t, filepath.Join(dir, "release.json")), &rec); err != nil {
				t.Fatal(err)
			}
			if c.image < 0 {
				delete(rec, c.field)
			} else {
				delete(rec["images"].([]any)[c.image].(map[string]any), c.field)
			}
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "release.json"), raw, 0o644); err != nil {
				t.Fatal(err)
			}
			r := infra.dryRun(dir)
			if r.code == 0 {
				t.Fatalf("AC3: release-deploy.sh accepted a record with no %s:\n%s", c.name, r.stdout)
			}
			for _, want := range []string{"release-deploy.sh: refused: release.json", c.field, "nothing was pushed or deployed"} {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("AC3: the refusal of a record with no %s lacks %q: %s", c.name, want, r.stderr)
				}
			}
			if strings.Contains(r.stdout, "verify   ") {
				t.Errorf("AC3: release-deploy.sh verified an archive of a record with no %s:\n%s", c.name, r.stdout)
			}
		})
	}
}

func TestSto_fbeba1e1AC2ReleaseDeployAcceptsTheRecordOfABuildThatPushedNothing(t *testing.T) {
	x := newTrainHost(t)
	if r := x.run("build"); r.code != 0 {
		t.Fatalf("AC2: build failed: %s %s", r.stdout, r.stderr)
	}
	x.requireUnpushedRecord("AC2")
	r := newInfraHost(t).dryRun(x.dir)
	if r.code != 0 {
		t.Fatalf("AC2: release-deploy.sh --dry-run refused the record of a build that pushed nothing: %s%s", r.stdout, r.stderr)
	}
	rec := x.record()
	for _, want := range []string{"record   v2.2.7 at commit " + x.commit, "dry run: nothing pushed or deployed"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("AC2: release-deploy.sh --dry-run printed no %q:\n%s", want, r.stdout)
		}
	}
	for _, img := range rec.Images {
		want := "verify   " + img.App + ": " + img.Archive + " sha256 " + img.SHA256 + ", as the record names"
		if !strings.Contains(r.stdout, want) {
			t.Errorf("AC2: release-deploy.sh did not verify the %s archive (%q):\n%s", img.App, want, r.stdout)
		}
	}
}
