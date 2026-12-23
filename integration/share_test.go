package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestThreeHostsShareSixStoriesAndOneIsKilledInTheMiddleOfAStepAC8(t *testing.T) {
	t.Parallel()
	first := install(t)
	server, b := first.signInService()
	first.makeFactory()
	stage := t.TempDir()
	at := filepath.Join(first.factory, ".satelle")
	for name, text := range map[string]string{
		"satelle.toml": "name = \"trial\"\n[machine]\nitems = 1\nwork_grace = \"0s\"\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n",
		"scripts/make": "#!/bin/sh\nset -eu\necho \"$HOME\" >> " + stage + "/$SATELLE_ITEM\n[ ! -e " + stage + "/hold ] || while [ ! -e " + stage + "/open ]; do sleep 0.1; done\n" +
			"mkdir -p made\necho \"$SATELLE_TITLE\" > made/$SATELLE_ITEM\ngit add --all\ngit commit -q -m \"$SATELLE_TITLE\"\n",
		"scripts/look":         "#!/bin/sh\nset -eu\ngrep -qx \"$SATELLE_TITLE\" made/$SATELLE_ITEM\n",
		"scripts/add":          "#!/bin/sh\nset -eu\necho more >> made/$SATELLE_ITEM\ngit commit -q -am more\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\ngates = [\"neat\"]\npass = \"second\"\n[steps.second]\ncommand = \"add\"\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.neat]\ncommand = \"look\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	} {
		writeFile(t, filepath.Join(at, name), text)
		if strings.HasPrefix(name, "scripts/") {
			if err := os.Chmod(filepath.Join(at, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	git(t, first.factory, "add", "--all")
	git(t, first.factory, "commit", "-q", "-m", "Share")
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, first.home, "clone", "-q", "--bare", first.factory, bare)
	git(t, first.factory, "remote", "add", "origin", bare)
	first.ok("apply")
	writeFile(t, filepath.Join(stage, "hold"), "")

	hosts := []*installed{first, first.another(), first.another()}
	serving := map[*installed]*program{}
	for i, h := range hosts {
		if i == 0 {
			h.login(server, b)
		} else {
			git(t, h.factory, "remote", "set-url", "origin", bare)
			h.login(server, b, "--device")
		}
		h.ok("join")
		serving[h] = h.serve()
		h.until("it has its role", func() bool {
			return strings.Contains(serving[h].log.String(), []string{"this machine is prime", "this machine stands by"}[min(i, 1)])
		})
	}
	var ids []string
	for n := range 6 {
		file := filepath.Join(first.home, "story.toml")
		writeFile(t, file, fmt.Sprintf("title = \"story %d\"\ntext = \"a text\"\nrepository = \"trial\"\n", n))
		ids = append(ids, first.raise(file))
	}
	var runs []host.Line
	first.until("each host is in the middle of a step", func() bool {
		runs = first.status().Runs
		begun, _ := filepath.Glob(filepath.Join(stage, "sto_*"))
		return len(runs) == 3 && len(begun) == 3
	})
	works := map[string]string{}
	for _, l := range runs {
		works[l.Worker] = l.Item
	}
	if len(works) != 3 {
		t.Fatalf("AC8: the work is shared as %+v", runs)
	}
	out := first.ok("status")
	machines := first.status().Joined.Hosts
	for _, h := range machines {
		if want := "does " + works[h.Worker()] + " first"; !strings.Contains(out, want) || !strings.Contains(out, "on "+cloud.NameOf(machines, h.ID)) {
			t.Errorf("AC7: status does not say %q of %s:\n%s", want, cloud.NameOf(machines, h.ID), out)
		}
	}
	if !strings.Contains(out, "it works on 1 of 1 items") {
		t.Errorf("AC5: status does not say why the others wait:\n%s", out)
	}
	first.until("the page says which host does what", func() bool {
		return !slices.ContainsFunc(runs, func(l host.Line) bool {
			key := "machine-" + strings.TrimPrefix(l.Worker, "host ")
			_, opened, _ := strings.Cut(b.Open(server+"/f/trial/?open="+key).Body, `<tr class="row" id="`+key+`"`)
			_, opened, _ = strings.Cut(opened, `<tr class="detail">`)
			opened, _, _ = strings.Cut(opened, "</tr>")
			return !strings.Contains(opened, `<a href="/f/trial/stories/`+l.Item+`">`)
		})
	})

	killed := hosts[2]
	var gone cloud.Host
	for _, h := range killed.status().Joined.Hosts {
		if h.This {
			gone = h
		}
	}
	serving[killed].cmd.Process.Kill()
	serving[killed].wait()
	first.until("the lease of the killed one ends", func() bool {
		return slices.ContainsFunc(first.kept(), func(e ledger.Event) bool { return e.Operation == engine.OpLapsed && e.Subject == works[gone.Worker()] })
	})
	writeFile(t, filepath.Join(stage, "open"), "")
	first.until("the six stories end", func() bool {
		ended := first.ok("story", "ls")
		return !slices.ContainsFunc(ids, func(id string) bool { return !strings.Contains(ended, id+"  small  last") })
	})

	did, finished := map[string]int{}, map[string]int{}
	for _, e := range first.kept() {
		var said struct{ Gate, Worker string }
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
			t.Fatal(err)
		}
		switch e.Operation {
		case engine.OpStarted:
			did[said.Worker]++
		case engine.OpFinished:
			finished[e.Subject+" "+e.Station+" "+said.Gate]++
		}
	}
	if len(did) != 3 || did[gone.Worker()] != 1 {
		t.Errorf("AC8: the hosts did %v", did)
	}
	if len(finished) != 6*4 {
		t.Errorf("AC3: %d steps and gates were finished", len(finished))
	}
	for what, n := range finished {
		if n != 1 {
			t.Errorf("AC3: %s was finished %d times", what, n)
		}
	}
	for n, id := range ids {
		var shown struct{ Revision string }
		if err := json.Unmarshal([]byte(first.ok("story", "show", id, "--json")), &shown); err != nil {
			t.Fatal(err)
		}
		if got := git(t, first.factory, "show", shown.Revision+":made/"+id); got != fmt.Sprintf("story %d\nmore\n", n) {
			t.Errorf("AC2: the prime holds %q of %s", got, id)
		}
	}
	first.until("all is sent", func() bool { return first.status().Joined.Unsent == 0 })
	if read := first.readBack(b, server); ledger.Verify(read) != nil || !slices.Equal(read, first.kept()[:len(read)]) {
		t.Error("AC1: the hub holds another ledger than the prime")
	}
}
