package integration

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func TestAStoryGetsAMachineOfThePoolThatIsStoppedAfterIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{
		"satelle.toml":         settings("trial", "items = 1\nwork_grace = \"0s\"") + "[secrets.KEY]\ncommand = \"key\"\n[pool]\ncommand = \"pool\"\nsecret = \"KEY\"\nidle = \"2s\"\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"add\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/roles.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\n",
		"scripts/key":          "#!/bin/sh\necho a-key-of-4911\n",
		"scripts/pool": "#!/bin/sh\nset -eu\nstage='" + w.stage + "'\ntest \"$KEY\" = a-key-of-4911\ncase $1 in\nlist)\n\tthere=\n\t[ ! -e \"$stage/hired\" ] || there='{\"name\":\"builder-1\",\"role\":\"builder\"}'\n" +
			"\techo '{\"roles\":{\"builder\":{\"fewest\":0,\"most\":1}},\"machines\":['\"$there\"'],\"used\":\"1 of 9 hours\"}' ;;\n" +
			"start)\n\techo \"$2\" > \"$stage/asked-for\"\n\twhile [ ! -e \"$stage/hired\" ]; do sleep 0.1; done\n\techo builder-1 is on ;;\nstop)\n\trm \"$stage/hired\"\n\techo \"$2 is off\" ;;\nesac\n",
	})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	key := person.keyOf("trial", "containers", "--work")
	leads := w.container("leads", key, "SATELLE_CAN_RUN=orchestrator")
	w.await("the container that can orchestrate is prime", func() bool { return leads.status().prime() })

	id := w.client().raises(map[string]any{"key": "one", "title": "one", "text": "Do it\nmake one made | changed", "repository": "trial"})
	w.await("a machine is asked for", func() bool { return readIf(t, filepath.Join(w.stage, "asked-for")) == "builder\n" })
	waits := regexp.MustCompile(`\n +builder +1 waiting +0 there, 0 of them on their way +1 wanted +fewest 0, most 1\n +used today: 1 of 9 hours\n +asked to start builder since `)
	w.await("status says that the story waits for a machine of the pool", func() bool { return waits.MatchString(leads.ok("status")) })
	builder := w.container("builder", key, "SATELLE_CAN_RUN=builder")
	w.await("the machine is listed", func() bool { return strings.Contains(builder.ok("status"), "this machine: stands by") })
	cloudtest.Exec(t, w.db.Owner, "UPDATE cloud.credentials SET machine = 'builder-1' WHERE id = "+strings.TrimPrefix(builder.shownAs(), "machine-"))
	w.await("the container that leads knows the machine by its name", func() bool { return strings.Contains(leads.ok("status"), "builder-1") })
	did := []string{"first on " + builder.worker(), "first neat on " + builder.worker()}
	writeFile(t, filepath.Join(w.stage, "hired"), "")
	w.await("the story ends", func() bool { return leads.ended(id) })
	if got := leads.doers(id); !slices.Equal(got, did) {
		t.Errorf("these were started: %q, and not %q", got, did)
	}
	spare := regexp.MustCompile(`\n +builder +0 waiting .* +0 wanted `)
	w.await("status says that no machine is wanted any more", func() bool { return spare.MatchString(leads.ok("status")) })
	w.await("the machine is asked to stop", func() bool { return strings.Contains(leads.ok("log"), "pool.called stop builder-1") })
	w.await("the machine is stopped", func() bool { return strings.Contains(leads.ok("log"), "builder-1 is off") })
	log := leads.ok("log")
	for _, want := range []string{`pool\.answered start builder passed.*1 item waits for a machine that can run builder; the answer: builder-1 is on`, `pool\.answered stop builder-1 passed.*it had no work for 2s; the answer: builder-1 is off`} {
		if !regexp.MustCompile(want).MatchString(log) {
			t.Errorf("the log does not say %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "a-key-of-4911") {
		t.Error("the log shows the secret of the pool")
	}
}
