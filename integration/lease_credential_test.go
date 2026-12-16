package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

// fakeMinter stands in for hub.LeaseExchange: it mints a distinct
// credential per (principal, item, epoch) and records each request.
type fakeMinter struct {
	mu    sync.Mutex
	calls []string
}

func (m *fakeMinter) LeaseCredential(_ context.Context, principal, item string, epoch uint64) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	call := fmt.Sprintf("%s %s %d", principal, item, epoch)
	m.calls = append(m.calls, call)
	return "sdat_lease_" + strings.ReplaceAll(call, " ", "_"), nil
}

func (m *fakeMinter) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}

// signedInHost gives this test a hubs.toml holding a person's sign-in and
// the driver principal's device grant, as a host running serve against a
// sign-in hub holds them, and returns both bearers.
func signedInHost(t *testing.T) (person, device string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	person, device = "sdat_PERSON_SIGN_IN_SECRET", "sdat_DRIVER_DEVICE_GRANT_SECRET"
	for _, c := range []hub.Credential{
		{Resource: "https://hub.example/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: person},
		{Resource: "https://hub.example/v1", Principal: "driver", Kind: hub.KindDevice, AccessToken: device},
	} {
		if err := hub.SaveCredential(c); err != nil {
			t.Fatal(err)
		}
	}
	return person, device
}

// dispatchOnce sweeps a new story through to its first session and waits
// until that session has presented and the driver has seen it end.
func (x *driverFixture) dispatchOnce(t *testing.T, p *inProcess, id string) {
	t.Helper()
	p.sweepUntil(t, t.Context(), id+" presented", 90*time.Second, func(s *factory.State) bool {
		it := s.Items[id]
		return it.Station != "backlog" && it.Station != "code" || it.Git != nil && it.Git.Presented != nil
	})
	waitFor(t, "the session's end", p.log.String, func() bool {
		return strings.Contains(p.log.String(), "session "+id+"-1 ended")
	})
}

func (x *driverFixture) given(t *testing.T, what, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.agentDir, fmt.Sprintf("%s-%s-1", what, id)))
	if err != nil {
		t.Fatalf("the session recorded no %s: %v", what, err)
	}
	return string(b)
}

func envValue(env, key string) (string, bool) {
	for _, line := range strings.Split(env, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return v, true
		}
	}
	return "", false
}

// AC1 (the driver's side), AC5: with a lease minter, the driver mints the
// session's credential for the agent principal, item and epoch it claimed,
// writes it to runtime/credentials/<item>-<epoch> with mode 0600 and passes
// it as SATELLE_TOKEN_FILE, replacing any bearer file the driver inherited.
// The session's environment and arguments hold no person sign-in and no
// device grant and name no hubs.toml. The file is removed once the session
// has ended.
func TestDriverHandsTheSessionOnlyItsLeaseCredential(t *testing.T) {
	x := driverRepo(t, false)
	person, device := signedInHost(t)
	inherited := filepath.Join(t.TempDir(), "driver.token")
	writeFile(t, inherited, device+"\n")
	t.Setenv("SATELLE_TOKEN_FILE", inherited) // a bearer file the driver itself was given
	id := x.story(t, "lease credential", "work")
	p := x.inProcess(t, nil)
	m := &fakeMinter{}
	p.d.Credentials = m
	x.dispatchOnce(t, p, id)

	if got := m.requests(); len(got) != 1 || got[0] != "claude "+id+" 1" {
		t.Fatalf("AC1: minted %v, want one credential for claude on %s epoch 1", got, id)
	}
	env, args := x.given(t, "env", id), x.given(t, "args", id)
	want := filepath.Join(x.project, "runtime", "credentials", id+"-1")
	if v, _ := envValue(env, "SATELLE_TOKEN_FILE"); v != want {
		t.Errorf("AC1: SATELLE_TOKEN_FILE=%q, want %q", v, want)
	}
	if tok := strings.TrimSpace(x.given(t, "token", id)); tok != "sdat_lease_claude_"+id+"_1" {
		t.Errorf("AC1: the session's credential is %q, not the minted one", tok)
	}
	if mode := strings.TrimSpace(x.given(t, "token-mode", id)); mode != "600" {
		t.Errorf("AC1: the credential file's mode is %s, want 600", mode)
	}
	for name, secret := range map[string]string{"a person's sign-in": person, "the driver's device grant": device, "hubs.toml": "hubs.toml"} {
		if strings.Contains(env, secret) || strings.Contains(args, secret) {
			t.Errorf("AC5: the session's environment or arguments hold %s", name)
		}
	}
	waitFor(t, "the credential's removal", p.log.String, func() bool {
		_, err := os.Stat(want)
		return os.IsNotExist(err)
	})
}

// AC6: token-file mode (no lease minter) leaves the session's environment
// as it always was: SATELLE_TOKEN_FILE passes through unchanged when the
// driver has one, and the driver writes no credential.
func TestTokenFileModeSessionEnvironmentUnchanged(t *testing.T) {
	x := driverRepo(t, false)
	tokenFile := filepath.Join(t.TempDir(), "hub.token")
	writeFile(t, tokenFile, "token-file-mode\n")
	t.Setenv("SATELLE_TOKEN_FILE", tokenFile)
	id := x.story(t, "token file mode", "work")
	p := x.inProcess(t, nil)
	x.dispatchOnce(t, p, id)

	if v, _ := envValue(x.given(t, "env", id), "SATELLE_TOKEN_FILE"); v != tokenFile {
		t.Errorf("AC6: SATELLE_TOKEN_FILE=%q, want the inherited %q", v, tokenFile)
	}
	if _, err := os.Stat(filepath.Join(x.project, "runtime", "credentials")); !os.IsNotExist(err) {
		t.Errorf("AC6: token-file mode wrote lease credentials: %v", err)
	}
}
