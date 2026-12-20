package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const heldApprover = `#!/bin/sh
p="$1"
f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
case "$p" in
*"An approval is APPROVED"*)
	touch DIR/approver-started
	while [ ! -e DIR/approver-release ]; do sleep 0.05; done
	echo "RISK normal the hub change is tested in depth at unit"; approved "$1" ;;
*) approved "$1" ;;
esac
`

const firstPRHolds = `#!/bin/sh
echo "$SATELLE_PR_ACTION $PWD" >> DIR/pr-calls
if [ "$(wc -l < DIR/pr-calls)" -eq 1 ]; then
	touch DIR/pr-started
	while [ ! -e DIR/pr-release ]; do sleep 0.05; done
fi
`

func TestAC1AC3AC4TheStandbyOpensNoPullRequestAndAFencedPrimarysPullRequestIsRefused(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	dir := x.agentDir
	writeFile(t, filepath.Join(dir, "risk-reviewer.sh"), withApproved(strings.ReplaceAll(heldApprover, "DIR", dir)))
	pr := filepath.Join(dir, "pr.sh")
	writeFile(t, pr, strings.ReplaceAll(firstPRHolds, "DIR", dir))
	if err := os.Chmod(pr, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(x.project, "satelle.toml")
	b0, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	parked := fmt.Sprintf("while [ ! -e %s/unpark ]; do sleep 0.05; done", dir)
	writeFile(t, conf, strings.Replace(string(b0), "[members.self.commands]\n",
		fmt.Sprintf("[members.self.commands]\npr = %q\nparked = %q\n", "sh "+pr, parked), 1))
	gates := filepath.Join(x.project, "gates.toml")
	g, err := os.ReadFile(gates)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, gates, string(g)+"parked = { kind = \"check\", command = \"parked\", mode = \"enforce\" }\n")
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "unpark"), nil, 0o644) })
	x.reapply(t, func(flow string) string {
		flow = strings.Replace(flow, `backlog = { gates = ["story-shape", "risk"], return = "backlog", rounds = 2, next = "code" }`, backlogLine, 1)
		return strings.Replace(flow, `approval = { gates = ["review", "approve"], return = "code", rounds = 3, next = "done" }`,
			"approval = { gates = [\"review\", \"approve\"], return = \"code\", rounds = 3, next = \"ship\" }\nship = { gates = [\"parked\"], next = \"done\" }", 1)
	})
	git(t, x.repo, "push", "-q", "origin", "main")

	j := joinedHubOver(t, x)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	b.d.Installed = func([]string) bool { return false }
	id := assessedStory(t, x, "hub status shows the holder")
	logs := func() string { return a.log.String() + "\n--- machine B\n" + b.log.String() }

	j.sweepUntil(t, a, id+"'s approver running on machine A", func(*factory.State) bool {
		_, err := os.Stat(filepath.Join(dir, "approver-started"))
		return err == nil
	})
	writeFile(t, filepath.Join(dir, "approver-release"), "")
	within(t, 60*time.Second, "machine A's pr command", logs, func() bool {
		_, err := os.Stat(filepath.Join(dir, "pr-started"))
		return err == nil
	})
	if _, due := j.state(t).PullRequestDue(id); !due {
		t.Fatalf("no pull request is due for %s\n%s", id, logs())
	}

	fence := j.state(t).Sequence
	for range 3 {
		b.sweep(t, t.Context())
	}
	if calls, _ := os.ReadFile(filepath.Join(dir, "pr-calls")); strings.Contains(string(calls), b.dir) {
		t.Fatalf("AC1: the standby ran the pr command:\n%s\n%s", calls, b.log.String())
	}
	if got := eventsFromHost(j.state(t), fence, b.name); len(got) != 0 {
		t.Fatalf("AC1: the standby recorded %+v\n%s", got, b.log.String())
	}

	j.lapseEveryLease()
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 2 || l.Host != b.name {
		t.Fatalf("AC3: the driver lease is %+v\n%s", l, logs())
	}
	fence = j.state(t).Sequence
	writeFile(t, filepath.Join(dir, "pr-release"), "")
	within(t, 60*time.Second, "machine A's refused pull request record", logs, func() bool {
		return strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced")
	})
	if !strings.Contains(a.log.String(), id+": pr record:") || !strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced") ||
		!strings.Contains(a.log.String(), "now a standby") || a.d.Primary() {
		t.Fatalf("AC4: machine A's pull request record was not refused as fenced:\n%s", a.log.String())
	}
	s := j.state(t)
	if got := eventsFromHost(s, fence, a.name); len(got) != 0 {
		t.Fatalf("AC4: the fenced primary recorded %+v", got)
	}
	opened := 0
	for _, e := range hubEvents(s, id, factory.OpPullRequest) {
		var p factory.PullRequest
		if err := json.Unmarshal([]byte(e.Evidence), &p); err != nil {
			t.Fatal(err)
		}
		if e.Host != b.name {
			t.Fatalf("AC4: a pull request was recorded by %s: %+v", e.Host, p)
		}
		if p.Action == "open" {
			opened++
		}
	}
	if opened != 1 {
		t.Fatalf("AC4: %d pull requests opened, want one by the new primary\n%s", opened, logs())
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "pr-calls"))
	if !strings.Contains(string(calls), "open "+a.dir) || !strings.Contains(string(calls), "open "+b.dir) {
		t.Fatalf("pr commands ran:\n%s", calls)
	}
}

func TestAC3AC4AnOldPrimaryWhoseSnapshotShowsANewerEpochIsAStandbyAtOnce(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	a.d.Tick = time.Hour
	a.d.Installed = func([]string) bool { return false }
	b.d.Installed = func([]string) bool { return false }
	j.x.story(t, "newer epoch", "work")
	a.sweep(t, t.Context())
	b.sweep(t, t.Context())
	if !a.d.Primary() || b.d.Primary() {
		t.Fatalf("AC1: primary on A %v, on B %v", a.d.Primary(), b.d.Primary())
	}

	j.lapseEveryLease()
	b.sweep(t, t.Context())
	if l := j.state(t).DriverLease; l.Epoch != 2 || l.Host != b.name {
		t.Fatalf("AC3: the driver lease is %+v\n%s", l, b.log.String())
	}
	fence := j.state(t).Sequence
	a.sweep(t, t.Context())
	if a.d.Primary() {
		t.Fatalf("AC4: machine A still counts itself primary:\n%s", a.log.String())
	}
	if !strings.Contains(a.log.String(), "driver lease: epoch 1 is fenced") ||
		!strings.Contains(a.log.String(), "driver lease: standby: the driver lease is held by "+b.principal+" on host machine-b at epoch 2;") {
		t.Fatalf("AC4: machine A does not log that it is now a standby:\n%s", a.log.String())
	}
	if got := eventsFromHost(j.state(t), fence, a.name); len(got) != 0 {
		t.Fatalf("AC4: the old primary recorded %+v", got)
	}
}
