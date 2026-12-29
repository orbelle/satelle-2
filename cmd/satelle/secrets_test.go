package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	builderValue  = "value-of-the-builder"
	operatorValue = "value-of-the-operator"
	ambientValue  = "value-serve-was-started-with"
	signInValue   = "value-the-agent-signs-in-with"
)

func flow(name, script, secret string) string {
	return `name = "` + name + `"
start = "make"

[steps.make]
agent = "coder"
skill = "coder"
writes = ["**"]
gates = ["plan-review"]
pass = "run"

[steps.run]
command = "` + script + `"
secrets = ["` + secret + `"]
gates = ["` + script + `-gate"]
pass = "done"

[steps.done]
end = true

[gates.` + script + `-gate]
command = "` + script + `-gate"
secrets = ["` + secret + `"]
`
}

func (w *world) script(path, text string) {
	w.t.Helper()
	w.write(path, "#!/bin/sh\nset -eu\n"+text+"\n")
	w.must(os.Chmod(path, 0o755))
}

func TestEachRepositoryGetsItsOwnSecretAndNoOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, name := range []string{"builder", "operator"} {
		dir := filepath.Join(filepath.Dir(w.factory), name)
		w.must(os.CopyFS(dir, os.DirFS("testdata/child")))
		w.commit(dir, "The "+name)
	}
	w.edit("satelle.toml", "[people]", `[secrets.IMAGES]
command = "vault"

[secrets.PRODUCTION]
command = "vault"

[repositories.builder]
path = "../builder"
branch = "main"
secrets = ["IMAGES"]

[repositories.operator]
path = "../operator"
branch = "main"
secrets = ["PRODUCTION"]

[people]`)
	w.edit("agents.toml", "[agents.coder]", "[agents.coder]\nsign_in = [\"TRIAL_SIGN_IN_KEY\"]")
	w.edit("workflows/factory.toml", "[depends]", `[[workflows.rule]]
category = "image"
workflow = "image"

[[workflows.rule]]
category = "deploy"
workflow = "deploying"

[depends]`)
	w.write(w.path("workflows/image.toml"), flow("image", "image", "IMAGES"))
	w.write(w.path("workflows/deploying.toml"), flow("deploying", "roll-out", "PRODUCTION"))
	w.script(w.path("scripts/vault"), `echo "$SATELLE_SECRET ${TRIAL_AMBIENT_TOKEN-}" >> "$STAGE/reads"
tee /dev/stderr < "$STAGE/vault/$SATELLE_SECRET"`)
	w.script(w.path("scripts/image"), `env > "$STAGE/image.env"
printf 'title = "Roll out"\ntext = "built with %s"\ncategory = "deploy"\nrepository = "operator"\n' "$IMAGES" > "$STAGE/raise.toml"
"$SATELLE" story new "$STAGE/raise.toml" > "$STAGE/raised"
echo "pushed with $IMAGES"`)
	w.script(w.path("scripts/roll-out"), `env > "$STAGE/roll-out.env"
echo "rolled out with $PRODUCTION"`)
	for _, name := range []string{"image", "roll-out"} {
		w.script(w.path("scripts/"+name+"-gate"), `env > "$STAGE/`+name+`-gate.env"`)
	}
	w.commit(w.factory, "Name the secrets")
	w.ok("apply")
	w.write(filepath.Join(w.stage, "vault/IMAGES"), builderValue+"\n")
	w.write(filepath.Join(w.stage, "vault/PRODUCTION"), operatorValue+"\n")
	stand, err := filepath.Abs("testdata/bin")
	w.must(err)
	bin := filepath.Join(w.stage, "bin")
	for _, name := range []string{"claude", "grok"} {
		w.script(filepath.Join(bin, name), `test -z "${SATELLE_ITEM:-}" || env > "$STAGE/`+name+`.$$.env"
exec "`+stand+"/"+name+`" "$@"`)
	}
	w.env = append(w.env, "PATH="+bin+":"+stand+":"+os.Getenv("PATH"), "TRIAL_AMBIENT_TOKEN="+ambientValue, "TRIAL_SIGN_IN_KEY="+signInValue)

	over := w.story("Overreach", "make parts/x 1 | 1", `category = "deploy"`, `repository = "builder"`)
	w.serve()
	w.until("the builder is refused the secret of the operator", func() bool {
		return strings.Contains(w.ok("log", over), `the work of repository "builder" may not use secret PRODUCTION`)
	})
	if got := w.read("reads") + w.read("roll-out.env"); got != "" {
		t.Fatalf("before any story that may use one, this was read or run:\n%s", got)
	}
	if e := w.entries(over, "finished"); !strings.Contains(string(e[len(e)-1].Evidence), `"cannot"`) {
		t.Errorf("the refusal is %s", e[len(e)-1].Evidence)
	}

	built := w.story("Build the image", "make parts/x 1 | 1", `category = "image"`, `repository = "builder"`)
	w.at("done", built)
	raised := strings.TrimSpace(w.read("raised"))
	w.at("done", raised)
	w.stop()

	if got := w.read("reads"); got != strings.ReplaceAll("IMAGES\nIMAGES\nPRODUCTION\nPRODUCTION\n", "\n", " "+ambientValue+"\n") {
		t.Errorf("these were read: %q", got)
	}
	holds := func(name string, want ...string) {
		t.Helper()
		env := w.read(name)
		if !strings.Contains(env, "STAGE=") {
			t.Errorf("%s holds no environment", name)
		}
		for _, value := range []string{builderValue, operatorValue, ambientValue, signInValue} {
			if strings.Contains(env, value) != slices.Contains(want, value) {
				t.Errorf("%s: that it holds %s is %v", name, value, strings.Contains(env, value))
			}
		}
	}
	holds("image.env", builderValue)
	holds("image-gate.env", builderValue)
	holds("roll-out.env", operatorValue)
	holds("roll-out-gate.env", operatorValue)
	for name, want := range map[string][]string{"claude": {signInValue}, "grok": nil} {
		files, _ := filepath.Glob(filepath.Join(w.stage, name+".*.env"))
		if len(files) != 3 {
			t.Errorf("%s ran %d times, and not for each of the three stories", name, len(files))
		}
		for _, file := range files {
			holds(filepath.Base(file), want...)
		}
	}
	if said := w.ok("log"); !strings.Contains(said, "pushed with [hidden]") || !strings.Contains(said, "rolled out with [hidden]") ||
		!strings.Contains(w.ok("story", "show", raised), "built with [hidden]") {
		t.Errorf("nothing was printed that had to be hidden:\n%s", said)
	}
	for _, at := range []string{w.path("runtime"), filepath.Join(w.stage, "serve.log")} {
		w.must(filepath.WalkDir(at, func(path string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			for _, value := range []string{builderValue, operatorValue, ambientValue, signInValue} {
				if strings.Contains(string(data), value) {
					t.Errorf("%s holds %s", path, value)
				}
			}
			return err
		}))
	}
}

func (w *world) asksOutside() (id string) {
	w.t.Helper()
	w.edit("satelle.toml", "[repositories.child]", "[secrets.IMAGES]\ncommand = \"vault\"\n\n[repositories.child]\nsecrets = [\"IMAGES\"]")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"image\"\nworkflow = \"image\"\n\n[depends]")
	w.write(w.path("workflows/image.toml"), `name = "image"
start = "wait"

[steps.wait]
gates = ["outside"]
pass = "done"

[steps.done]
end = true

[gates.outside]
ask = "outside-ask"
answer = "outside-answer"
secrets = ["IMAGES"]
`)
	w.script(w.path("scripts/vault"), `cat "$STAGE/vault/$SATELLE_SECRET"`)
	w.script(w.path("scripts/outside-ask"), `test -n "$IMAGES"
echo asked >> "$STAGE/asked"`)
	w.script(w.path("scripts/outside-answer"), `echo "$IMAGES" >> "$STAGE/looked"
test -e "$STAGE/answered" || exit 75`)
	w.commit(w.factory, "Ask outside")
	w.ok("apply")
	w.write(filepath.Join(w.stage, "vault/IMAGES"), builderValue+"\n")
	id = w.story("Wait", "a text", `category = "image"`, `repository = "child"`)
	w.serve()
	w.until("the gate looks for its answer more than once", func() bool { return w.looks() > 1 })
	if e := w.entries(id, "finished"); len(e) != 1 {
		w.t.Fatalf("the gate was asked, and then ended with %s", e[1].Evidence)
	}
	return id
}

func (w *world) looks() int { return strings.Count(w.read("looked"), builderValue) }

func TestASecretTakenAwayBetweenAskAndAnswerEndsTheGate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.asksOutside()
	w.edit("satelle.toml", "secrets = [\"IMAGES\"]\n", "")
	w.commit(w.factory, "Take the secret away")
	w.ok("apply")
	w.until("the gate ends", func() bool { return len(w.entries(id, "finished")) > 1 })
	w.stop()
	said := string(w.entries(id, "finished")[1].Evidence)
	if !strings.Contains(said, `"cannot"`) || !strings.Contains(strings.ReplaceAll(said, `\"`, `"`), `the work of repository "child" may not use secret IMAGES`) {
		t.Errorf("the gate ended with %s", said)
	}
}

func TestAGateWaitsForItsAnswerUntilItsSecretCanBeReadAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.asksOutside()
	vault := filepath.Join(w.stage, "vault/IMAGES")
	w.must(os.Remove(vault))
	w.until("status names the secret and says that nobody looks", func() bool {
		said := w.ok("status")
		return strings.Contains(said, "nobody looks for it: no machine can do it: it has not got secret IMAGES: secret IMAGES cannot be read: vault ended with exit status")
	})
	if lacks := w.status().Lacks; !slices.ContainsFunc(lacks, func(l cloud.Lack) bool { return l.What == "secret IMAGES" }) {
		t.Errorf("the machine lacks %+v", lacks)
	}
	looks := w.looks()
	if e := w.entries(id, "finished"); len(e) != 1 {
		t.Fatalf("the gate ended with %s", e[1].Evidence)
	}
	w.write(filepath.Join(w.stage, "answered"), "")
	w.write(vault, builderValue+"\n")
	w.at("done", id)
	w.stop()
	if got := w.looks(); got != looks+1 || w.read("asked") != "asked\n" {
		t.Errorf("there were %d looks and then %d, and the question was asked as %q", looks, got, w.read("asked"))
	}
	if said := w.ok("log") + w.read("serve.log"); strings.Contains(said, builderValue) {
		t.Errorf("the value is told:\n%s", said)
	}
}

func TestASecretThatWasReadBeforeTheChangeIsHiddenAfterIt(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, copies)
	w.edit("satelle.toml", "[repositories.child]", "[secrets.IMAGES]\ncommand = \"vault\"\n\n[repositories.child]\nsecrets = [\"IMAGES\"]")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"image\"\nworkflow = \"image\"\n\n[depends]")
	w.write(w.path("workflows/image.toml"), "name = \"image\"\nstart = \"run\"\n[steps.run]\ncommand = \"image\"\nsecrets = [\"IMAGES\"]\npass = \"done\"\n[steps.done]\nend = true\n")
	w.script(w.path("scripts/vault"), `cat "$STAGE/vault"`)
	w.script(w.path("scripts/image"), `echo began >> "$STAGE/began"
while test -e "$STAGE/pause-image"; do sleep 0.1; done
echo "pushed with $IMAGES"`)
	w.commit(w.factory, "Name a secret")
	w.ok("apply")
	w.write(filepath.Join(w.stage, "vault"), builderValue+"\n")
	goOn := w.pause("image")
	id := w.story("Build", "a text", `category = "image"`, `repository = "child"`)
	w.serve()
	w.until("the script runs", func() bool { return w.read("began") != "" })
	w.must(os.Remove(filepath.Join(w.stage, "vault")))
	w.ok("update")
	w.runsAs(newer)
	goOn()
	w.at("done", id)
	w.stop()
	if said := w.ok("log"); !strings.Contains(said, "pushed with [hidden]") || strings.Contains(said, builderValue) || w.read("began") != "began\n" {
		t.Errorf("the script ran as %q, and the ledger says\n%s", w.read("began"), said)
	}
	if said := w.read("serve.log") + w.read("handed.json"); !strings.Contains(said, id) || strings.Contains(said, builderValue) {
		t.Errorf("serve handed over and says\n%s", said)
	}
	w.must(filepath.WalkDir(w.path("runtime"), func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), builderValue) {
			t.Errorf("%s holds the secret", path)
		}
		return err
	}))
}

func TestWhatServeInheritedReachesNoneOfItsChildren(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	f := w.small("small", oneCommand)
	const tells = `ls -l "/proc/$$/fd" | sed "s/^/NAME /" >> "$STAGE/files"` + "\n"
	f.script(f.path("scripts/small"), strings.ReplaceAll(tells, "NAME", "script"))
	f.commit(f.factory, "Name the files")
	f.ok("apply")
	id := f.story("One", "a text", "")
	f.wrapGit(strings.ReplaceAll(tells, "NAME", "git") + "exec \"$real\" \"$@\"\n")
	ps, err := exec.LookPath("ps")
	f.must(err)
	f.script(filepath.Join(f.stage, "bin", "ps"), strings.ReplaceAll(tells, "NAME", "ps")+"exec "+ps+" \"$@\"\n")
	f.write(f.path("runtime/handed.json"), `{"Form":1,"Serve":1}`)
	out, in, err := os.Pipe()
	f.must(err)
	defer in.Close()
	defer out.Close()
	pipe, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", out.Fd()))
	f.must(err)
	serve := f.command("serve")
	serve.ExtraFiles = []*os.File{out}
	f.must(serve.Start())
	defer func() {
		serve.Process.Signal(syscall.SIGTERM)
		serve.Wait()
	}()
	f.end(id)
	files := f.read("files")
	for _, name := range []string{"git ", "ps ", "script "} {
		if !strings.Contains(files, name) {
			t.Errorf("%swas not started", name)
		}
	}
	if strings.Contains(files, pipe) {
		t.Errorf("a child holds %s:\n%s", pipe, files)
	}
}
