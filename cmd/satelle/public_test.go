package main

import (
	"html"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var (
	shownCommand   = regexp.MustCompile(`(?s)<pre><code id="([a-z]+)">(.*?)</code></pre>`)
	madeID         = regexp.MustCompile(`\b[a-z]+_[0-9a-f]{8}\b`)
	markup         = regexp.MustCompile(`<[^>]*>`)
	codeOnAPage    = regexp.MustCompile(`(?s)<code[^>]*>(.*?)</code>`)
	satelleCommand = regexp.MustCompile(`^satelle [a-z]+( new| ls)?`)
)

func evened(line string) string {
	return madeID.ReplaceAllString(strings.Join(strings.Fields(line), " "), "ID")
}

func TestEachCommandOfTheInstallPageWorksAC2(t *testing.T) {
	t.Parallel()
	pages := web.New(web.Config{Base: "https://server.example"}, nil, &service.Service{Report: service.NewReport(cloud.ServerName), Log: log.New(t.Output(), "", 0)}, nil, http.NotFoundHandler())
	open := func(path string) string {
		t.Helper()
		page := httptest.NewRecorder()
		pages.ServeHTTP(page, httptest.NewRequest(http.MethodGet, path, nil))
		if page.Code != http.StatusOK {
			t.Fatalf("AC2: %s answers %d", path, page.Code)
		}
		return page.Body.String()
	}
	install := open("/install")
	commands := map[string]string{}
	for _, m := range shownCommand.FindAllStringSubmatch(install, -1) {
		commands[m[1]] = html.UnescapeString(m[2])
	}
	w := newWorld(t)
	shell := func(dir, script string) *exec.Cmd {
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir, cmd.Env = dir, append(slices.Clone(w.env), "PATH="+filepath.Dir(program)+":"+w.shellPath())
		return cmd
	}
	first := []string{"init", "workflow", "scripts", "apply", "raise"}
	script := "set -e\n"
	for _, name := range slices.Concat(first, []string{"serve", "status"}) {
		if commands[name] == "" {
			t.Fatalf("AC2: the page has no commands %s:\n%s", name, install)
		}
	}
	for _, name := range first {
		script += commands[name] + "\n"
	}
	raised, err := shell(w.stage, script).CombinedOutput()
	if err != nil {
		t.Fatalf("AC2: the commands %v: %v\n%s", first, err, raised)
	}
	w.factory = filepath.Join(w.stage, "hello")
	serve := testutil.Start(t, shell(w.factory, "exec "+commands["serve"]))
	w.until("the first story is done", func() bool {
		serve.Alive()
		return regexp.MustCompile(`sto_[0-9a-f]+\s+delivery\s+done`).MatchString(w.ok("story", "ls"))
	})
	w.must(serve.Cmd.Process.Signal(syscall.SIGTERM))
	if err := serve.Wait(); err != nil {
		t.Errorf("AC2: serve did not stop cleanly: %v", err)
	}
	seen, err := shell(w.factory, "set -e\n"+commands["status"]).CombinedOutput()
	if err != nil || !strings.Contains(string(seen), "Say hello twice") {
		t.Errorf("AC2: the commands of the second terminal: %v\n%s", err, seen)
	}

	_, screen, _ := strings.Cut(open("/about"), `<figure class="terminal">`)
	_, screen, _ = strings.Cut(screen, "<pre>")
	screen, _, _ = strings.Cut(screen, "</pre>")
	said := evened(string(raised) + "\n" + w.ok("log"))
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

	help := w.ok("help")
	named := 0
	for _, path := range []string{"/about", "/install", "/docs"} {
		for _, m := range codeOnAPage.FindAllStringSubmatch(open(path), -1) {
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
