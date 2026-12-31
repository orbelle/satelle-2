package host

import (
	"maps"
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
	}
}
