package integration

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/release"
)

func TestAC3AC7AHostThatFollowsComesToTheReleaseOfThePrime(t *testing.T) {
	t.Parallel()
	followsThePrime(t, (*installed).serve)
}

func TestAC6TheServiceOfAHostThatFollowsComesToTheReleaseOfThePrime(t *testing.T) {
	t.Parallel()
	followsThePrime(t, (*installed).service)
}

func followsThePrime(t *testing.T, works func(*installed) *program) {
	t.Helper()
	assets := fixtureRelease(t)
	shelf := serveRelease(t, assets)
	from := "SATELLE_RELEASE_BASE=" + shelf.URL + "/releases"
	asset := release.Asset(fixturePlatform(t))
	prime := install(t)
	server, b := prime.signInService()
	at := filepath.Join(prime.bin, "satelle")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, readBytes(t, filepath.Join(assets.dir, asset)), 0o755); err != nil {
		t.Fatal(err)
	}
	prime.env = append(prime.env, from)
	prime.makeFactory()
	config := filepath.Join(prime.factory, ".satelle", "satelle.toml")
	writeFile(t, config, strings.Replace(mustRead(t, config), "[machine]\n", "[machine]\nfollow_prime = true\n", 1))
	git(t, prime.factory, "commit", "-q", "--all", "-m", "Follow")
	prime.ok("apply")
	prime.login(server, b)
	prime.ok("join")
	prime.serve()
	prime.until("the first host is prime", func() bool { h, found := prime.prime(); return found && h.This })

	other := prime.another()
	other.env = append(other.env, from)
	old := stampedProgram(t, "2.0.1")
	before := readBytes(t, old)
	other.bin = filepath.Dir(old)
	other.login(server, b)
	other.ok("join")
	serving := works(other)
	runs := func(i *installed) (lines []string) {
		hosts := i.status().Joined.Hosts
		for _, h := range hosts {
			lines = append(lines, h.Compared(hosts).Program)
		}
		return lines
	}
	for _, i := range []*installed{prime, other} {
		i.until("both run the release of the prime", func() bool { return slices.Equal(runs(i), []string{assets.line, assets.line}) })
	}
	if got := other.ok("version"); got != assets.line {
		t.Errorf("AC3: the program says that it is %s", got)
	}
	if !bytes.Equal(readBytes(t, old+".prev"), before) || len(filesOf(t, other.bin)) != 2 {
		t.Error("AC3: the program before is not kept, or something is left")
	}
	if serving.cmd.ProcessState != nil || !strings.Contains(serving.log.String(), "serve goes on as "+assets.line) {
		t.Errorf("AC3: serve did not go on in its process:\n%s", serving.log.String())
	}
	prime.story("one")
	other.until("the prime is still prime", func() bool { h, found := other.prime(); return found && !h.This && h.Signed == cloud.ByPerson })
	path := "/releases/download/v" + assets.version + "/"
	if got := shelf.asked(); !slices.Equal(got, []string{path + release.Sums, path + asset}) {
		t.Errorf("AC7: the releases were asked %v", got)
	}
}
