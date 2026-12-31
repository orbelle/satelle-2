package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestTheServiceWorksForTheFactoriesOfAMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("one", w.newer)
	m.stage = m.home
	shell := filepath.Join(m.home, "shell")
	writeFile(t, shell, "#!/bin/sh\nPATH='"+m.path+"'\nexport PATH\nwhile test \"$1\" != -c; do shift; done\neval \"$2\"\n")
	m.env = append(m.env, "STAGE="+m.stage, "SHELL="+shell)
	writeFile(t, filepath.Join(m.home, ".gitconfig"), "[user]\n\tname = Ann\n\temail = ann@example.com\n")
	if err := os.MkdirAll(filepath.Join(m.stage, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.login()
	var factories []string
	for _, name := range []string{"trial", "second"} {
		m.makeFactory(name, nil)
		if out := m.ok("join", "--as", "lead"); !strings.Contains(out, m.factory+" is given to the service") {
			t.Errorf("join says\n%s", out)
		}
		factories = append(factories, m.factory)
	}
	m.boot()

	for _, factory := range factories {
		m.factory = factory
		w.await("the service works for "+factory, func() bool { s := m.status(); return s.Serving && s.prime() })
		id := m.raise("a story", "Do it\nmake file made | changed")
		w.await("the story of "+factory+" ends", func() bool { return m.ended(id) })
		w.endedOnce(m.log(), id)
	}

	if runtime.GOOS == "linux" {
		const uses = ` uses \d+(\.\d)? [MG]B of memory and \d+\.\d processors\n`
		divided := regexp.MustCompile(`\nsecond` + uses + `trial` + uses + `satelle itself and what cannot be told apart: \d+(\.\d)? [MG]B of memory and \d+\.\d processors\n`)
		w.await("status of one factory says what each of them uses", func() bool { return divided.MatchString(m.ok("status")) })
	}

	m.factory = factories[0]
	other := w.machine("two", w.older)
	other.clones("trial")
	other.login("--device")
	other.ok("join", "--as", "lead", "--no-service")
	other.serve()
	w.await("the other machine names the version of this one", func() bool {
		for _, h := range other.status().Joined.Hosts {
			if !h.This && h.Prime && slices.Contains(strings.Fields(w.newer.line), h.Version) {
				return true
			}
		}
		return false
	})
}
