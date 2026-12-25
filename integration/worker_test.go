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

func TestAPersonMakesAnotherMachineAWorkerWithOneCommandAndItDoesAStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	first := w.leads(w.newer, "items = 1")
	nuc := w.reachedBySsh("nuc", first)
	w.await("the server has the ledger", func() bool { return first.status().Joined.Unsent == 0 })

	makes := testutil.Start(t, first.command("worker", "nuc"))
	w.confirms(makes)
	w.await("the service there is started", func() bool {
		_, err := os.Stat(filepath.Join(nuc.stage, "system", "active"))
		if err != nil && makes.Ended() {
			t.Fatalf("satelle worker ended before that:\n%s", makes.Said())
		}
		return err == nil
	})
	nuc.boot()
	w.await("satelle worker ends", makes.Ended)
	w.endsWell(makes)
	if said := makes.Said(); strings.Contains(said, "fault") {
		t.Errorf("satelle worker names a fault:\n%s", said)
	}

	goOn := w.pauses("first")
	ids := first.raises(2)
	w.await("each machine works on a story", func() bool { return first.status().workers() == 2 })
	goOn()
	w.await("both stories end", func() bool { return first.ended(ids...) })
	w.endedOnce(first.log(), ids...)
}
