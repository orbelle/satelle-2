package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const sshStandIn = `#!/bin/sh
while test "$1" != --; do shift; done
shift 2
exec env -i %s sh -c "$*"
`

func (w *world) reachedBySsh(name string, from *machine) *machine {
	w.t.Helper()
	m := w.machine(name, release{})
	stand := strings.Split(m.path, ":")[1]
	m.path = m.bin + ":" + stand + ":/usr/bin:/bin"
	shell := filepath.Join(m.home, "shell")
	writeFile(w.t, shell, "#!/bin/sh\nPATH='"+m.path+"'\nexport PATH\nwhile test \"$1\" != -c; do shift; done\neval \"$2\"\n")
	writeFile(w.t, filepath.Join(m.home, ".gitconfig"), "[user]\n\tname = Ann\n\temail = ann@example.com\n")
	writeFile(w.t, filepath.Join(m.stage, "system", "linger"), "")
	env := ""
	for _, kv := range append(handedOn(), "HOME="+m.home, "SHELL="+shell, "STAGE="+m.stage, "PATH="+m.path) {
		env += " '" + kv + "'"
	}
	writeFile(w.t, filepath.Join(from.bin, "ssh"), fmt.Sprintf(sshStandIn, env))
	return m
}

func (w *world) makesAWorker(nut, from *machine) (said string) {
	t := w.t
	t.Helper()
	w.await("the server has the ledger", func() bool { return from.status().Joined.Unsent == 0 })
	makes := testutil.Start(t, from.command("worker", "nut"))
	w.confirms(makes)
	w.await("the service there is started", func() bool {
		_, err := os.Stat(filepath.Join(nut.stage, "system", "active"))
		if err != nil && makes.Ended() {
			t.Fatalf("satelle worker ended before that:\n%s", makes.Said())
		}
		return err == nil
	})
	nut.boot()
	w.await("satelle worker ends", makes.Ended)
	w.endsWell(makes)
	if said = makes.Said(); strings.Contains(said, "fault") {
		t.Errorf("satelle worker names a fault:\n%s", said)
	}
	return said
}

func TestAPersonMakesAnotherMachineAWorkerWithOneCommandAndItDoesAStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	first := w.leads(w.newer, "items = 1")
	nut := w.reachedBySsh("nut", first)
	w.makesAWorker(nut, first)

	w.await("the first machine knows that the other one serves", func() bool {
		hosts := first.status().Joined.Hosts
		return len(hosts) == 2 && hosts[0].Serves && hosts[1].Serves
	})
	checked := "\n" + first.ok("machine", "check", "machine 2")
	for _, part := range []string{"agent coder", "a git remote of repository trial", "repository trial"} {
		if !strings.Contains(checked, "\n"+part+": passed\n") {
			t.Errorf("%s has not passed on the machine that was made a worker:%s", part, checked)
		}
	}
	if strings.Contains(checked, ": failed") {
		t.Errorf("a part of its check fails:%s", checked)
	}

	goOn := w.pauses("first")
	ids := first.raises(2)
	w.await("each machine works on a story", func() bool { return first.status().workers() == 2 })
	goOn()
	w.await("both stories end", func() bool { return first.ended(ids...) })
	w.endedOnce(first.log(), ids...)

	out, err := fixtureCommand(t, filepath.Join(first.bin, "ssh"), "--", "nut", "cd ~/trial && ~/.local/bin/satelle status").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "this machine: it does not hold the whole ledger") {
		t.Errorf("status there says %v:\n%s", err, out)
	}
}

func TestAWorkerWhereAnAgentIsNotSignedInDoesItsWorkWithItsFallback(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	laptop := w.machine("one", w.newer)
	laptop.makeFactory("trial", map[string]string{"agents.toml": coder + "fallback = \"spare\"\n[agents.spare]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"grok\"\nlimit = \"2h\"\n"})
	laptop.works()
	w.await("the laptop is prime", func() bool { return laptop.status().prime() })
	nut := w.reachedBySsh("nut", laptop)
	writeFile(t, filepath.Join(nut.bin, "claude"), "#!/bin/sh\ncat > /dev/null\necho 'Not logged in' >&2\nexit 1\n")
	if said := w.makesAWorker(nut, laptop); !strings.Contains(said, "agent coder: claude is not signed in, and its fallback spare does its work here") {
		t.Errorf("satelle worker does not say who does the work of the agent:\n%s", said)
	}

	goOn := w.pauses("first")
	ids := laptop.raises(2)
	w.await("each machine works on a story", func() bool { return laptop.status().workers() == 2 })
	goOn()
	w.await("both stories end", func() bool { return laptop.ended(ids...) })
	record := laptop.log()
	w.endedOnce(record, ids...)
	did := map[string]entry{}
	for _, e := range record {
		if e.Did == "started" && e.Step == "first" && e.Evidence.Agent != "" {
			did[e.Evidence.Agent] = e
		}
	}
	own, stood := did["coder"].Evidence, did["spare"].Evidence
	if len(did) != 2 || own.For != "" || own.Worker == stood.Worker || stood.For != "coder" || !strings.Contains(stood.Reason, "agent coder is not signed in on ") || !strings.Contains(stood.Reason, "Not logged in") {
		t.Errorf("the log says that the work was done by %+v", did)
	}

	out, err := fixtureCommand(t, filepath.Join(laptop.bin, "ssh"), "--", "nut", "cd ~/trial && ~/.local/bin/satelle status").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "not signed in here, its fallback spare does its work") {
		t.Errorf("status there says %v:\n%s", err, out)
	}
}
