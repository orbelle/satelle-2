package host

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	servedToken = "the-token-of-the-server-1618"
	forge       = "git.example:8443"
)

type tokens struct {
	t      *testing.T
	dir    string
	host   string
	token  string
	why    atomic.Pointer[string]
	status atomic.Int32
	lasts  atomic.Int64
	bad    atomic.Pointer[string]
	asked  atomic.Int32
	ends   func()
}

func (g *tokens) says(status int, why string) {
	g.status.Store(int32(status))
	g.why.Store(&why)
}

func tokenNumber(n int32) string { return fmt.Sprintf("%s-%d", servedToken, n) }

func givesTokens(t *testing.T) *tokens {
	t.Helper()
	g := &tokens{t: t, dir: t.TempDir(), host: forge, token: servedToken}
	g.status.Store(http.StatusBadGateway)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var asked cloud.AskGitToken
		if err := json.NewDecoder(r.Body).Decode(&asked); err != nil || r.URL.Path != cloud.GitTokenPath || asked.Factory != "trial" || r.Header.Get("Authorization") != "Bearer the-sign-in" {
			t.Errorf("the server is asked %s for %+v: %v", r.URL.Path, asked, err)
		}
		n := g.asked.Add(1)
		if why := g.why.Load(); why != nil {
			w.WriteHeader(int(g.status.Load()))
			json.NewEncoder(w).Encode(cloud.Fault{Text: *why})
			return
		}
		if lasts := time.Duration(g.lasts.Load()); lasts != 0 {
			json.NewEncoder(w).Encode(cloud.GitToken{Token: tokenNumber(n), Ends: time.Now().Add(lasts), Host: g.host})
			return
		}
		json.NewEncoder(w).Encode(cloud.GitToken{Token: g.token, Host: g.host})
	}))
	t.Cleanup(server.Close)
	g.ends = server.Close
	config := t.TempDir()
	signed, err := json.Marshal(client.SignIn{Server: server.URL, Hub: server.URL, Token: "the-sign-in", Work: true, Factory: "trial"})
	must(t, err)
	write(t, filepath.Join(config, "satelle", "sign-ins", url.PathEscape(server.URL)+".json"), string(signed))
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("SATELLE_SERVER", server.URL)
	t.Setenv("SATELLE_FACTORY_URL", "https://"+forge+"/acme/trial.git")
	t.Setenv(gitToken, "")
	root := t.TempDir()
	write(t, filepath.Join(root, folder, "runtime", startedFile), "{}")
	t.Setenv("SATELLE_FACTORY", root)
	return g
}

func (g *tokens) serves(dir string, saw func(user string, r *http.Request)) (address string) {
	t := g.t
	t.Helper()
	serve := gitBackend(t, dir)
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, password, _ := r.BasicAuth()
		if bad := g.bad.Load(); password != "her-own" && !strings.HasPrefix(password, servedToken) || bad != nil && password == *bad {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		saw(name, r)
		serve.ServeHTTP(w, r)
	}))
	t.Cleanup(host.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	write(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw})))
	t.Setenv("GIT_SSL_CAINFO", ca)
	g.host = host.Listener.Addr().String()
	return host.URL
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
	g, w := givesTokens(t), newTrial(t)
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
	t.Run("the first clone", func(t *testing.T) {
		g := givesTokens(t)
		var user atomic.Pointer[string]
		host := g.serves(filepath.Dir(w.Root), func(name string, _ *http.Request) { user.Store(&name) })
		from := host + "/factory/.git"
		t.Setenv("SATELLE_FACTORY_URL", from)
		t.Setenv("SATELLE_FACTORY", filepath.Join(t.TempDir(), "factory"))
		must(t, Starting{Step: stepBring}.keep())
		for _, setting := range []string{"credential", "credential \"" + host + "\""} {
			for _, c := range []struct {
				gives, want string
				asks        bool
			}{
				{`username=ann\npassword=her-own\n`, "ann", false},
				{"", asToken, true},
			} {
				g.hasHelper(setting, c.gives)
				user.Store(nil)
				before, root := g.asked.Load(), filepath.Join(t.TempDir(), "factory")
				must(t, Start{From: from, Root: root}.bring(t.Context()))
				if got := user.Load(); got == nil || *got != c.want || (g.asked.Load() != before) != c.asks || !exists(filepath.Join(root, folder, configFile)) {
					t.Errorf("with a helper under %s that gives %q the clone is not by %s, or the server was asked %d times", setting, c.gives, c.want, g.asked.Load()-before)
				}
			}
		}
	})
}

func TestGitAsksTheServerOnlyOnAStartedWorkerWithoutATokenOfItsOwn(t *testing.T) {
	for name, value := range map[string]string{gitToken: "a-token-of-its-own", "SATELLE_SERVER": "", "SATELLE_FACTORY_URL": "", "SATELLE_FACTORY": ""} {
		t.Run(name, func(t *testing.T) {
			g := givesTokens(t)
			told := g.hasHelper("credential", "")
			t.Setenv(name, value)
			host := forge
			if name == gitToken {
				host = "git.example"
			}
			said, err := g.git("fill", "https", host, "")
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
	virtually(t, func(t *testing.T) {
		givesGh(t, "", "")
		g := givesTokens(t)
		g.lasts.Store(int64(time.Hour))
		bin, at := t.TempDir(), t.TempDir()
		program, err := os.Executable()
		must(t, err)
		asks := "for as in env 'env -u SATELLE_SESSION' 'env -u SATELLE_SESSION SATELLE_FACTORY=" + at + "' 'env -u SATELLE_SESSION -u SATELLE_FACTORY'; do\nprintf 'protocol=https\\nhost=" + forge + "\\n\\n' | GIT_TERMINAL_PROMPT=0 $as git credential fill >> '" + at + "/got' 2>&1 || true\n$as gh auth token --hostname " + forge + " >> '" + at + "/got-gh' 2>&1 || true\ndone\ngit --version > '" + at + "/works'\nenv > '" + at + "/env'\n"
		links := "mkdir -p '" + at + "/own'\nln -sf '" + program + "' '" + at + "/own/gh'\nenv -u SATELLE_SESSION SATELLE_GH_SIGNIN='" + at + "/own' '" + at + "/own/gh' auth token --hostname " + forge + " >> '" + at + "/got-gh' 2>&1 || true\n"
		write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\n"+asks+links+"echo '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
		atHome(t)
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		got := func(who string, want bool) {
			t.Helper()
			if said := read(t, at, "got"); strings.Contains(said, servedToken) != want {
				t.Errorf("%s gets from git %q", who, said)
			}
			if said := read(t, at, "got-gh"); strings.Contains(said, servedToken) != want {
				t.Errorf("%s gets from gh %q", who, said)
			}
			if said := read(t, at, "works"); !strings.HasPrefix(said, "git version") {
				t.Errorf("git of %s says %q", who, said)
			}
			if said := read(t, at, "env"); !strings.Contains(said, "PATH=") || strings.Contains(said, servedToken) || strings.Contains(said, gitAsks+"=") != want {
				t.Errorf("the environment of %s holds the token, is not there, or does not fit what it may ask serve", who)
			}
			must(t, os.Remove(filepath.Join(at, "env")))
			must(t, os.Remove(filepath.Join(at, "got")))
			must(t, os.Remove(filepath.Join(at, "got-gh")))
			must(t, os.Remove(filepath.Join(at, "works")))
		}
		for _, names := range []bool{false, true} {
			of := " of a factory without secrets"
			if names {
				of = " of a factory that names secrets"
			}
			w := newTrial(t)
			t.Setenv("SATELLE_FACTORY", w.Root)
			w.edit("scripts/vet", "set -eu", "set -eu\n"+asks+"exit 0\n")
			if names {
				w.vault("echo the-secret-of-the-pool-2718")
			} else {
				git(t, w.Root, "commit", "--quiet", "-am", "Ask")
			}
			w.apply()
			w.starts(begun{})
			w.keepsToken()
			w.story("sto_1", "child")
			source, err := w.source()
			must(t, err)
			for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
				if r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Gate: gate, Source: source}); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				got("the script of "+who+of, true)
			}
			w.wordPasses("vet")
			got("the script of a word"+of, true)
			agent, err := w.agent(t.Context(), "", "coder")
			must(t, err)
			c, err := w.Config(t.Context())
			must(t, err)
			if r, err := w.question(t.Context(), "coder", agent, c, false); err != nil || r.Verdict != engine.Passed {
				t.Fatalf("%+v %v", r, err)
			}
			got("an agent"+of, false)
			check := c
			check.Machine.Check = "vet"
			must(t, w.checkScript(t.Context(), check))
			got("the script of machine.check"+of, false)
			w.read(t.Context(), "OTHER", Secret{Command: filepath.Join(w.Root, folder, "scripts", "vet")})
			got("the script of a secret"+of, false)
			if names {
				c.Pool = &Pool{Command: "vet", Secret: "BUILDER"}
				if r := w.callsPool(t.Context(), c, poolAsk{Act: "start"}); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				got("the script of pool.command"+of, false)
			}
		}
		k := gitKept.Load()
		for who, c := range map[string]struct{ pid, word string }{"with another word": {strconv.Itoa(os.Getpid()), "another"}, "at another process": {strconv.Itoa(os.Getppid()), k.Word}} {
			if runtime.GOOS != "linux" && c.word == k.Word {
				continue
			}
			t.Setenv(gitAsks, c.pid+" "+c.word+" "+k.socket())
			if answer, err := asksServe(t.Context(), gitAsked{Does: "get", Host: forge}); answer.Token != "" || answer.Fault == "" && err == nil {
				t.Errorf("%s serve says %+v, %v", who, answer, err)
			}
		}
		before := g.asked.Load()
		t.Setenv("SATELLE_SESSION", "one")
		said, err := g.git("fill", "https", forge, "")
		if holds(t, err, "an agent gets no git token of the server"); said != "" || g.asked.Load() != before {
			t.Errorf("in the session of an agent git gets %q", said)
		}
		link := filepath.Join(at, "own", "gh")
		cmd := exec.Command(link, "auth", "token", "--hostname", forge)
		cmd.Env = append(os.Environ(), ghSignIn+"="+filepath.Dir(link))
		if said, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(said), "no oauth token found") || g.asked.Load() != before {
			t.Errorf("in the session of an agent gh gets %q, %v", said, err)
		}
	})
}

func TestGitInACommandOfAStartedWorkerSignsInWithItsTokenOnlyForTheHostOfTheFactory(t *testing.T) {
	const token, own = "the-token-for-git-2718", "the-own-token-of-the-machine"
	const from = "https://" + forge + "/acme/trial.git"
	at := "https://" + forge
	for name, c := range map[string]struct {
		from             string
		names, gate      bool
		noToken, notHere bool
		given, other     []string
	}{
		"a step, and the factory names secrets": {from: from, names: true, given: []string{at}, other: []string{"http://" + forge, "https://git.example", "https://git.example:443", "https://other.example:8443"}},
		"a gate, and the factory names secrets": {from: from, names: true, gate: true, given: []string{at}, other: []string{"http://" + forge}},
		"a step, and no secret is named":        {from: from, given: []string{at}, other: []string{"http://" + forge, "https://other.example:8443"}},
		"a gate, and no secret is named":        {from: from, gate: true, given: []string{at}, other: []string{"http://" + forge}},
		"an address in capitals":                {from: "https://Git.Example/acme/trial.git", names: true, given: []string{"https://git.example", "https://Git.Example", "https://GIT.EXAMPLE"}, other: []string{at}},
		"over http":                             {from: "http://" + forge + "/acme/trial.git", names: true, other: []string{at, "http://" + forge}},
		"over ssh":                              {from: "git@git.example:acme/trial.git", names: true, other: []string{"https://git.example"}},
		"no token was given":                    {from: from, names: true, noToken: true, other: []string{at}},
		"a gate, and no token was given":        {from: from, names: true, gate: true, noToken: true, other: []string{at}},
		"not started as a worker":               {from: from, names: true, notHere: true, other: []string{at}},
		"not started, and no secret is named":   {from: from, notHere: true, other: []string{at}},
	} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				g := givesTokens(t)
				t.Setenv("SATELLE_FACTORY_URL", c.from)
				if !c.noToken {
					t.Setenv(gitToken, token)
				}
				t.Setenv(gitCount, "1")
				t.Setenv(gitKey+"0", "satelle.probe")
				t.Setenv(gitValue+"0", "holds")
				w := newTrial(t)
				if c.names {
					w.vault("echo x")
				}
				if !c.notHere {
					w.starts(begun{})
				}
				told, asked := t.TempDir(), slices.Concat(c.given, c.other)
				var names []string
				script := "printf %s \"${SATELLE_GIT_SIGNIN-}\" > '" + told + "/folder'\ngit config satelle.probe > '" + told + "/probe' || true\n"
				for i, address := range asked {
					protocol, host, _ := strings.Cut(address, "://")
					names = append(names, strconv.Itoa(i))
					script += fmt.Sprintf("printf 'protocol=%s\\nhost=%s\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill > '%s/%d' 2>&1 || true\n", protocol, host, told, i)
				}
				w.edit("scripts/vet", "set -eu", "set -eu\n"+script+"exit 0")
				git(t, w.Root, "commit", "--quiet", "-am", "Ask git")
				w.apply()
				w.story("sto_1", "child")
				source, err := w.source()
				must(t, err)
				a := engine.Action{Item: "sto_1", Command: "vet", Source: source}
				if c.gate {
					a.Gate = "vet"
				}
				g.hasHelper("credential", `username=ann\npassword=`+own+`\n`)
				if r := w.runner(w.command).Run(t.Context(), a); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				has := func(who string) {
					t.Helper()
					for i, address := range asked {
						want := "username=ann\npassword=" + own + "\n"
						if i < len(c.given) {
							want = "username=x-access-token\npassword=" + token + "\n"
						}
						if said := read(t, told, strconv.Itoa(i)); !strings.Contains(said, want) {
							t.Errorf("for %s git of %s gets %q and not %q", address, who, said, want)
						}
					}
					if n := g.asked.Load(); n != 0 {
						t.Errorf("the server was asked %d times", n)
					}
					if got := read(t, told, "probe"); got != "holds\n" {
						t.Errorf("a setting of git from the environment is %q in a command", got)
					}
					if folder := read(t, told, "folder"); (folder != "") != (len(c.given) != 0) || folder != "" && exists(folder) {
						t.Errorf("the folder of the sign-in of %s is %q, and is left: %v", who, folder, exists(folder))
					}
				}
				has("the command")
				for _, name := range append(slices.Clone(names), "probe", "folder") {
					must(t, os.Remove(filepath.Join(told, name)))
				}
				w.wordPasses("vet")
				has("the script of a word")
			})
		})
	}
}

func TestSatellesOwnGitSignsInWithTheTokenOfAStartedWorkerWithoutAHelper(t *testing.T) {
	const token = "the-token-for-git-2718"
	for name, c := range map[string]struct{ starting, started bool }{
		"while it starts":         {starting: true},
		"once it has started":     {started: true},
		"not started as a worker": {},
	} {
		t.Run(name, func(t *testing.T) {
			g, root := givesTokens(t), t.TempDir()
			t.Setenv(gitToken, token)
			t.Setenv("SATELLE_FACTORY", root)
			if c.starting {
				must(t, Starting{Step: stepBring}.keep())
			}
			if c.started {
				write(t, filepath.Join(root, folder, "runtime", startedFile), "{}")
			}
			given := c.starting || c.started
			said, err := g.git("fill", "https", forge, "")
			if (err == nil) != given || strings.Contains(said, "username=x-access-token\npassword="+token+"\n") != given {
				t.Errorf("git gets %q, %v", said, err)
			}
			for _, other := range [][2]string{{"http", forge}, {"https", "git.example"}, {"https", "other.example:8443"}} {
				if said, err := g.git("fill", other[0], other[1], ""); err == nil || strings.Contains(said+err.Error(), token) {
					t.Errorf("for %s://%s git gets %q, %v", other[0], other[1], said, err)
				}
			}
			told := g.hasHelper("credential", `username=ann\npassword=her-own\n`)
			said, err = g.git("fill", "https", forge, "")
			if must(t, err); strings.Contains(said, "password=her-own\n") == given || strings.Contains(told(), "does get\n") == given {
				t.Errorf("beside a helper of the machine git gets %q", said)
			}
			if n := g.asked.Load(); n != 0 {
				t.Errorf("the server was asked %d times", n)
			}
		})
	}
}
