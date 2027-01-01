package factory_test

import (
	"maps"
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
