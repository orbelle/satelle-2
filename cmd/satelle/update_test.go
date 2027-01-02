package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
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
	"time"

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
		if out, err := exec.Command("go", "build", "-ldflags", release.LDFlags(version, "0123abcd")+" "+calm, "-o", built[version], ".").CombinedOutput(); err != nil {
			return nil, fmt.Errorf("%w\n%s", err, out)
		}
	}
	return built, nil
})

func line(version string) string { return "satelle " + version + " commit 0123abcd release" }

const (
	unable = "#!/bin/sh\ntest \"$*\" != \"version --takes\" || exit 2\nexec NEXT \"$@\"\n"
	copies = "#!/bin/sh\ntest \"$1\" != serve || cp \"$PWD/.satelle/runtime/handed.json\" \"$STAGE/handed.json\"\nexec NEXT \"$@\"\n"
)

func newOlderWorld(t *testing.T, changes ...string) *world {
	t.Helper()
	return newWorldWith(t, "", changes...)
}

func newWorldWith(t *testing.T, script string, changes ...string) *world {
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
	if script != "" {
		data = []byte(strings.ReplaceAll(script, "NEXT", built[newer]))
	}
	installer, err := os.ReadFile("../../scripts/install.sh")
	w.must(err)
	asset := release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	files := map[string]string{
		"/latest/download/release.json":            `{"version": "v` + newer + `"}`,
		"/download/v" + newer + "/" + release.Sums: fmt.Sprintf("%x  %s\n", sha256.Sum256(data), asset),
		"/download/v" + newer + "/" + asset:        string(data),
		"/download/v" + newer + "/install.sh":      string(installer),
	}
	w.env = append(w.env, "SATELLE_RELEASE_BASE="+serveFiles(t, files))
	return w
}

func serveFiles(t *testing.T, files map[string]string) (address string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		text, found := files[r.URL.Path]
		if !found {
			http.NotFound(out, r)
			return
		}
		out.Write([]byte(text))
	}))
	t.Cleanup(server.Close)
	return server.URL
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
			strings.Contains(w.read("notes"), " "+id+" "+step+"/ ")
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

func TestServeIsUpdatedWhileAnAgentWorksAndNothingIsLostOrDoneTwice(t *testing.T) {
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
	w.runsAs(newer)
	if notes := w.read("notes"); strings.Contains(notes, "end "+id+" claude ") || strings.Count(notes, "begin "+id+" claude ") != 1 {
		t.Errorf("the agent did not go on through the change:\n%s", notes)
	}
	goOn()
	w.at("done", id)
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

func TestWhatAStepStartedGoesOnUnderTheNewProgramAndEndsWithTheStep(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	id := w.story("Part one", part("one", "2", "2")+"\nbehave leave")
	goOn := w.pause("left-" + id)
	w.serve()
	left := w.left(id)
	w.ok("update")
	w.runsAs(newer)
	if slices.ContainsFunc(left, gone) || w.times(id, "finished", "code") != 0 {
		t.Errorf("AC5: a program did not go on through the change: %v", left)
	}
	goOn()
	w.until("the step has finished", func() bool { return w.times(id, "finished", "code") == 1 })
	if !allGone(left) {
		t.Errorf("AC5: something of the step is not dead: %v", left)
	}
	w.at("done", id)
	if n := w.times(id, "started", "code"); n != 1 || len(w.entries("", "lapsed")) != 0 {
		t.Errorf("AC5: the step was started %d times", n)
	}
	w.stop()
}

func TestAScriptAndAGateGoOnUnderTheNewProgram(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	for _, name := range []string{"pr", "test"} {
		w.edit("scripts/"+name, "set -eu\n", "set -eu\necho \""+name+" $SATELLE_ITEM\" >> \"$STAGE/ran\"\nwhile test -e \"$STAGE/pause-"+name+"\"; do sleep 0.1; done\n")
	}
	w.commit(w.factory, "Say what runs")
	w.ok("apply")
	w.serve()
	var goOn []func()
	ids := map[string]string{}
	for _, name := range []string{"pr", "test", "planplan-review"} {
		goOn = append(goOn, w.pause(name))
		ids[name] = w.story("Part "+name, part(name, "2", "2"))
		w.until(name+" runs", func() bool {
			if name == "planplan-review" {
				return strings.Contains(w.read("notes"), "begin "+ids[name]+" grok ")
			}
			return strings.Contains(w.read("ran"), name+" "+ids[name])
		})
	}
	w.ok("update")
	w.runsAs(newer)
	for _, let := range goOn {
		let()
	}
	for name, id := range ids {
		w.at("done", id)
		if name != "planplan-review" && strings.Count(w.read("ran"), name+" "+id+"\n") != 1 {
			t.Errorf("%s did not run once:\n%s", name, w.read("ran"))
		}
	}
	if n := strings.Count(w.read("notes"), "begin "+ids["planplan-review"]+" grok "); n != 2 {
		t.Errorf("the two reviews of a story were begun %d times", n)
	}
	if n := len(w.entries("", "lapsed")); n != 0 {
		t.Errorf("%d attempts lapsed", n)
	}
	for _, e := range w.entries("", "finished") {
		if !strings.Contains(string(e.Evidence), `"passed"`) {
			t.Errorf("a result does not count: %s", e.Evidence)
		}
	}
	w.stop()
}

func TestServeWaitsForAProgramThatCannotTakeOver(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, unable)
	first := w.story("Part one", part("one", "2", "2"))
	goOn := w.pause(first)
	w.serve()
	w.works(first, "plan")
	w.ok("update")
	w.until("serve waits", func() bool { return w.status().Change != nil })
	if c := w.status().Change; c.Takes || !strings.Contains(w.ok("status"), "when this has ended: "+first+" at plan") {
		t.Errorf("status says %+v", c)
	}
	second := w.story("Part two", part("two", "2", "2"))
	w.until("serve has looked again", func() bool { return strings.Contains(w.read("serve.log"), "when what runs has ended") })
	if n := len(w.entries(second, "started")); n != 0 {
		t.Errorf("%d attempts were started while serve waits", n)
	}
	goOn()
	w.runsAs(newer)
	w.at("done", first, second)
	if n := w.times(first, "started", "plan"); n != 1 || len(w.entries("", "lapsed")) != 0 {
		t.Errorf("the first agent was started %d times", n)
	}
	w.stop()
}

func TestTheTimeDoesNotStopWhatIsTakenOver(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t, "satelle.toml", "[machine]\n", "[machine]\nchange_wait = \"1s\"\n")
	id := w.story("Part one", part("one", "2", "2"))
	goOn := w.pause(id)
	w.serve()
	w.works(id, "plan")
	w.ok("update")
	w.runsAs(newer)
	w.at("done", w.story("Part two", part("two", "2", "2")))
	goOn()
	w.at("done", id)
	if n := w.times(id, "started", "plan"); n != 1 || len(w.entries("", "lapsed")) != 0 {
		t.Errorf("the agent was started %d times", n)
	}
	w.stop()
}

func TestWhatCannotBeTakenOverIsStoppedWhenTheTimeIsOver(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, unable, "satelle.toml", "[machine]\n", "[machine]\nchange_wait = \"1s\"\n")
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

func (w *world) holdsLedger() (letGo func() bool) {
	w.t.Helper()
	db, err := sql.Open("sqlite", "file:"+w.path("runtime/ledger.db")+"?mode=rw&_txlock=immediate&_pragma=busy_timeout(10000)")
	w.must(err)
	tx, err := db.Begin()
	w.must(err)
	held := time.AfterFunc(byItself+time.Second, func() {
		tx.Rollback()
		db.Close()
	})
	return func() bool {
		if !held.Stop() {
			return true
		}
		tx.Rollback()
		db.Close()
		return false
	}
}

func TestStatusSaysWhatServeWaitsForAndTheFirstSignalEndsIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		sent    os.Signal
		service bool
	}{
		{"ctrl-c", syscall.SIGINT, false}, {"SIGTERM", syscall.SIGTERM, false},
		{"ctrl-c to the service", syscall.SIGINT, true}, {"SIGTERM to the service", syscall.SIGTERM, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorldWith(t, unable, "satelle.toml", "[machine]\n", "[machine]\nchange_wait = \"1h\"\n")
			w.pause("code")
			id := w.story("Part one", part("one", "2", "2"))
			var service *booted
			if c.service {
				w.install()
				service = w.boot()
			} else {
				w.serve()
			}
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
			goOn := w.holdsLedger()
			var ended *os.ProcessState
			if c.service {
				ended = service.endsBy(c.sent)
			} else {
				w.must(w.serving.Process.Signal(c.sent))
				w.serving.Wait()
				ended, w.serving = w.serving.ProcessState, nil
			}
			if !goOn() {
				t.Error("it ended before it could record that the work lapsed")
			}
			if !ended.Success() {
				t.Errorf("serve ends with %v", ended)
			}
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

func TestAProgramThatDoesNotRunIsNotTaken(t *testing.T) {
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
	w.runsAs(older)
	at := strings.TrimSuffix(kept, ".kept")
	for _, before := range []bool{true, false} {
		if before {
			w.must(os.Link(kept, at+".prev"))
		} else {
			w.write(at+".broken", "this is no program")
			w.must(os.Rename(at+".broken", at))
		}
		if said := w.finding("serve"); said.Works || !strings.Contains(said.Fault, "the program on the disk cannot take its place") || strings.HasPrefix(said.Fix, "mv "+at+".prev ") != before {
			t.Errorf("doctor says %+v", said)
		}
		w.mends("serve", nil)
	}
	w.runsAs(older)
	w.stop()
}

func TestDoctorNamesANewerReleaseAndAServeOfAnotherVersion(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, unable)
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
	w.mends("release", nil)
	w.until("serve waits", func() bool { return w.status().Change != nil })
	if f := w.finding("serve"); f.Works || f.Fix != "satelle status" || !strings.Contains(f.Fault, line(older)) || !strings.Contains(f.Fault, line(newer)) {
		t.Errorf("doctor says of serve %+v", f)
	}
	w.fixShows("serve", nil, "satelle "+newer)
	if f := w.finding("release"); !f.Works {
		t.Errorf("doctor says of the newest release %+v", f)
	}
	goOn()
	w.runsAs(newer)
	if f := w.finding("serve"); !f.Works || f.What == "" {
		t.Errorf("doctor says of the changed serve %+v", f)
	}
	w.must(os.Remove(w.path("runtime/serve.json")))
	if f := w.finding("serve"); f.Works || f.Fix != `pgrep -fl "satelle.* (serve|service run)"` {
		t.Errorf("doctor says of a serve from before %+v", f)
	}
	w.fixShows("serve", nil, fmt.Sprint(w.serving.Process.Pid))
	w.stop()
}

func TestDoctorFindsNoFaultWhenTheReleasesDoNotAnswer(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.install()
	w.env = append(w.env, "SATELLE_RELEASE_BASE="+nowhere)
	if out := w.ok("doctor"); !strings.Contains(out, "\nnot looked at: release (whether a newer one is there is not known: ") {
		t.Errorf("doctor says\n%s", out)
	}
	w.refused("nothing is changed", "update")
	w.env = append(w.env, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	w.refused("update is refused: this is an agent's session", "update")
}

func TestAnUpdateThatFailsItsCheckChangesNothing(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	built, err := stamped()
	w.must(err)
	data, err := os.ReadFile(built[newer])
	w.must(err)
	asset := release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	folder := filepath.Dir(w.program)
	w.write(w.program+".prev", "the one before that")
	files := func() map[string]string {
		held := map[string]string{}
		entries, err := os.ReadDir(folder)
		w.must(err)
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(folder, e.Name()))
			w.must(err)
			held[e.Name()] = string(data)
		}
		return held
	}
	before := files()
	at := "/download/v" + newer + "/"
	for name, c := range map[string]struct {
		want   string
		served map[string]string
	}{
		"a tampered file":   {"the checksum of " + asset, map[string]string{at + release.Sums: fmt.Sprintf("%x  %s\n", sha256.Sum256(data), asset), at + asset: string(data) + "x"}},
		"a missing sum":     {release.Sums + " has no entry for " + asset, map[string]string{at + release.Sums: "0123  install.sh\n", at + asset: string(data)}},
		"a failed download": {"404", map[string]string{at + asset: string(data)}},
	} {
		c.served["/latest/download/release.json"] = `{"version": "v` + newer + `"}`
		w.env = append(w.env, "SATELLE_RELEASE_BASE="+serveFiles(t, c.served))
		out, err := w.run("update")
		if err == nil || !strings.Contains(out, c.want) || !strings.Contains(out, "nothing is changed") {
			t.Errorf("AC1: %s: %v\n%s", name, err, out)
		}
		if !maps.Equal(files(), before) {
			t.Errorf("AC1: %s changed the programs", name)
		}
	}
}
