package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAC10ATrialRunsBesideAnOrdinaryStoryEachOnItsOwnCommit(t *testing.T) {
	t.Parallel()
	i := install(t)
	i.makeFactory()
	stage := t.TempDir()
	at := filepath.Join(i.factory, ".satelle")
	says := func(what string) {
		writeFile(t, filepath.Join(at, "scripts", "work"), "#!/bin/sh\nset -eu\necho "+what+" > "+stage+"/$SATELLE_ITEM\nwhile [ ! -e "+stage+"/open ]; do sleep 0.1; done\n")
		if err := os.Chmod(filepath.Join(at, "scripts", "work"), 0o755); err != nil {
			t.Fatal(err)
		}
		git(t, i.factory, "add", "--all")
		git(t, i.factory, "commit", "-q", "-m", "Say "+what)
	}
	flow := "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"work\"\npass = \"second\"\n[steps.second]\ncommand = \"work\"\npass = \"last\"\n[steps.last]\nend = true\n"
	writeFile(t, filepath.Join(at, "workflows", "small.toml"), flow)
	writeFile(t, filepath.Join(at, "satelle.toml"), strings.Replace(mustRead(t, filepath.Join(at, "satelle.toml")), "items = 1", "items = 2", 1)+"[people]\nann = [\"reader\"]\n[trial]\nends = [\"first\"]\n")
	says("applied")
	i.ok("apply")
	applied := i.status().Applied
	git(t, i.factory, "checkout", "-q", "-b", "beside")
	says("tried")
	tried := strings.TrimSpace(git(t, i.factory, "rev-parse", "HEAD"))
	git(t, i.factory, "checkout", "-q", "main")

	file := filepath.Join(i.home, "story.toml")
	writeFile(t, file, "title = \"A story\"\nrepository = \"trial\"\n")
	ordinary, trial := i.ok("story", "new", file), i.ok("story", "new", file, "--commit", tried)
	i.serve()
	said := func(id string) string {
		text, _ := os.ReadFile(filepath.Join(stage, id))
		return string(text)
	}
	i.until("both work at once", func() bool { return said(ordinary) != "" && said(trial) != "" && len(i.status().Runs) == 2 })
	if said(ordinary) != "applied\n" || said(trial) != "tried\n" {
		t.Errorf("AC10: the story ran %q and the trial %q", said(ordinary), said(trial))
	}
	s := i.status()
	if s.Applied != applied || len(s.Others) != 1 || s.Others[0].Item != trial || s.Others[0].Commit != tried || !s.Others[0].Trial {
		t.Errorf("AC10: %s is applied, and on another commit are %+v", s.Applied, s.Others)
	}
	writeFile(t, filepath.Join(stage, "open"), "")
	i.until("both end", func() bool {
		return strings.Contains(i.ok("story", "ls", "--commit", tried), ": passed") && len(i.status().Runs) == 0 && strings.Contains(i.ok("story", "ls"), ordinary+"  small  last")
	})
	for id, step := range map[string]string{ordinary: "last", trial: "first"} {
		if out := i.ok("story", "ls"); !strings.Contains(out, id+"  small  "+step) {
			t.Errorf("AC10: %s is not at %s:\n%s", id, step, out)
		}
	}
	if s := i.status(); s.Applied != applied || len(s.Others) != 0 {
		t.Errorf("AC10: after the trial %s is applied, and on another commit are %+v", s.Applied, s.Others)
	}
}
