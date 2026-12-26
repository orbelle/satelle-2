package host

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	servedToken = "the-token-of-the-server-1618"
	forge       = "git.example:8443"
)

type tokens struct {
	t     *testing.T
	dir   string
	host  string
	asked atomic.Int32
}

func givesTokens(t *testing.T) *tokens {
	t.Helper()
	g := &tokens{t: t, dir: t.TempDir(), host: forge}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked cloud.AskGitToken
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || r.URL.Path != cloud.GitTokenPath || asked.Factory != "trial" || r.Header.Get("Authorization") != "Bearer the-sign-in" {
			t.Errorf("the server is asked %s for %+v: %v", r.URL.Path, asked, err)
		}
		g.asked.Add(1)
		json.NewEncoder(w).Encode(cloud.GitToken{Token: servedToken, Host: g.host})
	}))
	t.Cleanup(server.Close)
	config := t.TempDir()
	signed, err := json.Marshal(client.SignIn{Server: server.URL, Hub: server.URL, Token: "the-sign-in", Work: true, Factory: "trial"})
	must(t, err)
	write(t, filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server.URL)+".json"), string(signed))
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("SATELLE_SERVER", server.URL)
	t.Setenv("SATELLE_FACTORY_URL", "https://"+forge+"/acme/trial.git")
	t.Setenv(gitToken, "")
	return g
}

func (g *tokens) git(does, protocol, host, more string) (string, error) {
	return tree{dir: g.dir}.feed(g.t.Context(), "protocol="+protocol+"\nhost="+host+"\n"+more+"\n", "credential", does)
}

func (g *tokens) hasHelper(setting, gives string) (told func() string) {
	g.t.Helper()
	at := g.t.TempDir()
	program, seen, config := filepath.Join(at, "helper"), filepath.Join(at, "seen"), filepath.Join(at, "gitconfig")
	write(g.t, program, "#!/bin/sh\n{ echo \"does $1\"; cat; } >> '"+seen+"'\ntest \"$1\" != get || printf '"+gives+"'\n")
	must(g.t, os.Chmod(program, 0o755))
	write(g.t, config, "["+setting+"]\n\thelper = "+program+"\n")
	g.t.Setenv("GIT_CONFIG_GLOBAL", config)
	return func() string {
		text, err := os.ReadFile(seen)
		if err != nil && !os.IsNotExist(err) {
			g.t.Fatal(err)
		}
		os.Remove(seen)
		return string(text)
	}
}

func TestTheTokenOfTheServerGoesOnlyToItsHostAndOnlyOverHttps(t *testing.T) {
	g := givesTokens(t)
	if said, err := g.git("fill", "https", forge, ""); err != nil || !strings.Contains(said, "username=x-access-token\npassword="+servedToken+"\n") {
		t.Fatalf("git gets no token for its host: %v\n%s", err, said)
	}
	for _, other := range []string{"git.example", "git.example:443", "git.example:84430", "agit.example:8443", "example:8443", "git.example.evil:8443", "*"} {
		said, err := g.git("fill", "https", other, "")
		if holds(t, err, "for "+forge+", and none for "+other); strings.Contains(said+err.Error(), servedToken) {
			t.Errorf("the host %s gets the token", other)
		}
	}
	before := g.asked.Load()
	if said, err := g.git("fill", "http", forge, ""); err == nil || strings.Contains(said, servedToken) || g.asked.Load() != before {
		t.Errorf("over plain http git gets %q, and the server was asked %d times", said, g.asked.Load()-before)
	}
	g.host = ""
	said, err := g.git("fill", "https", forge, "")
	if holds(t, err, "it needs a newer satelle-server"); strings.Contains(said+err.Error(), servedToken) {
		t.Error("a token without a host is given")
	}
}

func TestWhatGitIsSignedInWithComesBeforeATokenOfTheServer(t *testing.T) {
	g := givesTokens(t)
	for _, setting := range []string{"credential", "credential \"https://" + forge + "\""} {
		told := g.hasHelper(setting, `username=ann\npassword=her-own\n`)
		before := g.asked.Load()
		said, err := g.git("fill", "https", forge, "")
		if err != nil || !strings.Contains(said, "username=ann\npassword=her-own\n") || g.asked.Load() != before {
			t.Errorf("with a helper under %s git gets %q, %v, and the server was asked %d times", setting, said, err, g.asked.Load()-before)
		}
		told()
		for does, reaches := range map[string]string{"approve": "does store\n", "reject": "does erase\n"} {
			_, err := g.git(does, "https", forge, "username=ann\npassword=her-own\n")
			must(t, err)
			if got := told(); !strings.Contains(got, reaches) || !strings.Contains(got, "password=her-own\n") {
				t.Errorf("after %s the helper under %s was told %q", does, setting, got)
			}
		}
		told = g.hasHelper(setting, "")
		if said, err := g.git("fill", "https", forge, ""); err != nil || !strings.Contains(said, servedToken) {
			t.Errorf("where the helper under %s has nothing git gets %q, %v", setting, said, err)
		}
		_, err = g.git("approve", "https", forge, "username=x-access-token\npassword="+servedToken+"\n")
		must(t, err)
		if got := told(); !strings.Contains(got, "does get\n") || strings.Contains(got, servedToken) {
			t.Errorf("the helper under %s was told %q", setting, got)
		}
	}
}

func TestGitAsksTheServerOnlyOnAStartedWorkerWithoutATokenOfItsOwn(t *testing.T) {
	for name, value := range map[string]string{gitToken: "a-token-of-its-own", "SATELLE_SERVER": "", "SATELLE_FACTORY_URL": ""} {
		t.Run(name, func(t *testing.T) {
			g := givesTokens(t)
			told := g.hasHelper("credential", "")
			t.Setenv(name, value)
			said, err := g.git("fill", "https", forge, "")
			if err == nil || g.asked.Load() != 0 {
				t.Errorf("git gets %q, and the server was asked %d times", said, g.asked.Load())
			}
			if got := told(); !strings.Contains(got, "does get\n") {
				t.Errorf("the helper of the machine was told %q", got)
			}
		})
	}
}

func TestAnAgentGetsNoGitTokenOfTheServerAndAScriptDoes(t *testing.T) {
	g := givesTokens(t)
	bin, at := t.TempDir(), t.TempDir()
	asks := "printf 'protocol=https\\nhost=" + forge + "\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill > '" + at + "/got' 2>&1 || true\ngit --version > '" + at + "/works'\n"
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\n"+asks+"echo '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	atHome(t)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	got := func(who string, want bool) {
		t.Helper()
		if said := read(t, at, "got"); strings.Contains(said, servedToken) != want {
			t.Errorf("%s gets from git %q", who, said)
		}
		if said := read(t, at, "works"); !strings.HasPrefix(said, "git version") {
			t.Errorf("git of %s says %q", who, said)
		}
		must(t, os.Remove(filepath.Join(at, "got")))
		must(t, os.Remove(filepath.Join(at, "works")))
	}
	for _, names := range []bool{false, true} {
		w := newTrial(t)
		w.edit("scripts/vet", "set -eu", "set -eu\n"+asks)
		if names {
			w.vault("echo x")
		} else {
			git(t, w.Root, "commit", "--quiet", "-am", "Ask")
		}
		w.apply()
		w.starts(begun{})
		w.story("sto_1", "child")
		source, err := w.source()
		must(t, err)
		if r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: source}); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if names {
			got("a script of a factory that names secrets", false)
			continue
		}
		got("a script", true)
		agent, err := w.agent(t.Context(), "", "coder")
		must(t, err)
		c, err := w.Config(t.Context())
		must(t, err)
		if r, err := w.question(t.Context(), "coder", agent, c); err != nil || r.Verdict != engine.Passed {
			t.Fatalf("%+v %v", r, err)
		}
		got("an agent", false)
	}
	before := g.asked.Load()
	t.Setenv("SATELLE_SESSION", "one")
	said, err := g.git("fill", "https", forge, "")
	if holds(t, err, "an agent gets no git token of the server"); said != "" || g.asked.Load() != before {
		t.Errorf("in the session of an agent git gets %q", said)
	}
}
