package main

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) checksWith(script string) {
	w.t.Helper()
	w.edit("satelle.toml", "[machine]\n", "[machine]\ncheck = \"fit\"\n")
	w.script(w.path("scripts/fit"), script)
	w.commit(w.factory, "Name a check")
	w.ok("apply")
}

func TestMachineCheckPrintsEachPart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("satelle.toml", "[machine]\n", "[checks.\"a compiler\"]\nscript = \"has-compiler\"\n[checks.\"a scanner\"]\nscript = \"has-scanner\"\n[machine]\n")
	w.script(w.path("scripts/has-compiler"), "echo version 12")
	w.script(w.path("scripts/has-scanner"), "echo no scanner here; exit 1")
	w.checksWith("test ! -e \"$STAGE/bad\" || { echo no database here; exit 1; }")
	machine, err := os.Hostname()
	w.must(err)
	w.refused("machine check MACHINE", "machine", "check")
	w.refused("no serve runs here", "machine", "check", machine)
	w.serve()
	w.until("serve runs", func() bool { return w.status().Serving })
	w.refused("this factory has no machine attic: it has "+machine, "machine", "check", "attic")
	lines := func(out string) string { return "\n" + out + "\n" }
	out := w.ok("machine", "check", machine)
	for _, part := range []string{"agent coder", "repository child", "script fit"} {
		if !strings.Contains(lines(out), "\n"+part+": passed\n") {
			t.Errorf("it does not say that %s has passed:\n%s", part, out)
		}
	}
	if !strings.Contains(lines(out), "\na compiler: passed: version 12\n") || !strings.Contains(lines(out), "\na scanner: failed: no scanner here\n") {
		t.Errorf("it does not say what the named checks found:\n%s", out)
	}
	if !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("it does not say how the check ended:\n%s", out)
	}
	const remote = "a git remote of repository moon"
	moon, bare := filepath.Join(filepath.Dir(w.factory), "moon"), filepath.Join(w.stage, "moon.git")
	w.must(os.CopyFS(moon, os.DirFS("testdata/child")))
	w.commit(moon, "The moon")
	w.git(moon, "remote", "add", "origin", bare)
	w.edit("satelle.toml", "[people]", "[repositories.moon]\npath = \"../moon\"\nbranch = \"main\"\n\n[people]")
	w.commit(w.factory, "The moon")
	w.ok("apply")
	id := w.story("A moon", "It shines.", "repository = \"moon\"")
	names := func() bool {
		return slices.ContainsFunc(w.lacksForWork(), func(l cloud.Lack) bool { return l.What == remote })
	}
	w.until("status names the remote that cannot be read", names)
	const unread = "branch main of the remote origin cannot be read"
	out = w.ok("machine", "check", machine)
	if !strings.Contains(lines(out), "\n"+remote+": failed: "+unread) || !strings.Contains(lines(out), "\nrepository moon: passed\n") || !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("of a repository that fails it says:\n%s", out)
	}
	waits := func() bool {
		return slices.ContainsFunc(w.status().Waits, func(l host.Line) bool {
			return l.Item == id && strings.Contains(l.What, "no machine can do it: it has not got "+remote+": "+unread)
		})
	}
	w.until("status says at the story why it waits", waits)
	if text := w.ok("status"); !regexp.MustCompile(`(?m)machines lack\n(  .*\n)* +this machine +` + remote + ` +` + unread).MatchString(text) {
		t.Errorf("status does not name the machine, the repository and the reason:\n%s", text)
	}
	w.git(moon, "clone", "--quiet", "--bare", moon, bare)
	w.ok("machine", "check", machine)
	w.until("status names the remote no longer", func() bool { return !names() && !waits() })
	w.git(moon, "remote", "set-url", "--push", "origin", bare+".away")
	const reads = "the remote origin takes no push, and it can be read: only work that pushes is kept away: "
	out = w.ok("machine", "check", machine)
	if !strings.Contains(lines(out), "\n"+remote+": failed: "+reads) || !strings.HasSuffix(out, "the machine check of "+machine+" has passed") {
		t.Errorf("of a remote that can only be read it says:\n%s", out)
	}
	w.until("status names the remote that takes no push", names)
	if text := w.ok("status"); !regexp.MustCompile(`(?m)machines lack\n(  .*\n)* +this machine +` + remote + ` +` + reads).MatchString(text) {
		t.Errorf("status does not say that only work that pushes is kept away:\n%s", text)
	}
	w.git(moon, "remote", "set-url", "--push", "origin", bare)
	w.ok("machine", "check", machine)
	w.until("status names the remote no longer once it takes a push", func() bool { return !names() })
	w.script(w.stage+"/bad", "")
	out, err = w.run("machine", "check", machine)
	if err == nil || !strings.Contains(lines(out), "\nscript fit: failed: no database here\n") || !strings.Contains(lines(out), "\nrepository child: passed\n") ||
		!strings.Contains(out, machine+" gets no work: its machine check has not passed: script fit: no database here") {
		t.Errorf("of a part that fails it says %v:\n%s", err, out)
	}
	now := w.status()
	if len(now.Unpassed) != 1 || len(now.Unpassed[0].Lacks) != 1 || now.Unpassed[0].Lacks[0] != (cloud.Lack{What: "script fit", Why: "no database here"}) {
		t.Errorf("status --json holds %+v", now.Unpassed)
	}
}

func TestStatusNamesEachMachineWhoseCheckHasNotPassed(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Unpassed = []host.Unpassed{
		{Machine: "nut", State: cloud.CheckFailed, Lacks: []cloud.Lack{{What: "agent coder", Why: "Not logged in"}, {What: "tool pen", Why: "pen is not on the PATH"}}},
		{Machine: "mac", State: cloud.CheckRuns, Why: "its machine check has not ended"},
	}
	if text := printed(s); !regexp.MustCompile(`machine check not passed\n +nut +agent coder +Not logged in.*\n(.*satelle machine check nut.*\n)? +nut +tool pen +pen is not on the PATH.*\n(.*satelle machine check nut.*\n)? +mac +its machine check has not ended\n`).MatchString(text) {
		t.Errorf("status is\n%s", text)
	}
	said, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(said), `{"Machine":"nut","State":"failed","Lacks":[{"What":"agent coder","Why":"Not logged in"},{"What":"tool pen","Why":"pen is not on the PATH"}]}`) {
		t.Errorf("status --json is %s, %v", said, err)
	}
	s.Unpassed = nil
	if text := printed(s); strings.Contains(text, "machine check") {
		t.Errorf("a machine that passed is named:\n%s", text)
	}
}

func TestStatusNamesTheMachineThatDoesNotGetAStepAgainAndTheCommandThatFreesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok("apply")
	id := w.story("A pen", "It writes.")
	w.grow(func(g *grown, b *engine.Book) {
		satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
		for i, at := range []struct{ gate, worker, machine, lacks string }{{"", "host 2", "nut (host 2)", "the git server refused the push:\nno right"}, {"tests", "host 3", "", "a scanner"}} {
			g.must(b.Note(engine.OpStarted, id, engine.Action{Kind: engine.KindCommand, Gate: at.gate, Attempt: i + 1, Worker: at.worker, Machine: at.machine}, satelle))
			g.must(b.Note(engine.OpLapsed, id, engine.Action{Gate: at.gate, Attempt: i + 1, Worker: at.worker, Lacks: at.lacks}, satelle))
		}
	})
	out := w.ok("status")
	for _, want := range []string{`(?m)^kept from machines$`, `(?m)^  ` + id + ` .* nut +the git server refused the push: no right .* satelle machine changed nut ` + id + ` REASON$`, `(?m)^  ` + id + ` .*, gate tests .* a scanner .* satelle machine changed `} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("status does not say %s:\n%s", want, out)
		}
	}
	if now := w.status(); len(now.KeptFrom) != 2 || now.KeptFrom[0].Host != "nut" || now.KeptFrom[0].Item != id {
		t.Errorf("status --json holds %+v", now.KeptFrom)
	}
	w.ok("machine", "changed", "nut", id, "it", "may", "now")
	if out := w.ok("status"); strings.Contains(out, "changed nut") || !strings.Contains(out, "a scanner") {
		t.Errorf("after the change of one machine status says\n%s", out)
	}
	if out := w.ok("log", id); !regexp.MustCompile(`machine-changed nut.*it may now`).MatchString(out) {
		t.Errorf("the log does not say what changed:\n%s", out)
	}
}

func (w *world) shelf() (dir, address string) {
	w.t.Helper()
	dir = filepath.Join(w.stage, "shelf")
	w.must(os.Mkdir(dir, 0o755))
	server := httptest.NewTLSServer(http.FileServer(http.Dir(dir)))
	w.t.Cleanup(server.Close)
	ca := filepath.Join(w.stage, "ca.pem")
	w.write(ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})))
	w.env = append(w.env, "SSL_CERT_FILE="+ca)
	return dir, server.URL + "/"
}

func echoes(words string) string { return "#!/bin/sh\necho " + words + "\n" }

func TestMachineToolsMendsAMachineAndItsServeTakesWorkAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	shelf, from := w.shelf()
	bin := filepath.Join(w.stage, "bin")
	own := filepath.Join(bin, "quill")
	w.script(own, "echo quill 1.1")
	w.script(filepath.Join(bin, "ssh"), "touch \"$STAGE/ssh-ran\"\nexit 255")
	path := bin + ":" + w.shellPath()
	w.env = append(w.env, "PATH="+path)
	w.shell(path)
	before, err := os.ReadFile(own)
	w.must(err)
	w.write(filepath.Join(shelf, "quill"), echoes("quill 1.2"))
	w.write(filepath.Join(shelf, "pen"), echoes("pen 3"))
	w.write(w.path("tools.toml"), toolOf("quill", "1.2", from+"quill", echoes("quill 1.2"), "")+toolOf("pen", "3", from+"pen", echoes("pen 3"), ""))
	w.commit(w.factory, "The tools")
	w.ok("apply")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	var text string
	w.until("status names both tools", func() bool {
		text = w.ok("status")
		return strings.Contains(text, "tool quill 1.2") && strings.Contains(text, "tool pen 3")
	})
	if !strings.Contains(text, "run satelle machine tools in the folder of this factory") || strings.Contains(text, "satelle worker") {
		t.Errorf("status does not advise what this machine can do:\n%s", text)
	}
	tools := w.path("runtime/tools/bin")
	if out, want := w.ok("machine", "tools"), "tool pen 3: installed: "+tools+"/pen\ntool quill 1.2: installed: "+tools+"/quill"; out != want {
		t.Errorf("it says\n%s\nand not\n%s", out, want)
	}
	w.at("done", id)
	w.stop()
	w.must(os.RemoveAll(shelf))
	if out, want := w.ok("machine", "tools"), "tool pen 3: right already: "+tools+"/pen\ntool quill 1.2: right already: "+tools+"/quill"; out != want {
		t.Errorf("run again it says\n%s\nand not\n%s", out, want)
	}
	if after, err := os.ReadFile(own); err != nil || string(after) != string(before) {
		t.Errorf("the program of the owner is now %q, %v", after, err)
	}
	if exists(filepath.Join(w.stage, "ssh-ran")) {
		t.Error("ssh was run")
	}
}

func TestMachineToolsSaysWhatBecameOfEachToolAndFailsWhenOneFailed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	shelf, from := w.shelf()
	bin, session := filepath.Join(w.stage, "bin"), filepath.Join(w.stage, "session")
	w.script(filepath.Join(bin, "ink"), "echo ink 4")
	w.script(filepath.Join(bin, "nib"), "echo nib 1.9")
	w.script(filepath.Join(session, "kit"), "echo kit 1")
	login := bin + ":" + w.shellPath()
	w.shell(login)
	w.env = append(w.env, "PATH="+session+":"+login)
	list := ""
	for _, tool := range [][3]string{{"ink", "4"}, {"kit", "1"}, {"nib", "2.0"}, {"pen", "3"}, {"quill", "1.2"}, {"seal", "5", `secrets = ["IMAGES", "PRINTS"]`}, {"wax", "6", `secrets = ["IMAGES"]`}} {
		program := echoes(tool[0] + " " + tool[1])
		w.write(filepath.Join(shelf, tool[0]), program)
		list += toolOf(tool[0], tool[1], from+tool[0], program, tool[2])
	}
	w.write(filepath.Join(shelf, "pen"), echoes("pen 3 of another"))
	w.write(w.path("tools.toml"), list)
	w.namesSecrets("PRINTS")
	w.commit(w.factory, "The tools")
	w.ok("apply")
	tools := w.path("runtime/tools/bin")

	person := w.env
	w.env = append(slices.Clone(person), "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	w.refused("machine tools is refused: this is an agent's session", "machine", "tools")
	w.env = person
	w.refused("satelle COMMAND", "machine", "tools", "quill")
	if exists(tools) {
		t.Fatal("a call that is refused installs something")
	}

	cmd := w.command("machine", "tools")
	out, _ := cmd.Output()
	if code := cmd.ProcessState.ExitCode(); code != 1 {
		t.Errorf("with a tool that failed it exits with %d", code)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	want := []string{
		"tool ink 4: right already: " + filepath.Join(bin, "ink"),
		"tool kit 1: installed: " + tools + "/kit",
		"tool nib 2.0: installed: " + tools + "/nib",
		"tool pen 3: failed: the sha256 of " + from + "pen is ",
		"tool quill 1.2: installed: " + tools + "/quill",
		"tool seal 5: installed: " + tools + "/seal",
		"tool wax 6: not needed: this machine reads none of its secrets",
	}
	if !slices.EqualFunc(lines, want, func(line, want string) bool {
		return line == want || strings.HasSuffix(want, " is ") && strings.HasPrefix(line, want)
	}) {
		t.Errorf("it says\n%s\nand not\n%s", out, strings.Join(want, "\n"))
	}
	for name, there := range map[string]bool{"ink": false, "kit": true, "nib": true, "pen": false, "quill": true, "seal": true, "wax": false} {
		if exists(filepath.Join(tools, name)) != there {
			t.Errorf("that %s is in the folder of the tools is not %v", name, there)
		}
	}

	w.write(filepath.Join(shelf, "pen"), echoes("pen 3"))
	w.script(filepath.Join(w.stage, "shell"), "exit 3")
	if said := w.ok("machine", "tools"); !strings.Contains(said, "tool pen 3: installed: "+tools+"/pen") || !strings.Contains(said, "did not say its PATH") {
		t.Errorf("with the right file and a login shell that fails it says\n%s", said)
	}
}
