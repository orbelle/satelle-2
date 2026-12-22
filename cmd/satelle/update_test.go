package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/release"
)

const (
	older = "2.9.1"
	newer = "2.9.2"
)

var stamped = sync.OnceValues(func() (map[string]string, error) {
	built := map[string]string{}
	for _, version := range []string{older, newer} {
		built[version] = program + "-" + version
		if out, err := exec.Command("go", "build", "-ldflags", release.LDFlags(version, "0123abcd"), "-o", built[version], ".").CombinedOutput(); err != nil {
			return nil, fmt.Errorf("%w\n%s", err, out)
		}
	}
	return built, nil
})

func line(version string) string { return "satelle " + version + " commit 0123abcd release" }

func newOlderWorld(t *testing.T, changes ...string) *world {
	t.Helper()
	built, err := stamped()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, changes...)
	w.program = filepath.Join(filepath.Dir(w.stage), "installed", "satelle")
	w.must(os.Mkdir(filepath.Dir(w.program), 0o755))
	w.must(os.Link(built[older], w.program))
	data, err := os.ReadFile(built[newer])
	w.must(err)
	asset := release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	files := map[string]string{
		"/latest/download/release.json":            `{"version": "v` + newer + `"}`,
		"/download/v" + newer + "/" + release.Sums: fmt.Sprintf("%x  %s\n", sha256.Sum256(data), asset),
		"/download/v" + newer + "/" + asset:        string(data),
	}
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		text, found := files[r.URL.Path]
		if !found {
			http.NotFound(out, r)
			return
		}
		out.Write([]byte(text))
	}))
	t.Cleanup(server.Close)
	w.env = append(w.env, "SATELLE_RELEASE_BASE="+server.URL)
	return w
}

func (w *world) pause(at string) (goOn func()) {
	w.t.Helper()
	file := filepath.Join(w.stage, "pause-"+at)
	w.write(file, "")
	return func() { w.must(os.Remove(file)) }
}

func (w *world) works(id, step string) {
	w.t.Helper()
	w.until("an agent works on "+step, func() bool {
		return slices.ContainsFunc(w.status().Runs, func(l host.Line) bool { return l.Item == id && l.Step == step }) &&
			strings.Contains(w.read("notes"), "session claude "+id+" "+step+"/ ")
	})
}

func (w *world) runsAs(version string) {
	w.t.Helper()
	w.until("serve runs as "+version, func() bool {
		data, _ := os.ReadFile(w.path("runtime/serve.json"))
		return strings.Contains(string(data), `"Version":"`+line(version)+`"`) && w.status().Serving
	})
}

func (w *world) finding(what string) (found host.Finding) {
	w.t.Helper()
	cmd := w.command("doctor", "--json")
	out, _ := cmd.Output()
	var all []host.Finding
	w.must(json.Unmarshal(out, &all))
	for _, f := range all {
		if f.What == what {
			return f
		}
	}
	return found
}

func (w *world) times(id, did, step string) (n int) {
	w.t.Helper()
	for _, e := range w.entries(id, did) {
		if e.Step == step && !strings.Contains(string(e.Evidence), `"Gate"`) {
			n++
		}
	}
	return n
}

func TestAC7ServeIsUpdatedWhileAnAgentWorksAndNothingIsLostOrDoneTwice(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	for _, name := range []string{"scope", "vet"} {
		w.edit("scripts/"+name, "set -eu\n", "set -eu\ncp \"$SATELLE_FACTORY/.satelle/runtime/serve.json\" \"$STAGE/"+name+".json\"\n")
	}
	w.commit(w.factory, "Say who judges")
	w.ok("apply")
	goOn := w.pause("code")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	pid := w.serving.Process.Pid
	w.works(id, "code")
	if out := w.ok("update"); !strings.Contains(out, "is now satelle "+newer) {
		t.Fatalf("update says\n%s", out)
	}
	w.until("serve waits", func() bool { return w.status().Change != nil })
	goOn()
	w.at("done", id)
	w.runsAs(newer)
	if w.serving.Process.Pid != pid || gone(pid) {
		t.Error("serve is another process")
	}
	notes := w.read("notes")
	if n := strings.Count(notes, "session claude "+id+" code/ "); n != 1 {
		t.Errorf("the work of the step was begun %d times", n)
	}
	if begun, ended := strings.Count(notes, "begin "+id+" claude "), strings.Count(notes, "end "+id+" claude "); begun != 1 || ended != 1 {
		t.Errorf("the agent began %d times and ended %d times", begun, ended)
	}
	if started, finished, lapsed := w.times(id, "started", "code"), w.times(id, "finished", "code"), len(w.entries("", "lapsed")); started != 1 || finished != 1 || lapsed != 0 {
		t.Errorf("the ledger holds %d starts, %d ends and %d lapses", started, finished, lapsed)
	}
	for _, name := range []string{"scope", "vet"} {
		if by := w.read(name + ".json"); !strings.Contains(by, `"Version":"`+line(newer)+`"`) {
			t.Errorf("gate %s was run by %s", name, by)
		}
	}
	w.stop()
}

func TestAC3WhatOutlastsTheTimeOfTheFactoryLapsesAndIsStartedAgain(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t, "satelle.toml", "items = 4", "items = 4\nchange_wait = \"1s\"")
	goOn := w.pause("code")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.works(id, "code")
	w.ok("update")
	w.runsAs(newer)
	w.until("the work is started again", func() bool { return w.times(id, "started", "code") == 2 })
	goOn()
	w.at("done", id)
	if lapsed, finished := w.times(id, "lapsed", "code"), w.times(id, "finished", "code"); lapsed != 1 || finished != 1 {
		t.Errorf("the ledger holds %d lapses and %d ends", lapsed, finished)
	}
	w.stop()
}

func TestAC4StatusSaysWhatServeWaitsForAndTheFirstSignalEndsIt(t *testing.T) {
	t.Parallel()
	for name, sent := range map[string]os.Signal{"ctrl-c": syscall.SIGINT, "SIGTERM": syscall.SIGTERM} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newOlderWorld(t, "satelle.toml", "items = 4", "items = 4\nchange_wait = \"1h\"")
			w.pause("code")
			id := w.story("Part one", part("one", "2", "2"))
			w.serve()
			w.works(id, "code")
			if s := w.status(); s.Change != nil || strings.Contains(w.ok("status"), "goes on as") {
				t.Errorf("serve waits for %+v before anything is changed", s.Change)
			}
			w.ok("update")
			w.until("serve waits", func() bool { c := w.status().Change; return c != nil && c.Until != nil })
			if c := w.status().Change; c.Next != line(newer) || !c.Until.After(c.Since) {
				t.Errorf("status --json says %+v", c)
			}
			if out := w.ok("status"); !strings.Contains(out, "goes on as "+line(newer)+" at ") || !strings.Contains(out, "when this has ended: "+id+" at code, the work of the step") {
				t.Errorf("status says\n%s", out)
			}
			w.must(w.serving.Process.Signal(sent))
			if err := w.serving.Wait(); err != nil {
				t.Errorf("serve ends with %v", err)
			}
			w.serving = nil
			s := w.status()
			if s.Serving || s.Change != nil || len(s.Runs) != 0 {
				t.Errorf("something still runs: %+v", s)
			}
			if n := w.times(id, "lapsed", "code"); n != 1 {
				t.Errorf("the work lapsed %d times", n)
			}
			if data, _ := os.ReadFile(w.path("runtime/serve.json")); strings.Contains(string(data), `"Version":"`+line(newer)) {
				t.Errorf("the new program was started: %s", data)
			}
		})
	}
}

func TestAC2AProgramThatDoesNotRunIsNotTaken(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.serve()
	w.runsAs(older)
	kept := w.program + ".kept"
	w.must(os.Rename(w.program, kept))
	w.write(w.program+".broken", "this is no program")
	w.must(os.Chmod(w.program+".broken", 0o755))
	w.must(os.Rename(w.program+".broken", w.program))
	w.until("serve says that it stays", func() bool {
		return strings.Contains(w.read("serve.log"), "serve stays as it is: "+w.program+" does not run")
	})
	w.program = kept
	w.at("done", w.story("Part one", part("one", "2", "2")))
	if said := w.finding("serve"); said.Works || said.Fix != fmt.Sprintf("mv %s.prev %s", strings.TrimSuffix(kept, ".kept"), strings.TrimSuffix(kept, ".kept")) {
		t.Errorf("doctor says %+v", said)
	}
	w.runsAs(older)
	w.stop()
}

func TestAC6DoctorNamesANewerReleaseAndAServeOfAnotherVersion(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	if f := w.finding("release"); f.Works || f.Fault != "release "+newer+" is there, and this is "+older || f.Fix != "satelle update" {
		t.Errorf("doctor says of the release %+v", f)
	}
	goOn := w.pause("code")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.works(id, "code")
	if f := w.finding("serve"); !f.Works {
		t.Errorf("doctor says of a serve of the same version %+v", f)
	}
	w.ok("update")
	w.until("serve waits", func() bool { return w.status().Change != nil })
	if f := w.finding("serve"); f.Works || f.Fix != "satelle status" || !strings.Contains(f.Fault, line(older)) || !strings.Contains(f.Fault, line(newer)) {
		t.Errorf("doctor says of serve %+v", f)
	}
	if f := w.finding("release"); !f.Works {
		t.Errorf("doctor says of the newest release %+v", f)
	}
	goOn()
	w.runsAs(newer)
	if f := w.finding("serve"); !f.Works || f.What == "" {
		t.Errorf("doctor says of the changed serve %+v", f)
	}
	w.must(os.Remove(w.path("runtime/serve.json")))
	if f := w.finding("serve"); f.Works || f.Fix != "stop serve, and run satelle serve" {
		t.Errorf("doctor says of a serve from before %+v", f)
	}
	w.stop()
}

func TestAC6DoctorFindsNoFaultWhenTheReleasesDoNotAnswer(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.install()
	w.env = append(w.env, "SATELLE_RELEASE_BASE="+nowhere)
	if out := w.ok("doctor"); !strings.Contains(out, "ok     release: whether a newer one is there is not known") {
		t.Errorf("doctor says\n%s", out)
	}
	w.refused("nothing is changed", "update")
	w.env = append(w.env, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	w.refused("update is refused: this is an agent's session", "update")
}
