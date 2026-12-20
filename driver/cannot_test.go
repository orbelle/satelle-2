package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4TheStartPromptStatesThatWorkTheHostCannotDoEndsWithDoneCannot(t *testing.T) {
	for name, st := range map[string]kernel.Station{"a worktree station": {Skill: "coder", Worktree: true}, "a records station": {Skill: "coder"}} {
		b := bigBrief(t, "a story")
		b.Policy.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": st}}}
		prompt, _ := b.Compose()
		if !strings.Contains(prompt, CannotLine) || !strings.Contains(prompt, `"$SATELLE_BIN" done --cannot REASON`) {
			t.Fatalf("AC4: the prompt at %s does not state satelle done --cannot REASON:\n%s", name, prompt[max(0, len(prompt)-1500):])
		}
	}
}

func TestAC2AC3AHostSkipsAStoryItReturnedAndEveryHostReturningItIsAWaitNamingEach(t *testing.T) {
	it := &factory.Item{ID: "sto_1", Station: "code", Cannot: []factory.Cannot{
		{Station: "code", Host: "nuc", Reason: "no flyctl"},
		{Station: "plan", Host: "laptop", Reason: "no planner"},
	}}
	hosts := []factory.HostLoad{{Host: "nuc"}, {Host: "laptop"}}
	if why, skip := cannotHere(it, "laptop", hosts); skip || why != "" {
		t.Fatalf("AC2: host laptop, which returned it only at plan, skips it at code: %q", why)
	}
	if why, skip := cannotHere(it, "nuc", hosts); !skip || why != "" {
		t.Fatalf("AC2: host nuc, which returned it at code, does not skip it quietly while laptop may take it: %v %q", skip, why)
	}
	if got := ableHosts(hosts, it); len(got) != 1 || got[0].Host != "laptop" {
		t.Fatalf("AC2: a story is deferred to a host that returned it: %+v", got)
	}
	it.Cannot = append(it.Cannot, factory.Cannot{Station: "code", Host: "laptop", Reason: "no docker"})
	why, skip := cannotHere(it, "nuc", hosts)
	if !skip {
		t.Fatal("AC3: a host that returned the story claims it")
	}
	for _, want := range []string{"host nuc: no flyctl", "host laptop: no docker", "waits at code"} {
		if !strings.Contains(why, want) {
			t.Fatalf("AC3: the wait %q does not name %q", why, want)
		}
	}
	if why, skip := cannotHere(it, "nuc", []factory.HostLoad{{Host: "nuc"}, {Host: "laptop"}, {Host: "spare"}}); !skip || why != "" {
		t.Fatalf("AC3: a third joined host that may take it, and the story still waits: %q", why)
	}
}
