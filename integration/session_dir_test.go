package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
)

func sessionDirListing(t *testing.T, x *driverFixture, id string, epoch int) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.agentDir, fmt.Sprintf("sessiondir-%s-%d", id, epoch)))
	if err != nil {
		t.Fatalf("the session saw no session directory: %v", err)
	}
	return strings.Fields(string(b))
}

type launchedContext struct {
	Session, Context, Log string
}

func TestSessionDirAC1EachStorySessionStartsWithItsContextInADirectoryOfItsOwn(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	a := x.story(t, "first", "wait-peer")
	b := x.story(t, "second", "wait-peer")
	s, log := x.until(t, 6, func(s *factory.State) bool { return atJudge(a)(s) && atJudge(b)(s) })
	for _, id := range []string{a, b} {
		l := evidenceOf[launchedContext](t, s, factory.OpLaunch, id)
		dir := hook.SessionDir(filepath.Join(x.project, "runtime"), id, 1)
		if len(l) != 1 || l[0].Context != filepath.Join(dir, hook.SessionContextFile) || l[0].Log != filepath.Join(dir, hook.SessionLogFile) {
			t.Fatalf("AC1: %s launch: %+v\n%s", id, l, log)
		}
		if got := sessionDirListing(t, x, id, 1); !slices.Equal(got, []string{hook.SessionContextFile, hook.SessionLogFile}) {
			t.Fatalf("AC1: %s's session directory held %v at start", id, got)
		}
		env, err := os.ReadFile(filepath.Join(x.agentDir, "env-"+id+"-1"))
		if err != nil || !strings.Contains(string(env), hook.SessionDirEnv+"="+dir+"\n") {
			t.Fatalf("AC1: %s was not pointed at its session directory (%v):\n%s", id, err, env)
		}
	}
}

func TestSessionDirAC3AC4AnEndedSessionIsSweptToABlobAndTheNextStartsEmpty(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "rework", "broken-once")
	runtime := filepath.Join(x.project, "runtime")
	first, second := hook.SessionDir(runtime, id, 1), hook.SessionDir(runtime, id, 2)
	writeFile(t, filepath.Join(second, "left-before-launch"), "not the kernel's\n")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		_, err := os.Stat(first)
		return atJudge(id)(s) && s.Items[id].Epoch == 2 && os.IsNotExist(err)
	})

	stored, ok := s.SessionLogOf(id, 1)
	if !ok {
		t.Fatalf("AC3: the first session's log is not recorded on %s\n%s", id, log)
	}
	f, err := factory.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	body, err := f.Blob(stored.Log)
	if err != nil || !strings.Contains(string(body), "fake agent: "+id+" epoch 1") || stored.Session != hook.SessionName(id, 1) {
		t.Fatalf("AC3: the stored log %+v (%v):\n%s", stored, err, body)
	}

	got := sessionDirListing(t, x, id, 2)
	if !slices.Equal(got, []string{hook.SessionContextFile, hook.SessionLogFile}) {
		t.Fatalf("AC4: the second session's directory held %v at start", got)
	}
	rework := x.prompt(t, id, 2)
	if strings.Contains(rework, "written by epoch 1") {
		t.Fatalf("AC4: the second session's context carries the first session's own file:\n%s", rework)
	}
}
