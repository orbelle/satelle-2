package host

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func givesGh(t *testing.T, token, from string) {
	t.Helper()
	bin := t.TempDir()
	write(t, filepath.Join(bin, "gh"), testutil.Gh)
	must(t, os.Chmod(filepath.Join(bin, "gh"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, name := range ghTokens {
		t.Setenv(name, "")
	}
	t.Setenv("GH_CONFIG_DIR", "")
	t.Setenv(gitToken, token)
	t.Setenv("SATELLE_FACTORY_URL", from)
}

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
			virtually(t, func(t *testing.T) {
				givesGh(t, token, c.from)
				if c.noToken {
					t.Setenv(gitToken, "")
				}
				if c.box != "" {
					t.Setenv(c.box, "the-token-of-the-machine")
				}
				settings, at := t.TempDir(), t.TempDir()
				in := t.TempDir()
				if c.apart {
					t.Setenv("TMPDIR", in)
					t.Setenv(isApart, "1")
				}
				as := c.noToken || c.notStarted
				if as {
					write(t, filepath.Join(settings, "hosts.yml"), `{"github.com":{"oauth_token":"`+before+`"}}`)
					t.Setenv("GH_CONFIG_DIR", settings)
				}
				w := newTrial(t)
				names := slices.Sorted(maps.Keys(c.want))
				w.edit("scripts/vet", "set -eu", "printf %s \"$GH_CONFIG_DIR\" > "+at+"/folder\nfor name in "+strings.Join(names, " ")+"; do\n\tgh auth token --hostname $name > "+at+"/$name\ndone\nexit 0")
				if c.plain {
					git(t, w.Root, "commit", "--quiet", "-am", "Ask gh")
				} else {
					w.vault("echo " + own)
				}
				a := engine.Action{Item: "sto_1", Command: "vet"}
				if c.gate {
					a.Gate = "vet"
				}
				if c.secret != "" {
					w.edit(configFile, "[secrets.BUILDER]", "[secrets."+c.secret+"]")
					w.edit(configFile, `secrets = ["BUILDER"]`, `secrets = ["`+c.secret+`"]`)
					git(t, w.Root, "commit", "--quiet", "-am", "Name it")
					a.Secrets = []string{c.secret}
				}
				w.apply()
				w.story("sto_1", "child")
				if !c.notStarted {
					w.starts(begun{})
				}
				var err error
				a.Source, err = w.source()
				must(t, err)
				if r := w.runner(w.command).Run(t.Context(), a); r.Verdict != engine.Passed {
					t.Fatalf("%+v", r)
				}
				has := func(who string) {
					t.Helper()
					for _, name := range names {
						if got := strings.TrimSpace(read(t, at, name)); got != c.want[name] {
							t.Errorf("gh of %s has %q for %s and not %q", who, got, name, c.want[name])
						}
						must(t, os.Remove(filepath.Join(at, name)))
					}
					if folder := read(t, at, "folder"); as && folder != settings {
						t.Errorf("gh of %s has the settings %q and not those from before", who, folder)
					} else if !as && folder != "" && exists(folder) {
						t.Errorf("%s is left by %s", folder, who)
					}
					if folder := read(t, at, "folder"); c.apart && filepath.Dir(folder) != in {
						t.Errorf("gh of %s has its sign-in in %s and not in %s", who, folder, in)
					}
					must(t, os.Remove(filepath.Join(at, "folder")))
				}
				has("the command")
				if c.secret == "" {
					w.wordPasses("vet")
					has("the script of a word")
				}
			})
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

func (w *trial) changesVet(text string) (source string) {
	w.t.Helper()
	w.edit("scripts/vet", "set -eu", "set -eu\n"+text+"exit 0")
	git(w.t, w.Root, "commit", "--quiet", "-am", "Ask gh")
	w.apply()
	w.story("sto_1", "child")
	source, err := w.source()
	must(w.t, err)
	return source
}

func TestGhInAScriptSignsInWithTheTokenOfTheServerWhereNothingElseSignsItIn(t *testing.T) {
	const own = "the-own-token-of-somebody"
	served := map[string]string{forge: servedToken, "git.example": "", "github.com": "", "tenant.ghe.com": ""}
	kept := map[string]string{forge: own}
	none := map[string]string{forge: ""}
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
		"gh is signed in on the machine":                   {hosts: `"` + forge + `": {"oauth_token":"` + own + `"}`, want: kept},
		"gh is signed in on the machine, and it is ssh":    {from: "git@git.example:acme/trial.git", hosts: `"` + forge + `": {"oauth_token":"` + own + `"}`, want: kept, asks: true},
		"gh is signed in on the machine for another place": {hosts: `"other.example": {"oauth_token":"` + own + `"}`, want: map[string]string{forge: servedToken, "other.example": own}, asks: true},
		"the server gives none":                            {why: "the factory is not connected", want: none, asks: true},
		"a script without gh":                              {why: "the factory is not connected"},
		"not started as a worker":                          {notStarted: true, want: none},
		"a machine without gh":                             {noGh: true, want: none},
	} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				givesGh(t, "", "")
				g := givesTokens(t)
				if c.why != "" {
					g.says(http.StatusConflict, c.why)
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
				write(t, filepath.Join(settings, hostsFile), c.hosts)
				t.Setenv(ghConfig, settings)
				w := newTrial(t)
				if c.names {
					w.vault("echo " + own)
				}
				a := engine.Action{Item: "sto_1", Command: "vet"}
				if c.secret != "" {
					w.edit(configFile, "[secrets.BUILDER]", "[secrets."+c.secret+"]")
					w.edit(configFile, `secrets = ["BUILDER"]`, `secrets = ["`+c.secret+`"]`)
					a.Secrets = []string{c.secret}
				}
				names := slices.Sorted(maps.Keys(c.want))
				a.Source = w.changesVet("printf %s \"${SATELLE_GH_SIGNIN-}\" > '" + at + "/folder'\ncommand -v gh > '" + at + "/which' || true\nfor name in " + strings.Join(names, " ") + "; do\n\tgh auth token --hostname $name > '" + at + "'/$name || true\ndone\n")
				if !c.notStarted {
					w.starts(begun{})
				}
				has := func(who string) {
					t.Helper()
					for _, name := range names {
						if got := strings.TrimSpace(read(t, at, name)); got != c.want[name] {
							t.Errorf("gh of %s has %q for %s and not %q", who, got, name, c.want[name])
						}
					}
					if asked := g.asked.Swap(0) != 0; asked != c.asks {
						t.Errorf("for %s the server was asked: %v", who, asked)
					}
					if folder := read(t, at, "folder"); (folder == "") != (c.notStarted || c.noGh) || folder != "" && exists(folder) {
						t.Errorf("the folder of the sign-in of %s is %q, and is left: %v", who, folder, exists(folder))
					}
					if which := read(t, at, "which"); (which == "") != c.noGh {
						t.Errorf("%s finds gh at %q", who, which)
					}
				}
				for who, gate := range map[string]string{"a step": "", "a gate": "vet"} {
					a.Gate = gate
					if r := w.runner(w.command).Run(t.Context(), a); r.Verdict != engine.Passed {
						t.Fatalf("%+v", r)
					}
					has(who)
				}
				if c.secret == "" {
					w.wordPasses("vet")
					has("a word")
				}
			})
		})
	}
}

func TestAScriptThatSignsGhInKeepsItsOwnSignIn(t *testing.T) {
	virtually(t, func(t *testing.T) {
		givesGh(t, "", "")
		g := givesTokens(t)
		bin, settings, notes := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "notes")
		write(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho \"$* in $GH_CONFIG_DIR\" >> '"+notes+"'\n")
		must(t, os.Chmod(filepath.Join(bin, "gh"), 0o755))
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		t.Setenv(ghConfig, settings)
		w := newTrial(t)
		source := w.changesVet("gh auth login --with-token\ngh config set prompt disabled\n")
		w.starts(begun{})
		if r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: source}); r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got, want := read(t, filepath.Dir(notes), "notes"), "auth login --with-token in "+settings+"\nconfig set prompt disabled in "+settings+"\n"; got != want || g.asked.Load() != 0 {
			t.Errorf("gh is called as\n%sand not as\n%s, and the server was asked %d times", got, want, g.asked.Load())
		}
	})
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
			virtually(t, func(t *testing.T) {
				givesGh(t, "", "")
				g := givesTokens(t)
				g.token = "the-token " + name
				w := newTrial(t)
				source := w.changesVet("token=$(gh auth token --hostname " + forge + ")\n" + c.does)
				w.starts(begun{})
				said := ""
				if c.word {
					config, err := w.Config(t.Context())
					must(t, err)
					if err = w.offersWord(t.Context(), config, "vet"); err != nil {
						said = err.Error()
					}
				} else {
					a := engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "vet", Source: source, Revision: w.revision("sto_1")}
					if c.raises {
						a.Raises = &engine.Raises{Workflows: []string{"delivery"}, Most: 1}
					}
					r := w.runner(w.command).Run(t.Context(), a)
					if said = r.Reason; c.raises && r.Stories != nil {
						said = r.Stories.New[0].Title
					}
				}
				if !strings.Contains(said, "signed in with "+hidden) || strings.Contains(said, g.token) {
					t.Errorf("it is seen as %q", said)
				}
			})
		})
	}
}
