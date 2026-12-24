package integration

import (
	"slices"
	"strings"
	"testing"
)

func TestAMachineTakesANewReleaseWhileAnAgentWorks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	prime, _ := w.shared(w.older, "items = 1\nfollow_prime = true\nload = { cpu = 100, down = \"1m\", up = \"1h\" }")
	runs := func(r release) func() bool {
		return func() bool {
			var versions []string
			for _, h := range prime.status().Joined.Hosts {
				versions = append(versions, h.Version)
			}
			return len(versions) == 2 && !slices.ContainsFunc(versions, func(v string) bool { return v == "" || !strings.Contains(r.line, v) })
		}
	}
	w.await("both machines run the older release", runs(w.older))
	goOn := w.pauses("first")
	ids := prime.raises(2)
	w.await("an agent works on each machine", func() bool { return prime.status().workers() == 2 })

	prime.ok("update")
	w.await("both machines run the newer release", runs(w.newer))
	if n := prime.status().workers(); n != 2 {
		t.Errorf("after the update %d machines work", n)
	}
	if said := prime.ok("status"); !strings.Contains(said, "takes 1 of 1 items at once") || !strings.Contains(said, "it began with the 1 place that it had when it stopped") {
		t.Errorf("status does not say where the number began:\n%s", said)
	}
	goOn()
	w.await("the stories end", func() bool { return prime.ended(ids...) })
	log := prime.log()
	w.endedOnce(log, ids...)
	for _, id := range ids {
		for _, step := range []string{"first", "second"} {
			if n := log.times(id, "started", step); n != 1 {
				t.Errorf("the step %s of %s was started %d times", step, id, n)
			}
		}
	}
}
