package factory_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

const listsEnv = "GO_TEST_LISTS_TO"

func namesIn(env []string) (names []string) {
	for _, e := range env {
		if name, _, is := strings.Cut(e, "="); is {
			names = append(names, name)
		}
	}
	return names
}

func TestARunThatListsItsEnvironment(t *testing.T) {
	if to := os.Getenv(listsEnv); to != "" {
		hosttest.Write(t, to, strings.Join(os.Environ(), "\x00"))
	}
}

func TestNoVariableThatACommandOfAStartedWorkerGetsReachesATest(t *testing.T) {
	own := namesIn(os.Environ())
	hosttest.GivesTokens(t)
	t.Setenv(factory.GitToken, "the-token-for-git-2718")
	at := t.TempDir()
	w := hosttest.NewTrial(t)
	w.Edit("scripts/vet", "set -eu", "set -eu\ncat /proc/$$/environ > '"+at+"/given'\nexit 0")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Tell the environment")
	w.ApplyNow()
	w.Starts(factory.Begun{})
	w.Story("sto_1", "child")
	source, err := w.Source()
	hosttest.Must(t, err)
	if r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: source}); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	env := strings.Split(strings.TrimSuffix(hosttest.Read(t, at, "given"), "\x00"), "\x00")
	given := slices.DeleteFunc(namesIn(env), func(name string) bool { return slices.Contains(own, name) })
	for _, name := range []string{"SATELLE_ITEM", "SATELLE_FACTORY", "SATELLE_SERVER", factory.GitSignIn, factory.GitCount, "GH_CONFIG_DIR"} {
		if !slices.Contains(given, name) {
			t.Errorf("%s is not given to the command, or was in the environment of this test before", name)
		}
	}
	run := exec.Command(os.Args[0], "-test.run=^TestARunThatListsItsEnvironment$", "-test.count=1", "-test.timeout=5m")
	run.Env = append(env, listsEnv+"="+filepath.Join(at, "found"), "TMPDIR="+at)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	found := namesIn(strings.Split(hosttest.Read(t, at, "found"), "\x00"))
	for _, name := range given {
		if slices.Contains(found, name) {
			t.Errorf("a test can read %s of the worker that it runs on", name)
		}
	}
}
