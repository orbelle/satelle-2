package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

var (
	fileOnThePage = regexp.MustCompile("(?ms)^`([^`\n]+)`\n\n```[a-z]*\n(.*?)^```\n")
	commandsOfIt  = regexp.MustCompile("(?ms)^```sh\n(git init.*?)satelle serve\n```\n")
	linkOnThePage = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	headingOfAny  = regexp.MustCompile(`(?m)^#+ (.+)$`)
	notInAnAnchor = regexp.MustCompile(`[^a-z0-9 _-]`)
)

func TestThePagesToReadFirstAreShort(t *testing.T) {
	t.Parallel()
	factory := fileOnThePage.ReplaceAllString(page(t, "docs/FACTORY.md"), "")
	if n := len(strings.Fields(factory)); n > 1200 {
		t.Errorf("docs/FACTORY.md has %d words without the files of the smallest factory, and at most 1200 are allowed", n)
	}
	if n := len(strings.Fields(page(t, "docs/STAGES.md"))); n > 1500 {
		t.Errorf("docs/STAGES.md has %d words, and at most 1500 are allowed", n)
	}
}

func TestThePagesToReadFirstLeadToHeadingsThatAreThere(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"docs/FACTORY.md", "docs/STAGES.md"} {
		links := linkOnThePage.FindAllStringSubmatch(page(t, name), -1)
		if len(links) == 0 {
			t.Errorf("%s names no long page", name)
		}
		for _, link := range links {
			file, anchor, _ := strings.Cut(link[1], "#")
			var there []string
			for _, m := range headingOfAny.FindAllStringSubmatch(page(t, "docs/"+file), -1) {
				there = append(there, strings.ReplaceAll(notInAnAnchor.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-"))
			}
			if !slices.Contains(there, anchor) {
				t.Errorf("%s leads to %s, and docs/%s has no such heading", name, link[1], file)
			}
		}
	}
}

func TestTheSmallestFactoryOfTheFirstPageBringsAStoryToDone(t *testing.T) {
	t.Parallel()
	text := page(t, "docs/FACTORY.md")
	commands := commandsOfIt.FindStringSubmatch(text)
	if commands == nil {
		t.Fatal("docs/FACTORY.md has no commands for the smallest factory")
	}
	w := newWorld(t)
	w.factory = filepath.Join(w.stage, "hello")
	for _, file := range fileOnThePage.FindAllStringSubmatch(text, -1) {
		w.write(filepath.Join(w.factory, file[1]), file[2])
	}
	cmd := exec.Command("sh", "-c", "set -e\n"+commands[1])
	cmd.Dir, cmd.Env = w.factory, append(slices.Clone(w.env), "PATH="+filepath.Dir(program)+string(os.PathListSeparator)+w.shellPath())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the commands of the page: %v\n%s", err, out)
	}
	serve := testutil.Start(t, w.command("serve"))
	w.until("the story is done", func() bool {
		serve.Alive()
		for _, item := range w.items() {
			return item.Step == "done"
		}
		return false
	})
	w.must(serve.Cmd.Process.Signal(syscall.SIGTERM))
	if err := serve.Wait(); err != nil {
		t.Errorf("serve did not stop cleanly: %v", err)
	}
}
