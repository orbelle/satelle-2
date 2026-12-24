package host

import (
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func (s Start) isWell(t *testing.T, want string, well bool) {
	t.Helper()
	if phase, is := s.Well(); phase != want || is != well {
		t.Errorf("it is %q and well %v, and not %q and %v", phase, is, want, well)
	}
}

func TestEachStepOfTheStartHasItsPhaseAndKeepsItsFaultToItself(t *testing.T) {
	atHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	s := Start{Root: t.TempDir()}
	must(t, s.Forget())
	s.isWell(t, signingIn, true)
	for step, phase := range map[string]string{stepSignIn: "signing in", stepBring: "cloning", stepJoin: "joining", stepEquip: "installing"} {
		must(t, Starting{Step: step, Fault: "https://git.example/factory.git refused the-secret"}.keep())
		s.isWell(t, phase, true)
	}
	must(t, os.MkdirAll(filepath.Dir(s.pulseFile()), 0o755))
	must(t, pulse{Out: true}.keep(s.pulseFile()))
	must(t, Starting{Step: stepBring}.keep())
	s.isWell(t, "cloning", true)
	must(t, s.Forget())
	s.isWell(t, "signing in", true)
}

func TestAStartedWorkerIsNotWellOnceItsSignInIsRefused(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	person := s.member(w, false)
	_, err := person.Join(t.Context(), person.server, "")
	must(t, err)
	at := w.clone()
	m, b := s.forWork(at)
	_, err = m.Join(t.Context(), m.server, "")
	must(t, err)
	at.starts(begun{})
	m.serve()
	m.says("this machine is prime under number")
	start := Start{Root: m.Root}
	m.until("it is well and works", func() bool { phase, well := start.Well(); return phase == "working" && well })
	page := b.Open(m.server + "/keys")
	mark := regexp.MustCompile(`name="key" value="([^"]+)"`).FindStringSubmatch(page.Body)
	if mark == nil {
		t.Fatalf("the page shows no key:\n%s", page.Body)
	}
	b.Submit(page, "/keys", url.Values{"key": {html.UnescapeString(mark[1])}})
	m.until("it is signed out and not well", func() bool { phase, well := start.Well(); return phase == "signed out" && !well })
}

func TestAWorkerWhoseServeStandsStillIsNotWell(t *testing.T) {
	t.Parallel()
	s := Start{Root: t.TempDir()}
	must(t, os.MkdirAll(filepath.Dir(s.pulseFile()), 0o755))
	for ago, want := range map[time.Duration]string{9 * time.Minute: "working", 11 * time.Minute: "standing still"} {
		must(t, pulse{}.keep(s.pulseFile()))
		then := time.Now().Add(-ago)
		must(t, os.Chtimes(s.pulseFile(), then, then))
		s.isWell(t, want, want == "working")
	}
}
