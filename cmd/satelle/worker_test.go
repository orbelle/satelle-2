package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	bin := filepath.Join(w.stage, "bin")
	w.script(filepath.Join(bin, "ssh"), "touch \"$STAGE/ssh-ran\"\nexit 255\n")
	w.env = append(w.env, "PATH="+bin+":"+w.shellPath())
	w.refused("satelle COMMAND", "worker")
	w.refused("satelle COMMAND", "worker", "one", "two")
	w.refused("satelle COMMAND", "worker", "--trust")
	for _, name := range []string{"-oProxyCommand=x", "", "a b", "a\n"} {
		w.refused("is not the ssh name of a machine", "worker", name)
	}
	w.refused("is run over ssh by satelle worker MACHINE", "worker", "--here")
	w.refused("a worker cannot start: set SATELLE_AGENT_SIGNIN_KEY, SATELLE_FACTORY, SATELLE_FACTORY_URL, SATELLE_SERVER", "worker", "--start")
	out, err := w.run("worker", "nuc")
	if err == nil {
		t.Error("a build that is no release makes a worker")
	}
	for _, want := range []string{"this program is no release", "fix: satelle update", "this factory has not joined a server", "fix: satelle login URL && satelle join",
		w.child + " has no git remote", "fix: git -C " + w.child + " remote add origin ADDRESS", "nuc is not a whole worker yet"} {
		if !strings.Contains(out, want) {
			t.Errorf("it does not say %q:\n%s", want, out)
		}
	}
	w.git(w.child, "remote", "add", "origin", "https://ann:hidden-word@git.example/child.git")
	base := w.env
	w.env = append(w.env, "SATELLE_RELEASE_BASE=https://ann:hidden-word@mirror.example")
	out, _ = w.run("worker", "nuc")
	if !strings.Contains(out, "the address of repository child holds a sign-in") || !strings.Contains(out, "the address of SATELLE_RELEASE_BASE holds a sign-in") || strings.Contains(out, "hidden-word") {
		t.Errorf("of an address with a sign-in it says:\n%s", out)
	}
	w.env = append(base, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	w.refused("worker is refused: this is an agent's session", "worker", "nuc")
	w.refused("worker is refused: this is an agent's session", "worker", "--here")
	w.refused("worker is refused: this is an agent's session", "worker", "--start")
	if _, err := os.Stat(filepath.Join(w.stage, "ssh-ran")); err == nil {
		t.Error("ssh was run before all of this was right")
	}
	w.factory = w.stage
	w.env = base
	w.refused("is not in a factory", "worker", "nuc")
}
