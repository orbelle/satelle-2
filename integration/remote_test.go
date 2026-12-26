package integration

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const box = `[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
most = 1
after = "1s"
idle = "1h"
life = "2h"
silent = "1h"
every = "1s"
limit = "1m"
tries = 1
`

func readIf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func keepsWhatItIsGiven() map[string]string {
	return map[string]string{
		"scripts/box-check": "#!/bin/sh\ntest -e \"$STAGE/box-$SATELLE_REMOTE\"\n",
		"scripts/box-start": "#!/bin/sh\nset -eu\numask 077\nenv > \"$STAGE/given-$SATELLE_REMOTE\"\nmv \"$STAGE/given-$SATELLE_REMOTE\" \"$STAGE/box-$SATELLE_REMOTE\"\n",
		"scripts/box-stop":  "#!/bin/sh\ntouch \"$STAGE/stopped-$SATELLE_REMOTE\"\nrm -f \"$STAGE/box-$SATELLE_REMOTE\"\n",
	}
}

func (w *world) startsWith(b *machine, given string, more ...string) (pass string) {
	w.t.Helper()
	value := func(name string) string {
		w.t.Helper()
		found := regexp.MustCompile(`(?m)^` + name + `=(.+)$`).FindStringSubmatch(given)
		if found == nil {
			w.t.Fatalf("the start is not given %s", name)
		}
		return found[1]
	}
	starts := b.command("worker", "--start")
	starts.Env = append(append(slices.Clone(starts.Env), "SATELLE_REMOTE="+value("SATELLE_REMOTE"), "SATELLE_SERVER="+value("SATELLE_SERVER"),
		"SATELLE_FACTORY_URL="+value("SATELLE_FACTORY_URL"), "SATELLE_FACTORY="+filepath.Join(b.home, "trial")), more...)
	pass = value("SATELLE_AGENT_SIGNIN_PASS")
	starts.Stdin = strings.NewReader(pass + "\n")
	b.serving = w.run(starts)
	return pass
}

func (w *world) nextRemote() (given, remote string) {
	w.t.Helper()
	w.await("the factory starts a remote", func() bool {
		found, err := filepath.Glob(filepath.Join(w.stage, "box-*"))
		if err != nil {
			w.t.Fatal(err)
		}
		if len(found) == 1 {
			given, remote = readIf(w.t, found[0]), strings.TrimPrefix(filepath.Base(found[0]), "box-")
		}
		return given != ""
	})
	return given, remote
}

func TestARemoteThatAFactoryStartsSignsInWithItsPassDoesAStoryAndIsShutOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	keeps := func(name, does string) string {
		return "#!/bin/sh\nset -eu\nenv > \"$STAGE/env-" + name + "\"\n" + does
	}
	person, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	m := w.machine("laptop", w.newer)
	files := map[string]string{
		"satelle.toml": settings("trial", "items = 1") + fmt.Sprintf("%q = []\n", person.Username) + box,
		"scripts/look": keeps("gate", "echo it is so\n"),
		"scripts/add":  keeps("script", "echo \"$SATELLE_TITLE\" >> added\ngit add added\ngit commit -q -m added\n"),
	}
	maps.Copy(files, keepsWhatItIsGiven())
	m.makeFactory("trial", files)
	m.works()
	goOn := w.pauses("first")
	kept := m.raise("The first", "Do it\nmake one made | changed")
	w.await("the machine works on the first story", func() bool { return m.status().workers() == 1 })
	finish := w.pauses(kept)
	goOn()
	id := m.raise("The second", "Do it\nmake two made | changed")

	given, remote := w.nextRemote()
	b := w.machine("box", w.newer)
	stand, err := exec.LookPath(filepath.Join(strings.Split(b.path, ":")[1], "claude"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(b.bin, "claude"), keeps("agent", "exec "+stand+" \"$@\"\n"))
	cloned := filepath.Join(b.home, "trial")
	pass := w.startsWith(b, given, "SATELLE_MACHINE_TYPE=dedicated")
	w.await("the page shows the second story done", func() bool { return w.pageShows(id, "last") })
	b.factory = cloned
	w.await("status says that the box is dedicated and the laptop is not", func() bool {
		said := m.ok("status")
		return regexp.MustCompile(`(?m)^  .*  machine_type dedicated`).MatchString(said) && strings.Contains(said, "\nmachine_type balanced\n")
	})

	places := map[string]string{"what the prime says": m.serving.Said(), "what the remote says": b.serving.Said(),
		"satelle log on the prime": m.ok("log", "--json"), "satelle log on the remote": b.ok("log", "--json")}
	for _, name := range []string{"agent", "script", "gate"} {
		env := readIf(t, filepath.Join(w.stage, "env-"+name))
		if !strings.Contains(env, "\nHOME="+b.home+"\n") && !strings.HasPrefix(env, "HOME="+b.home+"\n") {
			t.Errorf("the %s of the second story did not run on the remote:\n%s", name, env)
		}
		if strings.Contains(env, "SATELLE_AGENT_SIGNIN") {
			t.Errorf("the environment of the %s names a sign-in", name)
		}
		places["the environment of the "+name] = env
	}
	for where, text := range places {
		if text == "" || strings.Contains(text, pass) {
			t.Errorf("%s holds the pass, or is empty", where)
		}
	}
	out, err := fixtureCommand(t, "grep", "-rlF", "-e", pass, filepath.Dir(b.bin)).CombinedOutput()
	if left, ok := err.(*exec.ExitError); !ok || left.ExitCode() != 1 {
		t.Errorf("the pass is on the disk of the remote, or that cannot be searched: %v\n%s", err, out)
	}

	m.ok("remote", "stop", remote)
	w.await("the remote says that it is shut out", func() bool { return strings.Contains(b.serving.Said(), "is no longer good") })
	w.await("its stop is run", func() bool {
		_, err := os.Stat(filepath.Join(w.stage, "stopped-"+remote))
		return err == nil
	})
	b.factory = ""
	finish()
	w.await("the first story ends on the machine that began it", func() bool { return m.ended(kept, id) })
	w.endedOnce(m.log(), kept, id)
}

func TestARemoteWhoseAgentKeyIsRefusedIsEndedAndTheNextOneDoesTheStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	const wrong, right = "the-wrong-key-of-the-coder", "the-right-key-of-the-coder"
	m := w.machine("laptop", w.newer)
	files := map[string]string{
		"satelle.toml": settings("trial", "items = 1") + fmt.Sprintf("%q = []\n", person.Username) + box,
		"agents.toml":  coder + "sign_in = [\"CODER_KEY\"]\n",
	}
	maps.Copy(files, keepsWhatItIsGiven())
	m.makeFactory("trial", files)
	m.works()
	goOn := w.pauses("first")
	kept := m.raise("The first", "Do it\nmake one made | changed")
	w.await("the machine works on the first story", func() bool { return m.status().workers() == 1 })
	finish := w.pauses(kept)
	goOn()
	id := m.raise("The second", "Do it\nmake two made | changed")
	comes := func(name, given, key string) *machine {
		b := w.machine(name, w.newer)
		stand, err := exec.LookPath(filepath.Join(strings.Split(b.path, ":")[1], "claude"))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(b.bin, "claude"), "#!/bin/sh\ntest \"$CODER_KEY\" != "+wrong+" || { echo '{\"type\":\"result\",\"is_error\":true,\"result\":\"Invalid API key\"}'; exit 1; }\nexec "+stand+" \"$@\"\n")
		w.startsWith(b, given, "CODER_KEY="+key)
		return b
	}

	given, refused := w.nextRemote()
	bad := comes("bad", given, wrong)
	w.await("the stop of the remote is run", func() bool { return readIf(t, filepath.Join(w.stage, "box-"+refused)) == "" })
	w.stop(bad.serving)
	places := map[string]string{"satelle status": m.ok("status"), "satelle log": m.ok("log", "--json")}
	for where, text := range places {
		if !strings.Contains(text, "CODER_KEY was refused by claude") || !strings.Contains(text, "Invalid API key") || strings.Contains(text, wrong) {
			t.Errorf("%s does not name the key and who refused it, or holds its value:\n%s", where, text)
		}
	}
	if n := m.log().times(id, "started", "first"); n != 0 {
		t.Errorf("the second story was started %d times before a remote had joined", n)
	}

	m.ok("remote", "start", "box")
	given, _ = w.nextRemote()
	comes("good", given, right)
	w.await("the page shows the second story done", func() bool { return w.pageShows(id, "last") })
	finish()
	w.await("the first story ends", func() bool { return m.ended(kept, id) })
	w.endedOnce(m.log(), kept, id)
}
