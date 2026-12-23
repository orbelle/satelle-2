package integration

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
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
	m.makeFactory("trial", map[string]string{
		"satelle.toml":      settings("trial", "items = 1") + fmt.Sprintf("%q = []\n", person.Username) + box,
		"scripts/look":      keeps("gate", "echo it is so\n"),
		"scripts/add":       keeps("script", "echo \"$SATELLE_TITLE\" >> added\ngit add added\ngit commit -q -m added\n"),
		"scripts/box-check": "#!/bin/sh\ntest -e \"$STAGE/box-$SATELLE_REMOTE\"\n",
		"scripts/box-start": "#!/bin/sh\nset -eu\numask 077\nenv > \"$STAGE/given\"\nmv \"$STAGE/given\" \"$STAGE/box-$SATELLE_REMOTE\"\n",
		"scripts/box-stop":  "#!/bin/sh\ntouch \"$STAGE/stopped-$SATELLE_REMOTE\"\n",
	})
	m.works()
	goOn := w.pauses("first")
	kept := m.raise("The first", "Do it\nmake one made | changed")
	w.await("the machine works on the first story", func() bool { return m.status().workers() == 1 })
	finish := w.pauses(kept)
	goOn()
	id := m.raise("The second", "Do it\nmake two made | changed")

	given, remote := "", ""
	w.await("the factory starts a remote", func() bool {
		found, err := filepath.Glob(filepath.Join(w.stage, "box-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 1 {
			given, remote = readIf(t, found[0]), strings.TrimPrefix(filepath.Base(found[0]), "box-")
		}
		return given != ""
	})
	value := func(name string) string {
		t.Helper()
		found := regexp.MustCompile(`(?m)^` + name + `=(.+)$`).FindStringSubmatch(given)
		if found == nil {
			t.Fatalf("the start is not given %s", name)
		}
		return found[1]
	}
	pass := value("SATELLE_AGENT_SIGNIN_PASS")
	b := w.machine("box", w.newer)
	stand, err := exec.LookPath(filepath.Join(strings.Split(b.path, ":")[1], "claude"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(b.bin, "claude"), keeps("agent", "exec "+stand+" \"$@\"\n"))
	cloned := filepath.Join(b.home, "trial")
	starts := b.command("worker", "--start")
	starts.Env = append(starts.Env, "SATELLE_REMOTE="+value("SATELLE_REMOTE"), "SATELLE_SERVER="+value("SATELLE_SERVER"),
		"SATELLE_FACTORY_URL="+value("SATELLE_FACTORY_URL"), "SATELLE_FACTORY="+cloned)
	starts.Stdin = strings.NewReader(pass + "\n")
	b.serving = w.run(starts)
	w.await("the page shows the second story done", func() bool { return w.pageShows(id, "last") })
	b.factory = cloned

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
