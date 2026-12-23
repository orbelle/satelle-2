package integration

import (
	"html"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/web/assets"
)

var (
	shownCommand   = regexp.MustCompile(`(?s)<pre><code id="([a-z]+)">(.*?)</code></pre>`)
	madeID         = regexp.MustCompile(`\b[a-z]+_[0-9a-f]{8}\b`)
	markup         = regexp.MustCompile(`<[^>]*>`)
	codeOnAPage    = regexp.MustCompile(`(?s)<code[^>]*>(.*?)</code>`)
	satelleCommand = regexp.MustCompile(`^satelle [a-z]+( new| ls)?`)
)

func commandsOf(page *browsertest.Page) map[string]string {
	found := map[string]string{}
	for _, m := range shownCommand.FindAllStringSubmatch(page.Body, -1) {
		found[m[1]] = html.UnescapeString(m[2])
	}
	return found
}

func evened(line string) string {
	return madeID.ReplaceAllString(strings.Join(strings.Fields(line), " "), "ID")
}

func TestEachCommandOfTheInstallPageWorksAC2(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.db = cloudtest.Empty(t)
	_, server := i.services(oidctest.New(t, "satelle", "provider-secret-1"))
	server.start()
	server.healthy()
	b := browsertest.New(t, nil)
	page := b.Open(server.url + "/install")
	if page.Status != http.StatusOK {
		t.Fatalf("AC2: /install answers %d", page.Status)
	}
	commands := commandsOf(page)
	shell := func(dir, script string) (string, error) {
		cmd := fixtureCommand(t, "sh", "-c", script)
		cmd.Env = append(cmd.Env, "PATH="+i.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	first := []string{"init", "workflow", "scripts", "apply", "raise"}
	script := "set -e\n"
	for _, name := range first {
		if commands[name] == "" {
			t.Fatalf("AC2: the page has no commands %s:\n%s", name, page.Body)
		}
		script += commands[name] + "\n"
	}
	raised, err := shell(i.home, script)
	if err != nil {
		t.Fatalf("AC2: the commands %v: %v\n%s", first, err, raised)
	}
	i.factory = filepath.Join(i.home, "hello")
	serve := fixtureCommand(t, "sh", "-c", "exec "+commands["serve"])
	serve.Env = append(serve.Env, "PATH="+i.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	serve.Dir = i.factory
	work := i.start(serve)
	i.until("the first story is done", func() bool {
		return regexp.MustCompile(`sto_[0-9a-f]+\s+delivery\s+done`).MatchString(i.ok("story", "ls"))
	})
	i.stop(work)
	seen, err := shell(i.factory, "set -e\n"+commands["status"])
	if err != nil || !strings.Contains(seen, "Say hello twice") {
		t.Errorf("AC2: the commands of the second terminal: %v\n%s", err, seen)
	}

	about := b.Open(server.url + "/about")
	_, screen, _ := strings.Cut(about.Body, `<figure class="terminal">`)
	_, screen, _ = strings.Cut(screen, "<pre>")
	screen, _, _ = strings.Cut(screen, "</pre>")
	said := evened(raised + "\n" + i.ok("log"))
	lines := strings.Split(strings.TrimSpace(html.UnescapeString(markup.ReplaceAllString(screen, ""))), "\n")
	if len(lines) < 6 {
		t.Errorf("AC6: the terminal of the home page has the lines %q", lines)
	}
	typed := strings.Split(strings.Join(slices.Collect(maps.Values(commands)), "\n"), "\n")
	for _, line := range lines {
		if command, ok := strings.CutPrefix(line, "$ "); ok {
			if !slices.Contains(typed, command) {
				t.Errorf("AC6: the terminal types %q, which /install does not have", command)
			}
			continue
		}
		_, rest, found := strings.Cut(said, evened(line))
		if !found {
			t.Fatalf("AC6: the terminal shows %q, which satelle did not say there:\n%s", line, said)
		}
		said = rest
	}

	help := i.ok("help")
	named := 0
	for _, path := range []string{"/about", "/install", "/docs"} {
		for _, m := range codeOnAPage.FindAllStringSubmatch(b.Open(server.url+path).Body, -1) {
			for _, line := range strings.Split(html.UnescapeString(m[1]), "\n") {
				if command := satelleCommand.FindString(line); command != "" {
					named++
					if command != "satelle help" && !strings.Contains(help, "\n  "+strings.TrimPrefix(command, "satelle ")+" ") {
						t.Errorf("AC6: %s names %q, which satelle help does not list:\n%s", path, command, help)
					}
				}
			}
		}
	}
	if named < 10 {
		t.Errorf("AC6: the pages name %d commands", named)
	}
}

func TestTheProgramIsBuiltFromSourceAsThePageSaysAC2(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.db = cloudtest.Empty(t)
	_, server := i.services(oidctest.New(t, "satelle", "provider-secret-1"))
	server.start()
	server.healthy()
	source := commandsOf(browsertest.New(t, nil).Open(server.url + "/install"))["source"]
	if source == "" {
		t.Fatal("AC2: the page does not say how to build from source")
	}
	repository := filepath.Join(t.TempDir(), "repository")
	if err := copyRepoTree(repoRoot(t), repository); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, config, "[url \""+repository+"\"]\n\tinsteadOf = "+assets.Repository+"\n")
	build := toolchainCommand("sh", "-c", "set -e\n"+source)
	build.Env = toolchainEnv("GIT_CONFIG_GLOBAL=" + config)
	build.Dir = t.TempDir()
	out, err := build.CombinedOutput()
	commit := strings.TrimSpace(git(t, repository, "rev-parse", "HEAD"))
	if err != nil || !regexp.MustCompile(`(?m)^satelle \S+ commit `+commit).Match(out) {
		t.Errorf("AC2: building from source: %v\n%s", err, out)
	}
}
