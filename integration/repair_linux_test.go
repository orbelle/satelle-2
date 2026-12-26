package integration

import (
	"fmt"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (m *machine) inPerson(line string) {
	m.w.t.Helper()
	cmd := fixtureCommand(m.w.t, "script", "--quiet", "--return", "--flush", "--command", "exec satelle "+line, "/dev/null")
	cmd.Env, cmd.Dir = m.env, m.factory
	m.w.endsWell(testutil.Start(m.w.t, cmd))
}

func TestAPersonRepairsTheProcessAtATerminalAndItsStoryEnds(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	m := w.machine("laptop", w.newer)
	config := settings("trial", "") + fmt.Sprintf("%q = [\"owner\"]\n[roles]\nreader = []\nowner = [\"ask\", \"follow\", \"see\", \"change\", \"answer\", \"manage\"]\n", u.Username)
	m.makeFactory("trial", map[string]string{
		"satelle.toml":         config,
		"workflows/rules.toml": strings.Replace(rules, "[[workflows.rule]]", "[[workflows.rule]]\ncategory = \"rules\"\nworkflow = \"custom\"\n[[workflows.rule]]", 1),
		"workflows/custom.toml": "name = \"custom\"\nstart = \"written\"\n[steps.written]\ncommand = \"write\"\npass = \"landed\"\nfail = \"aside\"\n[steps.landed]\ncommand = \"land\"\npass = \"ruled\"\n[steps.ruled]\ncommand = \"rule\"\npass = \"kept\"\n[steps.kept]\nend = true\n" +
			"[steps.aside]\npark = true\n[[route]]\nfrom = [\"aside\"]\nto = \"written\"\n",
		"scripts/write": "#!/bin/sh\nset -eu\na-pen-that-is-not-there\n",
		"scripts/land":  "#!/bin/sh\nset -eu\ngit push --quiet origin \"$SATELLE_REVISION:refs/heads/$SATELLE_BASE\"\n",
		"scripts/rule":  "#!/bin/sh\nexec \"$SATELLE\" apply\n",
	})
	changes := func(file, text, why string) {
		t.Helper()
		writeFile(t, filepath.Join(m.factory, ".satelle", file), text)
		git(t, m.factory, "commit", "-q", "-am", why)
		git(t, m.factory, "push", "-q", "origin", "main")
	}
	changes("satelle.toml", config+"[apply]\nworkflow = \"custom\"\nby = [\"owner\"]\n", "Who changes the process")
	m.ok("apply")
	m.serve()
	id := m.raise("A shorter skill", "Shorten it", `category = "rules"`)
	movesTo := func(step string) (n int) {
		t.Helper()
		for _, e := range m.log() {
			if e.Item == id && e.Did == "moved" && e.Evidence.To == step {
				n++
			}
		}
		return n
	}
	w.await("the story is parked, since its workflow cannot run", func() bool { return movesTo("aside") == 1 })

	changes("scripts/write", "#!/bin/sh\nset -eu\necho \"Shorter.\" >> .satelle/skills/do.md\ngit add .satelle\ngit commit -q -m shorter\n", "A pen that is there")
	if said, err := m.satelle("apply"); err == nil || !strings.Contains(said, "only a step of a story in workflow custom applies") {
		t.Fatalf("a plain apply is not refused: %v\n%s", err, said)
	}
	m.inPerson("apply --repair 'the script write is broken' --story " + id)
	if said := m.ok("status"); !strings.Contains(said, "in person as a repair: the script write is broken") {
		t.Errorf("satelle status does not say who repaired what:\n%s", said)
	}
	m.ok("move", id, "written", "the script is mended")
	w.await("the story ends", func() bool { return m.ended(id) })
	if n := movesTo("kept"); n != 1 {
		t.Errorf("the log holds %d ends of %s", n, id)
	}
	brought := regexp.MustCompile(`brought by [^\n]*`).FindAllString(m.ok("log"), -1)
	if len(brought) == 0 || !strings.HasPrefix(brought[len(brought)-1], "brought by "+id) {
		t.Errorf("the story did not put its own change in force: %q", brought)
	}
}
