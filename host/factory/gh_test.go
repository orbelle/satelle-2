package factory_test

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestGhInACommandSignsInWithTheGitTokenOnlyForTheHostOfTheFactory(t *testing.T) {
	const token, own, before = "the-token-for-git-2718", "the-own-token-of-the-step", "the-token-from-before"
	const atGitHub = "https://github.com/team/factory.git"
	for name, c := range map[string]struct {
		from, box, secret string
		plain, noToken    bool
		notStarted, gate  bool
		apart             bool
		want              map[string]string
	}{
		"a step, and the factory names secrets":           {from: atGitHub, want: map[string]string{"github.com": token, "tenant.ghe.com": "", "git.example.com": ""}},
		"a step of one factory among several":             {from: atGitHub, apart: true, want: map[string]string{"github.com": token, "tenant.ghe.com": ""}},
		"a gate, and the factory names secrets":           {from: atGitHub, gate: true, want: map[string]string{"github.com": token, "tenant.ghe.com": "", "git.example.com": ""}},
		"a step, and the machine has a token of its own":  {from: atGitHub, plain: true, box: "GH_TOKEN", want: map[string]string{"github.com": token, "tenant.ghe.com": ""}},
		"a gate, and the machine has a token of its own":  {from: atGitHub, plain: true, box: "GITHUB_TOKEN", gate: true, want: map[string]string{"github.com": token, "tenant.ghe.com": ""}},
		"another address, with a port":                    {from: "https://Git.Example.com:8443/team/factory.git", want: map[string]string{"git.example.com:8443": token, "git.example.com": "", "other.example.com": "", "github.com": ""}},
		"over http":                                       {from: "http://git.example.com/factory.git", want: map[string]string{"git.example.com": "", "github.com": ""}},
		"over ssh":                                        {from: "git@github.com:team/factory.git", want: map[string]string{"github.com": ""}},
		"the step has GH_TOKEN as its secret":             {from: atGitHub, secret: "GH_TOKEN", want: map[string]string{"github.com": own}},
		"the gate has GITHUB_TOKEN as its secret":         {from: atGitHub, secret: "GITHUB_TOKEN", gate: true, want: map[string]string{"github.com": own}},
		"no token was given":                              {from: atGitHub, noToken: true, want: map[string]string{"github.com": before}},
		"no token was given, and the machine has its own": {from: atGitHub, noToken: true, plain: true, box: "GH_TOKEN", want: map[string]string{"github.com": "the-token-of-the-machine"}},
		"not started as a worker":                         {from: atGitHub, notStarted: true, want: map[string]string{"github.com": before}},
		"not started as a worker, and it has its own":     {from: atGitHub, notStarted: true, plain: true, box: "GH_TOKEN", want: map[string]string{"github.com": "the-token-of-the-machine"}},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.GivesGh(t, token, c.from)
			if c.noToken {
				t.Setenv(factory.GitToken, "")
			}
			if c.box != "" {
				t.Setenv(c.box, "the-token-of-the-machine")
			}
			settings, at := t.TempDir(), t.TempDir()
			in := t.TempDir()
			if c.apart {
				t.Setenv("TMPDIR", in)
				t.Setenv(factory.IsApart, "1")
			}
			as := c.noToken || c.notStarted
			if as {
				hosttest.Write(t, filepath.Join(settings, "hosts.yml"), `{"github.com":{"oauth_token":"`+before+`"}}`)
				t.Setenv("GH_CONFIG_DIR", settings)
			}
			w := hosttest.NewTrial(t)
			names := slices.Sorted(maps.Keys(c.want))
			w.Edit("scripts/vet", "set -eu", "printf %s \"$GH_CONFIG_DIR\" > "+at+"/folder\nfor name in "+strings.Join(names, " ")+"; do\n\tgh auth token --hostname $name > "+at+"/$name\ndone\nexit 0")
			if c.plain {
				hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Ask gh")
			} else {
				w.Vault("echo " + own)
			}
			a := engine.Action{Item: "sto_1", Command: "vet"}
			if c.gate {
				a.Gate = "vet"
			}
			if c.secret != "" {
				w.Edit(factory.ConfigFile, "[secrets.BUILDER]", "[secrets."+c.secret+"]")
				w.Edit(factory.ConfigFile, `secrets = ["BUILDER"]`, `secrets = ["`+c.secret+`"]`)
				hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Name it")
				a.Secrets = []string{c.secret}
			}
			w.ApplyNow()
			w.Story("sto_1", "child")
			if !c.notStarted {
				w.Starts(factory.Begun{})
			}
			var err error
			a.Source, err = w.Source()
			hosttest.Must(t, err)
			if r := w.Runner(w.RunCommand).Run(t.Context(), a); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			has := func(who string) {
				t.Helper()
				for _, name := range names {
					if got := strings.TrimSpace(hosttest.Read(t, at, name)); got != c.want[name] {
						t.Errorf("gh of %s has %q for %s and not %q", who, got, name, c.want[name])
					}
					hosttest.Must(t, os.Remove(filepath.Join(at, name)))
				}
				if folder := hosttest.Read(t, at, "folder"); as && folder != settings {
					t.Errorf("gh of %s has the settings %q and not those from before", who, folder)
				} else if !as && folder != "" && factory.Exists(folder) {
					t.Errorf("%s is left by %s", folder, who)
				}
				if folder := hosttest.Read(t, at, "folder"); c.apart && filepath.Dir(folder) != in {
					t.Errorf("gh of %s has its sign-in in %s and not in %s", who, folder, in)
				}
				hosttest.Must(t, os.Remove(filepath.Join(at, "folder")))
			}
			has("the command")
			if c.secret == "" {
				w.WordPasses("vet")
				has("the script of a word")
			}
		})
	}
}

func withoutGh(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		programs, _ := os.ReadDir(dir)
		for _, p := range programs {
			if p.Name() != "gh" {
				os.Symlink(filepath.Join(dir, p.Name()), filepath.Join(bin, p.Name()))
			}
		}
	}
	t.Setenv("PATH", bin)
}

func TestGhInAScriptSignsInWithTheTokenOfTheServerWhereNothingElseSignsItIn(t *testing.T) {
	const own = "the-own-token-of-somebody"
	served := map[string]string{hosttest.Forge: hosttest.ServedToken, "git.example": "", "github.com": "", "tenant.ghe.com": ""}
	kept := map[string]string{hosttest.Forge: own}
	none := map[string]string{hosttest.Forge: ""}
	for name, c := range map[string]struct {
		from, why, secret, box, hosts string
		names, notStarted, noGh       bool
		want                          map[string]string
		asks                          bool
	}{
		"a factory without secrets":                        {want: served, asks: true},
		"a factory that names secrets":                     {names: true, want: served, asks: true},
		"the address of the factory is over ssh":           {from: "git@git.example:acme/trial.git", want: served, asks: true},
		"a secret signs gh in":                             {names: true, secret: "GH_ENTERPRISE_TOKEN", want: kept},
		"the environment of the machine signs gh in":       {box: "GH_ENTERPRISE_TOKEN", want: kept},
		"gh is signed in on the machine":                   {hosts: `"` + hosttest.Forge + `": {"oauth_token":"` + own + `"}`, want: kept},
		"gh is signed in on the machine, and it is ssh":    {from: "git@git.example:acme/trial.git", hosts: `"` + hosttest.Forge + `": {"oauth_token":"` + own + `"}`, want: kept, asks: true},
		"gh is signed in on the machine for another place": {hosts: `"other.example": {"oauth_token":"` + own + `"}`, want: map[string]string{hosttest.Forge: hosttest.ServedToken, "other.example": own}, asks: true},
		"the server gives none":                            {why: "the factory is not connected", want: none, asks: true},
		"a script without gh":                              {why: "the factory is not connected"},
		"not started as a worker":                          {notStarted: true, want: none},
		"a machine without gh":                             {noGh: true, want: none},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.GivesGh(t, "", "")
			g := hosttest.GivesTokens(t)
			if c.why != "" {
				g.Says(http.StatusConflict, c.why)
			}
			if c.from != "" {
				t.Setenv("SATELLE_FACTORY_URL", c.from)
			}
			if c.box != "" {
				t.Setenv(c.box, own)
			}
			if c.noGh {
				withoutGh(t)
			}
			settings, at := t.TempDir(), t.TempDir()
			hosttest.Write(t, filepath.Join(settings, factory.HostsFile), c.hosts)
			t.Setenv(factory.GhConfig, settings)
			w := hosttest.NewTrial(t)
			if c.names {
				w.Vault("echo " + own)
			}
			a := engine.Action{Item: "sto_1", Command: "vet"}
			if c.secret != "" {
				w.Edit(factory.ConfigFile, "[secrets.BUILDER]", "[secrets."+c.secret+"]")
				w.Edit(factory.ConfigFile, `secrets = ["BUILDER"]`, `secrets = ["`+c.secret+`"]`)
				a.Secrets = []string{c.secret}
			}
			names := slices.Sorted(maps.Keys(c.want))
			a.Source = w.ChangesVet("printf %s \"${SATELLE_GH_SIGNIN-}\" > '" + at + "/folder'\ncommand -v gh > '" + at + "/which' || true\nfor name in " + strings.Join(names, " ") + "; do\n\tgh auth token --hostname $name > '" + at + "'/$name || true\ndone\n")
			if !c.notStarted {
				w.Starts(factory.Begun{})
			}
			has := func(who string) {
				t.Helper()
				for _, name := range names {
					if got := strings.TrimSpace(hosttest.Read(t, at, name)); got != c.want[name] {
						t.Errorf("gh of %s has %q for %s and not %q", who, got, name, c.want[name])
					}
				}
				if asked := g.Asked.Swap(0) != 0; asked != c.asks {
					t.Errorf("for %s the server was asked: %v", who, asked)
				}
				if folder := hosttest.Read(t, at, "folder"); (folder == "") != (c.notStarted || c.noGh) || folder != "" && factory.Exists(folder) {
					t.Errorf("the folder of the sign-in of %s is %q, and is left: %v", who, folder, factory.Exists(folder))
				}
				if which := hosttest.Read(t, at, "which"); (which == "") != c.noGh {
					t.Errorf("%s finds gh at %q", who, which)
				}
			}
			for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
				a.Gate = gate
				if r := w.Runner(w.RunCommand).Run(t.Context(), a); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				has(who)
			}
			if c.secret == "" {
				w.WordPasses("vet")
				has("a word")
			}
		})
	}
}

func TestAScriptThatSignsGhInKeepsItsOwnSignIn(t *testing.T) {
	hosttest.GivesGh(t, "", "")
	g := hosttest.GivesTokens(t)
	bin, settings, notes := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "notes")
	hosttest.Write(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho \"$* in $GH_CONFIG_DIR\" >> '"+notes+"'\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "gh"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv(factory.GhConfig, settings)
	w := hosttest.NewTrial(t)
	source := w.ChangesVet("gh auth login --with-token\ngh config set prompt disabled\n")
	w.Starts(factory.Begun{})
	if r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: source}); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if got, want := hosttest.Read(t, filepath.Dir(notes), "notes"), "auth login --with-token in "+settings+"\nconfig set prompt disabled in "+settings+"\n"; got != want || g.Asked.Load() != 0 {
		t.Errorf("gh is called as\n%sand not as\n%s, and the server was asked %d times", got, want, g.Asked.Load())
	}
}

func TestATokenOfTheServerThatAScriptGivesAwayIsHidden(t *testing.T) {
	for name, c := range map[string]struct {
		does   string
		raises bool
		word   bool
	}{
		"in its last line":    {does: "echo \"signed in with $token\"\n"},
		"in a story":          {does: "printf 'title = \"signed in with %s\"\nrepository = \"child\"\n' \"$token\" > \"$SATELLE_RAISE/1.toml\"\n", raises: true},
		"in why a word fails": {does: "echo \"signed in with $token\"\nexit 1\n", word: true},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.GivesGh(t, "", "")
			g := hosttest.GivesTokens(t)
			g.Token = "the-token " + name
			w := hosttest.NewTrial(t)
			source := w.ChangesVet("token=$(gh auth token --hostname " + hosttest.Forge + ")\n" + c.does)
			w.Starts(factory.Begun{})
			said := ""
			if c.word {
				config, err := w.Config(t.Context())
				hosttest.Must(t, err)
				if err = w.OffersWord(t.Context(), config, "vet"); err != nil {
					said = err.Error()
				}
			} else {
				a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "vet", Source: source, Revision: w.RevisionOf("sto_1")}
				if c.raises {
					a.Raises = &engine.Raises{Workflows: []string{"delivery"}, Most: 1}
				}
				r := w.Runner(w.RunCommand).Run(t.Context(), a)
				if said = r.Reason; c.raises && r.Stories != nil {
					said = r.Stories.New[0].Title
				}
			}
			if !strings.Contains(said, "signed in with "+factory.Hidden) || strings.Contains(said, g.Token) {
				t.Errorf("it is seen as %q", said)
			}
		})
	}
}
