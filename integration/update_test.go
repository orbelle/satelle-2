package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func stampedProgram(t *testing.T, version string) string {
	t.Helper()
	path := filepath.Join(testutil.TempDir(t), "satelle")
	build := toolchainCommand("go", "build", "-ldflags", release.LDFlags(version, "0123abcd"), "-o", path, "./cmd/satelle")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return path
}

func filesOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		files[e.Name()] = mustRead(t, filepath.Join(dir, e.Name()))
	}
	return files
}

func updating(t *testing.T, program, base string) (string, error) {
	t.Helper()
	cmd := fixtureCommand(t, program, "update")
	cmd.Env = commandEnv(t, "SATELLE_RELEASE_BASE="+base)
	cmd.Dir = testutil.TempDir(t)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestAC1UpdateTakesTheNewestReleaseAndKeepsTheOneBefore(t *testing.T) {
	t.Parallel()
	assets := fixtureRelease(t)
	writeFile(t, filepath.Join(assets.dir, "release.json"), `{"commit": "0123abcd", "version": "v`+assets.version+`", "images": []}`)
	base := serveRelease(t, assets).URL + "/releases"
	old := stampedProgram(t, "2.0.1")
	before := readBytes(t, old)
	dir := filepath.Dir(old)
	program := filepath.Join(dir, "satelle-2")
	if err := os.Rename(old, program); err != nil {
		t.Fatal(err)
	}
	signIn := filepath.Join(commandRoot(t), "env", "home", ".config", "satelle", "sign-ins", "one.json")
	writeFile(t, signIn, `{"server": "https://nowhere.invalid"}`)

	out, err := updating(t, program, base)
	if err != nil || !strings.Contains(out, program+" is now satelle "+assets.version) || !strings.Contains(out, program+".prev") {
		t.Fatalf("AC1: update: %v\n%s", err, out)
	}
	if got, err := fixtureCommand(t, program, "version").Output(); err != nil || strings.TrimSpace(string(got)) != assets.line {
		t.Errorf("AC1: the program says it is %q, %v", got, err)
	}
	if !bytes.Equal(readBytes(t, program+".prev"), before) {
		t.Error("AC1: the program before is not kept")
	}
	if got := mustRead(t, signIn); got != `{"server": "https://nowhere.invalid"}` {
		t.Errorf("AC1: the sign-in is now %s", got)
	}
	files := filesOf(t, dir)
	if len(files) != 2 {
		t.Errorf("AC1: the directory holds %d files", len(files))
	}
	out, err = updating(t, program, base)
	if err != nil || !strings.Contains(out, "nothing is newer than this satelle "+assets.version) {
		t.Errorf("AC1: a second update: %v\n%s", err, out)
	}
	sameFiles(t, dir, files)
}

func sameFiles(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	after := filesOf(t, dir)
	for name, data := range before {
		if after[name] != data {
			t.Errorf("AC1: %s is changed", name)
		}
	}
	if len(after) != len(before) {
		t.Errorf("AC1: the directory holds %d files and not %d", len(after), len(before))
	}
}

func TestAC1AnUpdateThatFailsItsCheckChangesNothing(t *testing.T) {
	t.Parallel()
	assets := fixtureRelease(t)
	asset := release.Asset(fixturePlatform(t))
	writeFile(t, filepath.Join(assets.dir, "release.json"), `{"version": "v`+assets.version+`"}`)
	program := stampedProgram(t, "2.0.1")
	dir := filepath.Dir(program)
	writeFile(t, program+".prev", "the one before that")
	before := filesOf(t, dir)
	for _, c := range []struct {
		name, prefix, want string
		change             func()
	}{
		{"a tampered file", "/tampered", "the checksum of " + asset, func() {}},
		{"a missing sum", "", "SHA256SUMS has no entry for " + asset, func() { writeFile(t, filepath.Join(assets.dir, release.Sums), "0123  install.sh\n") }},
		{"a failed download", "", "404", func() { os.Remove(filepath.Join(assets.dir, release.Sums)) }},
	} {
		c.change()
		out, err := updating(t, program, serveRelease(t, assets).URL+c.prefix+"/releases")
		if err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, "nothing is changed") {
			t.Errorf("AC1: %s: %v\n%s", c.name, err, out)
		}
		sameFiles(t, dir, before)
	}
}

func TestAC5ThePrimeKeepsItsRoleWhileItChangesItsProgram(t *testing.T) {
	t.Parallel()
	prime := install(t)
	server, b := prime.signInService()
	prime.makeFactory()
	other := prime.another()
	other.bin = t.TempDir()
	if err := os.Link(filepath.Join(prime.bin, "satelle"), filepath.Join(other.bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`this host is prime under number \d+`)
	prime.login(server, b)
	prime.ok("join")
	first := prime.serve()
	prime.until("the first host is prime", func() bool { return named.MatchString(first.log.String()) })
	other.login(server, b)
	other.ok("join")
	second := other.serve()
	other.until("the other stands by", func() bool { return strings.Contains(second.log.String(), "and this host stands by") })
	prime.story("one")

	if err := os.Rename(stampedProgram(t, "2.9.9"), filepath.Join(prime.bin, "satelle")); err != nil {
		t.Fatal(err)
	}
	prime.until("the new program is prime", func() bool { return len(named.FindAllString(first.log.String(), -1)) == 2 })
	if said := named.FindAllString(first.log.String(), -1); said[0] != said[1] {
		t.Errorf("AC5: the prime took the role again: %v", said)
	}
	if at := prime.finding("serve"); !at.Works || at.What != "serve" {
		t.Errorf("AC5: serve runs another program: %+v", at)
	}
	prime.story("two")
	if said := second.log.String(); named.MatchString(said) || strings.Contains(said, "no host is prime") {
		t.Errorf("AC5: the other host says\n%s", said)
	}
}
