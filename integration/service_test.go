package integration

import (
	"fmt"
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
		m.makeFactory(name, map[string]string{"machines.toml": "max_stories = 2\nmachine_type = \"server\"\n"})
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

	other.clones("second")
	other.ok("join", "--as", "lead", "--no-service")
	other.serve()
	given := map[string]string{}
	for _, factory := range factories {
		name := filepath.Base(factory)
		m.factory, other.factory = factory, filepath.Join(other.home, name)
		w.await("the other machine stands by in "+name, func() bool { s := other.status(); return s.Serving && len(s.Joined.Hosts) == 2 && !s.prime() })
		given[name] = other.raise("from afar for "+name, "Do it\nmake "+name+" made | changed")
		if said := other.ok("setting", "max_stories=2", "it is hot"); !strings.Contains(said, "it holds on every machine within a minute, and what runs goes on") {
			t.Errorf("setting in %s prints %q", name, said)
		}
		w.await("the story that the other machine gave "+name+" ends", func() bool { return m.ended(given[name]) })
		w.endedOnce(m.log(), given[name])
	}
	for _, factory := range factories {
		name := filepath.Base(factory)
		m.factory = factory
		did := map[string]int{}
		for _, e := range m.log() {
			if e.Kind == "person" && e.Evidence.SignedIn == "ann" && (e.Did == "running.set" || e.Did == "created" && e.Item == given[name]) {
				did[e.Did]++
			}
			if e.Did == "running.set" {
				did["set"]++
			}
		}
		if did["created"] != 1 || did["running.set"] != 1 || did["set"] != 1 {
			t.Errorf("the log of %s holds of the commands of the other machine %v", name, did)
		}
		for _, s := range m.stories() {
			for of, id := range given {
				if of != name && s.ID == id {
					t.Errorf("%s holds the story %s that was given for %s", name, id, of)
				}
			}
		}
	}

	m.factory, other.factory = factories[0], filepath.Join(other.home, "trial")
	var this string
	for _, h := range other.status().Joined.Hosts {
		if h.This {
			this = fmt.Sprintf("machine %d", h.ID)
		}
	}
	if said := other.ok("lead", this); !strings.HasSuffix(said, "("+this+") is prime") {
		t.Errorf("lead prints %q", said)
	}
	w.await("the other machine leads trial, and the first does not", func() bool { return other.status().prime() && !m.status().prime() })
	led := 0
	for _, e := range other.log() {
		if e.Did == "host.led" && e.Kind == "person" && e.Evidence.SignedIn == "ann" {
			led++
		}
	}
	if led != 1 {
		t.Errorf("the log says %d times that a person moved the lead", led)
	}
	if m.factory = factories[1]; !m.status().prime() {
		t.Error("the first machine does not lead the factory whose lead was not moved")
	}
}
