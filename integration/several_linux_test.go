package integration

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (s *started) in(number int, args ...string) string {
	s.w.t.Helper()
	return s.satelle(append([]string{"worker", "--in", fmt.Sprint(number)}, args...)...)
}

func (s *started) readsIn(number int, into any, args ...string) {
	s.w.t.Helper()
	if out := s.in(number, append(args, "--json")...); json.Unmarshal([]byte(out), into) != nil {
		s.w.t.Fatalf("satelle %v in the factory %d says\n%s", args, number, out)
	}
}

func (w *world) machinesOf(factory string) (views []string) {
	w.t.Helper()
	for _, row := range regexp.MustCompile(`<tr class="row" id="(machine-\d+)"`).FindAllStringSubmatch(w.open("/f/"+factory+"/machines"), -1) {
		views = append(views, shown(w.item("/f/"+factory+"/machines?open="+row[1]).Body))
	}
	return views
}

func (w *world) signedInFor(factory string) bool {
	w.t.Helper()
	return slices.ContainsFunc(w.machinesOf(factory), func(view string) bool {
		return strings.Contains(view, "Signed in by the factory "+factory+" (key for work)") && strings.Contains(view, "it is the orchestrator now")
	})
}

func TestOneContainerLeadsTwoFactoriesAndOneThatFailsLeavesTheOtherAtWork(t *testing.T) {
	t.Parallel()
	if lacks := testutil.LandlockLacks(); lacks != nil {
		t.Skipf("this machine does not let factories be kept apart: %v", lacks)
	}
	w := newWorld(t)
	w.serveThePages()
	names := []string{"trial", "second"}
	tokens := map[string]string{"trial": "the-token-of-the-first-2718", "second": "the-token-of-the-second-3141"}
	host := gitHost(t, w.remotes, func(path, token string) bool {
		name, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), ".git")
		return tokens[name] != "" && tokens[name] == token
	}, nil)
	person := w.machine("laptop", w.newer)
	ca := filepath.Join(person.home, "ca.pem")
	writeFile(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: host.Certificate().Raw})))
	given := []string{"GIT_SSL_CAINFO=" + ca, "SATELLE_SERVER=" + w.server, "SATELLE_CAN_RUN=orchestrator,worker"}
	for i, name := range names {
		person.makeFactory(name, map[string]string{
			"workflows/roles.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\n",
			"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"last\"\n[steps.last]\nend = true\n",
			"satelle.toml":         strings.Replace(settings(name, ""), "repositories.trial", "repositories."+name, 1),
			"scripts/hold":         "#!/bin/sh\nwhile test ! -e \"$HOME/open\"; do sleep 0.1; done\n"})
		git(t, filepath.Join(w.remotes, name+".git"), "config", "http.receivepack", "true")
		if i == 0 {
			person.login()
		}
		person.ok("join", "--as", "lead", "--no-service")
		for variable, value := range map[string]string{"SATELLE_FACTORY_URL": host.URL + "/" + name + ".git", "SATELLE_AGENT_SIGNIN_KEY": person.keyOf(name, "key-of-"+name, "--work"), "SATELLE_GIT_TOKEN": tokens[name]} {
			given = append(given, fmt.Sprintf("FACTORY_%d_%s=%s", i+1, variable, value))
		}
	}

	box := w.startsWithAPort(w.workerImage(), given...)
	answers := func(status int, body string) {
		t.Helper()
		w.await(fmt.Sprintf("the container answers %d %s", status, body), func() bool {
			got, said := box.health()
			return got == status && said == body
		})
	}
	answers(http.StatusOK, `{"phases":["working","working"]}`)
	ids := map[string]string{}
	for i, name := range names {
		w.await("the container is prime for "+name, func() bool {
			var now standing
			box.readsIn(i+1, &now, "status")
			return now.prime()
		})
		story := filepath.Join(box.home, name+".toml")
		writeFile(t, story, fmt.Sprintf("title = \"one of %s\"\ntext = \"Do it\"\nrepository = %q\n", name, name))
		ids[name] = strings.Fields(box.in(i+1, "story", "new", story))[0]
	}
	for i, name := range names {
		w.await("the story of "+name+" is worked on", func() bool {
			var now standing
			box.readsIn(i+1, &now, "status")
			return now.prime() && len(now.Runs) == 1 && now.Runs[0].Item == ids[name]
		})
		w.await("the page of "+name+" shows the container as the one that leads, with the key of "+name, func() bool { return w.signedInFor(name) })
	}
	const uses = `uses \d+(\.\d)? [MG]B of memory and \d+\.\d processors`
	divided := regexp.MustCompile(`(?m)^factory 1, trial ` + uses + `\nfactory 2, second ` + uses + `\nsatelle itself and what cannot be told apart: \d+(\.\d)? [MG]B of memory and \d+\.\d processors$`)
	w.await("status says what each factory uses, and what cannot be told apart", func() bool { return divided.MatchString(box.satelle("status")) })
	for i, name := range names {
		w.await("the page of "+name+" says what it uses, and what the others use together", func() bool {
			for _, view := range w.machinesOf(name) {
				_, use, _ := strings.Cut(view, " Use this factory uses ")
				if use, _, _ = strings.Cut(use, " Works on "); strings.Contains(use, names[1-i]) {
					t.Errorf("the page of %s names the other factory at Use: %s", name, use)
				}
				if regexp.MustCompile(`^\d.* processors, and the others together \d.* processors$`).MatchString(use) {
					return true
				}
			}
			return false
		})
	}
	ends := func(number int, name string) {
		t.Helper()
		writeFile(t, filepath.Join(box.home, "factories", fmt.Sprint(number), "open"), "")
		w.await("the story of "+name+" ends", func() bool {
			var all []story
			box.readsIn(number, &all, "story", "ls")
			return len(all) == 1 && all[0].ID == ids[name] && all[0].Ended
		})
		var log record
		box.readsIn(number, &log, "log")
		w.endedOnce(log, ids[name])
		if n := log.times(ids[name], "started", "first"); n != 1 {
			t.Errorf("the step of %s was started %d times", name, n)
		}
	}
	ends(2, "second")

	person.ok("key", "revoke", "key-of-second")
	w.await("status names the factory that is not signed in any more", func() bool {
		return regexp.MustCompile(`(?m)^factory 1, trial: well, working\nfactory 2, second: not well, .*the server refuses its sign-in`).MatchString(box.satelle("status"))
	})
	answers(http.StatusOK, `{"phases":["working","signing in"]}`)
	ends(1, "trial")
	w.stop(box.Program)
}
