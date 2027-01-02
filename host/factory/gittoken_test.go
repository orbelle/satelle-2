package factory_test

import (
	"fmt"
	"net/http"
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

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheTokenOfTheServerGoesOnlyToItsHostAndOnlyOverHttps(t *testing.T) {
	g := hosttest.GivesTokens(t)
	if said, err := g.Git("fill", "https", hosttest.Forge, ""); err != nil || !strings.Contains(said, "username=x-access-token\npassword="+hosttest.ServedToken+"\n") {
		t.Fatalf("git gets no token for its host: %v\n%s", err, said)
	}
	for _, other := range []string{"git.example", "git.example:443", "git.example:84430", "agit.example:8443", "example:8443", "git.example.evil:8443", "*"} {
		said, err := g.Git("fill", "https", other, "")
		if hosttest.Holds(t, err, "for "+hosttest.Forge+", and none for "+other); strings.Contains(said+err.Error(), hosttest.ServedToken) {
			t.Errorf("the host %s gets the token", other)
		}
	}
	before := g.Asked.Load()
	if said, err := g.Git("fill", "http", hosttest.Forge, ""); err == nil || strings.Contains(said, hosttest.ServedToken) || g.Asked.Load() != before {
		t.Errorf("over plain http git gets %q, and the server was asked %d times", said, g.Asked.Load()-before)
	}
	g.Host = ""
	said, err := g.Git("fill", "https", hosttest.Forge, "")
	if hosttest.Holds(t, err, "it needs a newer satelle-server"); strings.Contains(said+err.Error(), hosttest.ServedToken) {
		t.Error("a token without a host is given")
	}
}

func TestWhatGitIsSignedInWithComesBeforeATokenOfTheServer(t *testing.T) {
	g, w := hosttest.GivesTokens(t), hosttest.NewTrial(t)
	for _, setting := range []string{"credential", "credential \"https://" + hosttest.Forge + "\""} {
		told := g.HasHelper(setting, `username=ann\npassword=her-own\n`)
		before := g.Asked.Load()
		said, err := g.Git("fill", "https", hosttest.Forge, "")
		if err != nil || !strings.Contains(said, "username=ann\npassword=her-own\n") || g.Asked.Load() != before {
			t.Errorf("with a helper under %s git gets %q, %v, and the server was asked %d times", setting, said, err, g.Asked.Load()-before)
		}
		told()
		for does, reaches := range map[string]string{"approve": "does store\n", "reject": "does erase\n"} {
			_, err := g.Git(does, "https", hosttest.Forge, "username=ann\npassword=her-own\n")
			hosttest.Must(t, err)
			if got := told(); !strings.Contains(got, reaches) || !strings.Contains(got, "password=her-own\n") {
				t.Errorf("after %s the helper under %s was told %q", does, setting, got)
			}
		}
		told = g.HasHelper(setting, "")
		if said, err := g.Git("fill", "https", hosttest.Forge, ""); err != nil || !strings.Contains(said, hosttest.ServedToken) {
			t.Errorf("where the helper under %s has nothing git gets %q, %v", setting, said, err)
		}
		_, err = g.Git("approve", "https", hosttest.Forge, "username=x-access-token\npassword="+hosttest.ServedToken+"\n")
		hosttest.Must(t, err)
		if got := told(); !strings.Contains(got, "does get\n") || strings.Contains(got, hosttest.ServedToken) {
			t.Errorf("the helper under %s was told %q", setting, got)
		}
	}
	t.Run("the first clone", func(t *testing.T) {
		g := hosttest.GivesTokens(t)
		var user atomic.Pointer[string]
		host := g.Serves(filepath.Dir(w.Root), func(name string, _ *http.Request) { user.Store(&name) })
		from := host + "/factory/.git"
		t.Setenv("SATELLE_FACTORY_URL", from)
		t.Setenv("SATELLE_FACTORY", filepath.Join(t.TempDir(), "factory"))
		hosttest.Must(t, factory.Starting{Step: factory.StepBring}.Keep())
		for _, setting := range []string{"credential", "credential \"" + host + "\""} {
			for _, c := range []struct {
				gives, want string
				asks        bool
			}{
				{`username=ann\npassword=her-own\n`, "ann", false},
				{"", factory.AsToken, true},
			} {
				g.HasHelper(setting, c.gives)
				user.Store(nil)
				before, root := g.Asked.Load(), filepath.Join(t.TempDir(), "factory")
				hosttest.Must(t, factory.Start{From: from, Root: root}.Bring(t.Context()))
				if got := user.Load(); got == nil || *got != c.want || (g.Asked.Load() != before) != c.asks || !factory.Exists(filepath.Join(root, factory.Folder, factory.ConfigFile)) {
					t.Errorf("with a helper under %s that gives %q the clone is not by %s, or the server was asked %d times", setting, c.gives, c.want, g.Asked.Load()-before)
				}
			}
		}
	})
}

func TestGitAsksTheServerOnlyOnAStartedWorkerWithoutATokenOfItsOwn(t *testing.T) {
	for name, value := range map[string]string{factory.GitToken: "a-token-of-its-own", "SATELLE_SERVER": "", "SATELLE_FACTORY_URL": "", "SATELLE_FACTORY": ""} {
		t.Run(name, func(t *testing.T) {
			g := hosttest.GivesTokens(t)
			told := g.HasHelper("credential", "")
			t.Setenv(name, value)
			host := hosttest.Forge
			if name == factory.GitToken {
				host = "git.example"
			}
			said, err := g.Git("fill", "https", host, "")
			if err == nil || g.Asked.Load() != 0 {
				t.Errorf("git gets %q, and the server was asked %d times", said, g.Asked.Load())
			}
			if got := told(); !strings.Contains(got, "does get\n") {
				t.Errorf("the helper of the machine was told %q", got)
			}
		})
	}
}

func TestAnAgentGetsNoGitTokenOfTheServerAndAScriptDoes(t *testing.T) {
	hosttest.GivesGh(t, "", "")
	g := hosttest.GivesTokens(t)
	g.Lasts.Store(int64(time.Hour))
	bin, at := t.TempDir(), t.TempDir()
	program, err := os.Executable()
	hosttest.Must(t, err)
	asks := "for as in env 'env -u SATELLE_SESSION' 'env -u SATELLE_SESSION SATELLE_FACTORY=" + at + "' 'env -u SATELLE_SESSION -u SATELLE_FACTORY'; do\nprintf 'protocol=https\\nhost=" + hosttest.Forge + "\\n\\n' | GIT_TERMINAL_PROMPT=0 $as git credential fill >> '" + at + "/got' 2>&1 || true\n$as gh auth token --hostname " + hosttest.Forge + " >> '" + at + "/got-gh' 2>&1 || true\ndone\ngit --version > '" + at + "/works'\nenv > '" + at + "/env'\n"
	links := "mkdir -p '" + at + "/own'\nln -sf '" + program + "' '" + at + "/own/gh'\nenv -u SATELLE_SESSION SATELLE_GH_SIGNIN='" + at + "/own' '" + at + "/own/gh' auth token --hostname " + hosttest.Forge + " >> '" + at + "/got-gh' 2>&1 || true\n"
	hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\n"+asks+links+"echo '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	hosttest.AtHome(t)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	got := func(who string, want bool) {
		t.Helper()
		if said := hosttest.Read(t, at, "got"); strings.Contains(said, hosttest.ServedToken) != want {
			t.Errorf("%s gets from git %q", who, said)
		}
		if said := hosttest.Read(t, at, "got-gh"); strings.Contains(said, hosttest.ServedToken) != want {
			t.Errorf("%s gets from gh %q", who, said)
		}
		if said := hosttest.Read(t, at, "works"); !strings.HasPrefix(said, "git version") {
			t.Errorf("git of %s says %q", who, said)
		}
		if said := hosttest.Read(t, at, "env"); !strings.Contains(said, "PATH=") || strings.Contains(said, hosttest.ServedToken) || strings.Contains(said, factory.GitAsks+"=") != want {
			t.Errorf("the environment of %s holds the token, is not there, or does not fit what it may ask serve", who)
		}
		hosttest.Must(t, os.Remove(filepath.Join(at, "env")))
		hosttest.Must(t, os.Remove(filepath.Join(at, "got")))
		hosttest.Must(t, os.Remove(filepath.Join(at, "got-gh")))
		hosttest.Must(t, os.Remove(filepath.Join(at, "works")))
	}
	for _, names := range []bool{false, true} {
		of := " of a factory without secrets"
		if names {
			of = " of a factory that names secrets"
		}
		w := hosttest.NewTrial(t)
		t.Setenv("SATELLE_FACTORY", w.Root)
		w.Edit("scripts/vet", "set -eu", "set -eu\n"+asks+"exit 0\n")
		if names {
			w.Vault("echo the-secret-of-the-pool-2718")
		} else {
			hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Ask")
		}
		w.ApplyNow()
		w.Starts(factory.Begun{})
		w.KeepsToken()
		w.Story("sto_1", "child")
		source, err := w.Source()
		hosttest.Must(t, err)
		for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
			if r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Gate: gate, Source: source}); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			got("the script of "+who+of, true)
		}
		w.WordPasses("vet")
		got("the script of a word"+of, true)
		agent, err := w.Agent(t.Context(), "", "coder")
		hosttest.Must(t, err)
		c, err := w.Config(t.Context())
		hosttest.Must(t, err)
		if r, err := w.QuestionAgent(t.Context(), "coder", agent, c, false); err != nil || r.Verdict != engine.Passed {
			t.Fatalf("%+v %v", r, err)
		}
		got("an agent"+of, false)
		check := c
		check.Machine.Check = "vet"
		hosttest.Must(t, w.CheckScript(t.Context(), check))
		got("the script of machine.check"+of, false)
		w.Read(t.Context(), "OTHER", factory.Secret{Command: filepath.Join(w.Root, factory.Folder, "scripts", "vet")})
		got("the script of a secret"+of, false)
		if names {
			c.Pool = &factory.Pool{Command: "vet", Secret: "BUILDER"}
			if r := w.CallsPool(t.Context(), c, factory.PoolAsk{Act: "start"}); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			got("the script of pool.command"+of, false)
		}
	}
	k := factory.GitKept.Load()
	for who, c := range map[string]struct{ pid, word string }{"with another word": {strconv.Itoa(os.Getpid()), "another"}, "at another process": {strconv.Itoa(os.Getppid()), k.Word}} {
		if runtime.GOOS != "linux" && c.word == k.Word {
			continue
		}
		t.Setenv(factory.GitAsks, c.pid+" "+c.word+" "+k.Socket())
		if answer, err := factory.AsksServe(t.Context(), factory.GitAsked{Does: "get", Host: hosttest.Forge}); answer.Token != "" || answer.Fault == "" && err == nil {
			t.Errorf("%s serve says %+v, %v", who, answer, err)
		}
	}
	before := g.Asked.Load()
	t.Setenv("SATELLE_SESSION", "one")
	said, err := g.Git("fill", "https", hosttest.Forge, "")
	if hosttest.Holds(t, err, "an agent gets no git token of the server"); said != "" || g.Asked.Load() != before {
		t.Errorf("in the session of an agent git gets %q", said)
	}
	link := filepath.Join(at, "own", "gh")
	cmd := exec.Command(link, "auth", "token", "--hostname", hosttest.Forge)
	cmd.Env = append(os.Environ(), factory.GhSignIn+"="+filepath.Dir(link))
	if said, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(said), "no oauth token found") || g.Asked.Load() != before {
		t.Errorf("in the session of an agent gh gets %q, %v", said, err)
	}
}

func TestGitInACommandOfAStartedWorkerSignsInWithItsTokenOnlyForTheHostOfTheFactory(t *testing.T) {
	const token, own = "the-token-for-git-2718", "the-own-token-of-the-machine"
	const from = "https://" + hosttest.Forge + "/acme/trial.git"
	at := "https://" + hosttest.Forge
	for name, c := range map[string]struct {
		from             string
		names, gate      bool
		noToken, notHere bool
		given, other     []string
	}{
		"a step, and the factory names secrets": {from: from, names: true, given: []string{at}, other: []string{"http://" + hosttest.Forge, "https://git.example", "https://git.example:443", "https://other.example:8443"}},
		"a gate, and the factory names secrets": {from: from, names: true, gate: true, given: []string{at}, other: []string{"http://" + hosttest.Forge}},
		"a step, and no secret is named":        {from: from, given: []string{at}, other: []string{"http://" + hosttest.Forge, "https://other.example:8443"}},
		"a gate, and no secret is named":        {from: from, gate: true, given: []string{at}, other: []string{"http://" + hosttest.Forge}},
		"an address in capitals":                {from: "https://Git.Example/acme/trial.git", names: true, given: []string{"https://git.example", "https://Git.Example", "https://GIT.EXAMPLE"}, other: []string{at}},
		"over http":                             {from: "http://" + hosttest.Forge + "/acme/trial.git", names: true, other: []string{at, "http://" + hosttest.Forge}},
		"over ssh":                              {from: "git@git.example:acme/trial.git", names: true, other: []string{"https://git.example"}},
		"no token was given":                    {from: from, names: true, noToken: true, other: []string{at}},
		"a gate, and no token was given":        {from: from, names: true, gate: true, noToken: true, other: []string{at}},
		"not started as a worker":               {from: from, names: true, notHere: true, other: []string{at}},
		"not started, and no secret is named":   {from: from, notHere: true, other: []string{at}},
	} {
		t.Run(name, func(t *testing.T) {
			g := hosttest.GivesTokens(t)
			t.Setenv("SATELLE_FACTORY_URL", c.from)
			if !c.noToken {
				t.Setenv(factory.GitToken, token)
			}
			t.Setenv(factory.GitCount, "1")
			t.Setenv(factory.GitKey+"0", "satelle.probe")
			t.Setenv(factory.GitValue+"0", "holds")
			w := hosttest.NewTrial(t)
			if c.names {
				w.Vault("echo x")
			}
			if !c.notHere {
				w.Starts(factory.Begun{})
			}
			told, asked := t.TempDir(), slices.Concat(c.given, c.other)
			var names []string
			script := "printf %s \"${SATELLE_GIT_SIGNIN-}\" > '" + told + "/folder'\ngit config satelle.probe > '" + told + "/probe' || true\n"
			for i, address := range asked {
				protocol, host, _ := strings.Cut(address, "://")
				names = append(names, strconv.Itoa(i))
				script += fmt.Sprintf("printf 'protocol=%s\\nhost=%s\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill > '%s/%d' 2>&1 || true\n", protocol, host, told, i)
			}
			w.Edit("scripts/vet", "set -eu", "set -eu\n"+script+"exit 0")
			hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Ask git")
			w.ApplyNow()
			w.Story("sto_1", "child")
			source, err := w.Source()
			hosttest.Must(t, err)
			a := engine.Action{Item: "sto_1", Command: "vet", Source: source}
			if c.gate {
				a.Gate = "vet"
			}
			g.HasHelper("credential", `username=ann\npassword=`+own+`\n`)
			if r := w.Runner(w.RunCommand).Run(t.Context(), a); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			has := func(who string) {
				t.Helper()
				for i, address := range asked {
					want := "username=ann\npassword=" + own + "\n"
					if i < len(c.given) {
						want = "username=x-access-token\npassword=" + token + "\n"
					}
					if said := hosttest.Read(t, told, strconv.Itoa(i)); !strings.Contains(said, want) {
						t.Errorf("for %s git of %s gets %q and not %q", address, who, said, want)
					}
				}
				if n := g.Asked.Load(); n != 0 {
					t.Errorf("the server was asked %d times", n)
				}
				if got := hosttest.Read(t, told, "probe"); got != "holds\n" {
					t.Errorf("a setting of git from the environment is %q in a command", got)
				}
				if folder := hosttest.Read(t, told, "folder"); (folder != "") != (len(c.given) != 0) || folder != "" && factory.Exists(folder) {
					t.Errorf("the folder of the sign-in of %s is %q, and is left: %v", who, folder, factory.Exists(folder))
				}
			}
			has("the command")
			for _, name := range append(slices.Clone(names), "probe", "folder") {
				hosttest.Must(t, os.Remove(filepath.Join(told, name)))
			}
			w.WordPasses("vet")
			has("the script of a word")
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
			g, root := hosttest.GivesTokens(t), t.TempDir()
			t.Setenv(factory.GitToken, token)
			t.Setenv("SATELLE_FACTORY", root)
			if c.starting {
				hosttest.Must(t, factory.Starting{Step: factory.StepBring}.Keep())
			}
			if c.started {
				hosttest.Write(t, filepath.Join(root, factory.Folder, "runtime", factory.StartedFile), "{}")
			}
			given := c.starting || c.started
			said, err := g.Git("fill", "https", hosttest.Forge, "")
			if (err == nil) != given || strings.Contains(said, "username=x-access-token\npassword="+token+"\n") != given {
				t.Errorf("git gets %q, %v", said, err)
			}
			for _, other := range [][2]string{{"http", hosttest.Forge}, {"https", "git.example"}, {"https", "other.example:8443"}} {
				if said, err := g.Git("fill", other[0], other[1], ""); err == nil || strings.Contains(said+err.Error(), token) {
					t.Errorf("for %s://%s git gets %q, %v", other[0], other[1], said, err)
				}
			}
			told := g.HasHelper("credential", `username=ann\npassword=her-own\n`)
			said, err = g.Git("fill", "https", hosttest.Forge, "")
			if hosttest.Must(t, err); strings.Contains(said, "password=her-own\n") == given || strings.Contains(told(), "does get\n") == given {
				t.Errorf("beside a helper of the machine git gets %q", said)
			}
			if n := g.Asked.Load(); n != 0 {
				t.Errorf("the server was asked %d times", n)
			}
		})
	}
}
