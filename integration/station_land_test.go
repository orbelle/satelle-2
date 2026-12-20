package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

const stationLandWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["scope"], return = "code", rounds = 3, next = "update" }
update = { action = "land", command = "land", %s next = "apply" }
apply = { action = "apply", next = "done" }
done = { terminal = true }
`

const landingScript = `#!/bin/sh
set -e
log=%s
if [ -e "$log.busy" ]; then echo overlap >> "$log"; fi
touch "$log.busy"
git fetch -q origin "$SATELLE_BRANCH"
git merge -q --no-edit -m "land $SATELLE_ITEM" "$SATELLE_SHA"
git push -q origin HEAD:refs/heads/main
echo "$SATELLE_ITEM" >> "$log"
echo "landed $SATELLE_ITEM"
rm "$log.busy"
`

const refusingScript = `#!/bin/sh
echo "main is protected: the push was refused" >&2
exit 1
`

func stationLandRepo(t *testing.T, script, route string) (*rebaseFixture, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "landed")
	x := rebaseRepoWith(t, fmt.Sprintf(stationLandWorkflow, route), map[string]string{
		".satelle/satelle.toml": "name = \"app\"\nmode = \"observe\"\n[members.self]\norigin = \"{origin}\"\nmain = \"main\"\n" +
			"[members.self.commands]\nland = \"sh land.sh\"\n",
		".satelle/gates.toml": "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\n",
		"land.sh":             fmt.Sprintf(script, policy.ShellQuote(log)),
	}, nil)
	x.fetchStory = true
	return x, log
}

func landEvent(t *testing.T, s *factory.State, id string) map[string]string {
	t.Helper()
	for _, e := range s.ItemEvents(id) {
		if e.Operation != "item.land" {
			continue
		}
		var ev map[string]string
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	return nil
}

func TestAC1ThePrimaryRunsTheLandCommandOfAStoryAtALandStationAndRecordsTheLanding(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	id, rev := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "apply" && !it.Done || !slices.Contains(it.Completed, "update") {
		t.Fatalf("AC1: %s at %s (completed %v), not landed past update\n%s", id, it.Station, it.Completed, x.log)
	}
	tip := strings.TrimSpace(git(t, x.origin, "rev-parse", "refs/heads/main"))
	ev := landEvent(t, s, id)
	if ev == nil || ev["revision"] != tip || ev["reviewed"] != rev || ev["output"] == "" {
		t.Fatalf("AC1: item.land %v, want the landed tip %s, the reviewed revision %s and the output", ev, tip, rev)
	}
	if out, err := x.f.Blob(ev["output"]); err != nil || !strings.Contains(string(out), "landed "+id) {
		t.Fatalf("AC1: the recorded output %q does not hold the land command's: %v", out, err)
	}
	if s.LandedRevision(id) != tip {
		t.Fatalf("AC1: landed revision %s, want %s", s.LandedRevision(id), tip)
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != id+"\n" {
		t.Fatalf("AC1: the land command ran for %q, want %s: %v", got, id, err)
	}
}

func TestAC2ARefusedLandTakesTheStationsReturn(t *testing.T) {
	t.Parallel()
	x, _ := stationLandRepo(t, refusingScript, `return = "code", rounds = 2,`)
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "code" || it.Hold != nil {
		t.Fatalf("AC2: %s at %s held %+v, want returned to code\n%s", id, it.Station, it.Hold, x.log)
	}
	returned := false
	for _, e := range s.ItemEvents(id) {
		if e.Operation == factory.OpReturn && strings.Contains(e.Evidence, "main is protected") && strings.Contains(e.Evidence, `"gate":"land"`) {
			returned = true
		}
	}
	if !returned || landEvent(t, s, id) != nil {
		t.Fatalf("AC2: the return does not name the refusal, or a landing was recorded\n%s", x.log)
	}
}

func TestAC2ARefusedLandAtAStationWithoutAReturnHoldsTheStoryNamingTheRefusal(t *testing.T) {
	t.Parallel()
	x, _ := stationLandRepo(t, refusingScript, "")
	id, _ := x.coded("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	it := x.state().Items[id]
	if it.Station != "update" || it.Hold == nil || it.Hold.Obligation != "land" || !strings.Contains(it.Hold.Evidence, "main is protected") {
		t.Fatalf("AC2: %s at %s held %+v, want held at update naming the refusal\n%s", id, it.Station, it.Hold, x.log)
	}
}

func TestAC3ThePrimaryLandsSeveralStoriesAtLandOneAtATimeInQueueOrder(t *testing.T) {
	t.Parallel()
	x, log := stationLandRepo(t, landingScript, "")
	first, _ := x.coded("the first process change", map[string]string{"first.txt": "1\n"})
	second, _ := x.coded("the second process change", map[string]string{"second.txt": "2\n"})
	third, _ := x.coded("the third process change", map[string]string{"third.txt": "3\n"})
	ours := []string{first, second, third}
	var queued []string
	for _, it := range x.state().Queue() {
		if slices.Contains(ours, it.ID) {
			queued = append(queued, it.ID)
		}
	}
	x.sweep()
	got, err := os.ReadFile(log)
	if err != nil || string(got) != strings.Join(queued, "\n")+"\n" {
		t.Fatalf("AC3: landed %q, want one at a time in queue order %v: %v\n%s", got, queued, err, x.log)
	}
	s := x.state()
	for _, id := range queued {
		if ev := landEvent(t, s, id); ev == nil {
			t.Fatalf("AC3: %s has no landing recorded\n%s", id, x.log)
		}
	}
}
