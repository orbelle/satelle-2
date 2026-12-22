package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStepOnAMachineThatStandsByRaisesAStoryAC7(t *testing.T) {
	t.Parallel()
	first := install(t)
	server, b := first.signInService()
	first.makeFactory()
	stage := t.TempDir()
	at := filepath.Join(first.factory, ".satelle")
	try := "try() { name=$1; shift; if \"$@\" > " + stage + "/$name 2>&1; then echo it was done >> " + stage + "/$name; fi; }\n"
	for name, text := range map[string]string{
		"scripts/make": "#!/bin/sh\nset -eu\n" + try + "if [ \"$SATELLE_TITLE\" = holds ]; then\n\twhile [ ! -e " + stage + "/open ]; do sleep 0.1; done\n\texit\nfi\n" +
			"id=$(\"$SATELLE\" story new " + stage + "/new.toml)\necho \"$id\" > " + stage + "/id\n" +
			"\"$SATELLE\" story revise \"$id\" " + stage + "/revised.toml > " + stage + "/revised\n" +
			"try move \"$SATELLE\" move \"$id\" kept\ntry answer \"$SATELLE\" answer \"$id\" liked yes ok\n" +
			"try session env SATELLE_SESSION=s \"$SATELLE\" story new " + stage + "/new.toml\n",
		"scripts/look":         "#!/bin/sh\nset -eu\n" + try + "[ \"$SATELLE_TITLE\" = holds ] || try gate \"$SATELLE\" story new " + stage + "/new.toml\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\ncarried = \"pass\"\n",
		"workflows/note.toml":  "name = \"note\"\nstart = \"held\"\n[steps.held]\nqueue = \"shelf\"\npass = \"kept\"\n[steps.kept]\nend = true\n[queues.shelf]\nworkflow = \"small\"\nstart = \"person\"\nmin = 1\n",
		"workflows/rules.toml": "[gates.neat]\ncommand = \"look\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n" +
			"[[workflows.rule]]\nworkflow = \"note\"\ncategory = \"note\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	} {
		writeFile(t, filepath.Join(at, name), text)
		if strings.HasPrefix(name, "scripts/") {
			if err := os.Chmod(filepath.Join(at, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, title := range map[string]string{"new": "as it was found", "revised": "as it was understood"} {
		writeFile(t, filepath.Join(stage, name+".toml"), "title = \""+title+"\"\ncategory = \"note\"\nrepository = \"trial\"\n")
	}
	git(t, first.factory, "add", "--all")
	git(t, first.factory, "commit", "-q", "-m", "Raise")
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, first.home, "clone", "-q", "--bare", first.factory, bare)
	git(t, first.factory, "remote", "add", "origin", bare)
	first.ok("apply")
	second := first.another()
	git(t, second.factory, "remote", "set-url", "origin", bare)
	first.login(server, b)
	second.login(server, b, "--device")
	first.ok("join")
	second.ok("join")
	prime := first.serve()
	first.until("the first is prime", func() bool { return strings.Contains(prime.log.String(), "this host is prime") })
	other := second.serve()
	second.until("the second stands by", func() bool { return strings.Contains(other.log.String(), "this host stands by") })

	raise := func(title string) string {
		file := filepath.Join(first.home, "story.toml")
		writeFile(t, file, "title = \""+title+"\"\nrepository = \"trial\"\n")
		return first.ok("story", "new", file)
	}
	raise("holds")
	first.until("the prime is busy", func() bool { return len(first.status().Runs) == 1 })
	caller := raise("raises")
	first.until("the step passes", func() bool {
		return regexp.MustCompile(caller + `\s+small\s+last`).MatchString(first.ok("story", "ls"))
	})

	id := strings.TrimSpace(mustRead(t, filepath.Join(stage, "id")))
	if out := first.ok("story", "ls"); !regexp.MustCompile(`(?m)^sto_\w+`).MatchString(id) || !regexp.MustCompile(id+`\s+note\s+held\s+trial\s+as it was understood`).MatchString(out) {
		t.Errorf("AC7: the script was told %q, and the prime lists\n%s", id, out)
	}
	if got := mustRead(t, filepath.Join(stage, "revised")); got != "" {
		t.Errorf("AC1: story revise prints %q", got)
	}
	var did, where []string
	raised := 0
	for _, e := range first.kept() {
		var said struct{ Gate, Worker string }
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			t.Fatal(err)
		}
		if e.Subject == caller && e.Operation == engine.OpStarted && said.Gate == "" {
			where = append(where, said.Worker)
		}
		if e.Operation == engine.OpCreated {
			raised++
		}
		if e.Subject == id && e.Operation != engine.OpRevised {
			did = append(did, e.Operation)
			if e.ActorKind != ledger.KindSatelle {
				t.Errorf("AC6: %s of the story is by %s", e.Operation, e.Actor)
			}
		}
	}
	if got := strings.Join(did, " "); got != engine.OpCreated+" "+engine.OpReworded {
		t.Errorf("AC2: the record of the story is %s", got)
	}
	if got := strings.Join(where, ", "); got != "host 2" || raised != 3 {
		t.Errorf("AC7: the step ran on %q, and %d stories were raised", got, raised)
	}
	for name, want := range map[string]string{"move": "a script that Satelle runs", "answer": "a script that Satelle runs", "session": "an agent's session", "gate": "only judges"} {
		if got := mustRead(t, filepath.Join(stage, name)); !strings.Contains(got, want) || strings.Contains(got, "it was done") {
			t.Errorf("AC6: %s is told %q", name, got)
		}
	}
	writeFile(t, filepath.Join(stage, "open"), "")
}
