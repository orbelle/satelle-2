package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

// Stage 7 (S10): satelle serve drives stories with no person typing a
// transition. The agent is an external boundary: a fake agent script,
// launched through the launchers agents.toml declares, works the story
// through the real CLI (satelle commit, push, done).

// fakeAgent works one story in its worktree. Its behaviour per story comes
// from behaviour-<item> in its directory: work (default), die (exit without
// done), broken-once (commit a file the unit gate rejects, and remove it
// when the prompt carries that finding), wait-peer (start only once
// another story's session has started too), slow (work after 2s), hang
// (never finish), break-on-rework (from epoch 2 commit the rejected
// file), await (record its pid, then work only once go-<item> exists) or
// unpushed-hang (at epoch 1 commit without pushing, record its pid and
// never finish; later epochs work) or cannot (on a host that cannot-<item>
// names, end with satelle done --cannot and the reason it gives; elsewhere
// work).
// Every session appends itself to writers-<item>; when watch names a pid,
// it first records whether that process still runs.
const fakeAgent = `#!/bin/sh
set -e
dir=%s
export FAKE_AGENT_DIR="$dir"
if [ -n "${SATELLE_RECOVERY:-}" ]; then
	printf '%%s' "$1" > "$dir/recovery-prompt-$SATELLE_SESSION.txt"
	env | grep '^SATELLE_' | sort > "$dir/recovery-env-$SATELLE_SESSION"
	"$SATELLE_BIN" serve --recovery "$SATELLE_RECOVERY" > "$dir/recovery-serve-$SATELLE_SESSION" 2>&1 || echo "exit $?" >> "$dir/recovery-serve-$SATELLE_SESSION"
	echo "recovered $SATELLE_RECOVERY" >> "recovered-$SATELLE_RECOVERY.txt"
	git add "recovered-$SATELLE_RECOVERY.txt"
	git -c user.name=Fixture -c user.email=fixture@example.com -c commit.gpgsign=false commit -q -m "recover $SATELLE_RECOVERY"
	exit 0
fi
# What the session was given (login-06 AC5, AC6): its environment, its
# arguments, and the bearer file it names with that file's mode.
env > "$dir/env-$SATELLE_ITEM-$SATELLE_EPOCH"
printf '%%s\n' "$0" "$@" > "$dir/args-$SATELLE_ITEM-$SATELLE_EPOCH"
if [ -n "${SATELLE_TOKEN_FILE:-}" ] && [ -f "$SATELLE_TOKEN_FILE" ]; then
	cp "$SATELLE_TOKEN_FILE" "$dir/token-$SATELLE_ITEM-$SATELLE_EPOCH"
	stat -c %%a "$SATELLE_TOKEN_FILE" > "$dir/token-mode-$SATELLE_ITEM-$SATELLE_EPOCH"
fi
echo "$SATELLE_ITEM $SATELLE_EPOCH $$" >> "$dir/writers-$SATELLE_ITEM"
prev="$dir/pid-$SATELLE_ITEM-$((SATELLE_EPOCH-1))"
if [ -f "$prev" ]; then
	alive=dead
	for p in $(cat "$prev"); do
		st=$(awk '{print $3}' "/proc/$p/stat" 2>/dev/null || true)
		if [ -n "$st" ] && [ "$st" != Z ]; then alive=alive; fi
	done
	echo $alive > "$dir/.watched-$SATELLE_ITEM-$SATELLE_EPOCH"
	mv "$dir/.watched-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/watched-$SATELLE_ITEM-$SATELLE_EPOCH"
fi
printf '%%s' "$1" > "$dir/prompt-$SATELLE_ITEM-$SATELLE_EPOCH.txt"
if [ -n "${SATELLE_SESSION_DIR:-}" ] && [ -d "$SATELLE_SESSION_DIR" ]; then
	ls -A "$SATELLE_SESSION_DIR" > "$dir/sessiondir-$SATELLE_ITEM-$SATELLE_EPOCH"
	echo "written by epoch $SATELLE_EPOCH" > "$SATELLE_SESSION_DIR/agent-note"
fi
behaviour=$(cat "$dir/behaviour-$SATELLE_ITEM" 2>/dev/null || echo work)
# Unavailable services print before anything else: quota (exit 75 with a
# SATELLE-WAIT first line, its reset from reset-<item>) and expired (a
# harness's own expiry message, exit 1).
case "$behaviour" in
quota)
	echo "SATELLE-WAIT quota $(cat "$dir/reset-$SATELLE_ITEM" 2>/dev/null || echo 2099-01-01T00:00:00Z)"
	echo "usage limit reached"
	exit 75 ;;
expired)
	echo "Your session has expired"
	exit 1 ;;
esac
echo "fake agent: $SATELLE_ITEM epoch $SATELLE_EPOCH in $PWD: $behaviour"
case "$behaviour" in
bind-quota-once)
	if [ "$SATELLE_EPOCH" -eq 1 ]; then
		printf '{"session_id":"bound-%%s","hook_event_name":"SessionStart","cwd":"%%s"}' "$SATELLE_SESSION" "$PWD" |
			"$SATELLE_BIN" hook claude SessionStart > "$dir/hook-$SATELLE_ITEM.out" 2>&1 || true
		echo partial > "partial-$SATELLE_ITEM.txt"
		git add "partial-$SATELLE_ITEM.txt"
		"$SATELLE_BIN" commit -m "partial work on $SATELLE_ITEM"
		exit 75
	fi ;;
die) exit 3 ;;
cannot)
	while read -r host reason; do
		case "$PWD" in
		*/"$host"-wt/*)
			"$SATELLE_BIN" done --cannot "$reason" > "$dir/cannot-out-$SATELLE_ITEM-$SATELLE_EPOCH" 2>&1 || echo "exit $?" >> "$dir/cannot-out-$SATELLE_ITEM-$SATELLE_EPOCH"
			exit 0 ;;
		esac
	done < "$dir/cannot-$SATELLE_ITEM" ;;
unpushed-hang)
	if [ "$SATELLE_EPOCH" -eq 1 ]; then
		echo "unpushed $SATELLE_ITEM" > "unpushed-$SATELLE_ITEM.txt"
		git add "unpushed-$SATELLE_ITEM.txt"
		"$SATELLE_BIN" commit -m "unpushed work on $SATELLE_ITEM"
		echo $$ > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
		mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
		exec sleep 600
	fi ;;
slow) sleep 2 ;;
hang)
	echo $$ > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	exec sleep 600 ;;
await)
	echo $$ > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	i=0
	while [ ! -e "$dir/go-$SATELLE_ITEM" ]; do
		[ -d "$dir" ] || { echo "never released"; exit 5; }
		i=$((i+1)); [ $i -gt 72000 ] && { echo "never released"; exit 5; }
		sleep 0.05
	done ;;
background|background-await)
	sleep 600 > /dev/null 2>&1 &
	grouped=$!
	own=$(bash -c 'set -m; sleep 600 > /dev/null 2>&1 & echo $!')
	echo "$grouped $own" > "$dir/.bg-$SATELLE_ITEM"
	mv "$dir/.bg-$SATELLE_ITEM" "$dir/bg-$SATELLE_ITEM"
	if [ "$behaviour" = background-await ]; then
		echo $$ > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
		mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
		while [ ! -e "$dir/go-$SATELLE_ITEM" ]; do sleep 0.05; done
	fi ;;
worker)
	(trap '' TERM; i=0; while [ $i -lt 3000 ]; do i=$((i+1)); sleep 0.2; done) &
	echo "$$ $!" > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	exec sleep 600 ;;
linger-broken)
	if [ "$SATELLE_EPOCH" -eq 1 ]; then echo x > broken; git add broken; else git rm -q broken; fi ;;
break-on-rework)
	if [ "$SATELLE_EPOCH" -gt 1 ]; then echo x > broken; git add broken; fi ;;
broken-once)
	if grep -q "unit: unit-broken" "$dir/prompt-$SATELLE_ITEM-$SATELLE_EPOCH.txt"; then git rm -q broken; else echo x > broken; git add broken; fi ;;
work-then-records)
	if ! git symbolic-ref -q HEAD > /dev/null; then
		echo "the plan for $SATELLE_ITEM" | "$SATELLE_BIN" attach plan --file - > "$dir/attach-$SATELLE_ITEM" 2>&1
		"$SATELLE_BIN" done > "$dir/done-$SATELLE_ITEM" 2>&1 || true
		exit 0
	fi ;;
records|records-missing)
	git rev-parse HEAD > "$dir/read-$SATELLE_ITEM"
	git symbolic-ref -q HEAD > "$dir/branch-$SATELLE_ITEM" || echo detached > "$dir/branch-$SATELLE_ITEM"
	printf '{"session_id":"%%s","hook_event_name":"SessionStart","cwd":"%%s"}' "$SATELLE_SESSION" "$PWD" |
		"$SATELLE_BIN" hook claude SessionStart > /dev/null 2>&1 || true
	printf '{"session_id":"%%s","hook_event_name":"PreToolUse","cwd":"%%s","tool_name":"Write","tool_input":{"file_path":"%%s/plan.md","content":"x"}}' "$SATELLE_SESSION" "$PWD" "$PWD" |
		"$SATELLE_BIN" hook claude PreToolUse > "$dir/write-$SATELLE_ITEM" 2>&1 || true
	if [ "$behaviour" = records ]; then
		echo "the plan for $SATELLE_ITEM" | "$SATELLE_BIN" attach plan --file - > "$dir/attach-$SATELLE_ITEM" 2>&1
	fi
	"$SATELLE_BIN" done > "$dir/done-$SATELLE_ITEM" 2>&1 || true
	exit 0 ;;
wait-peer)
	touch "$dir/started-$SATELLE_ITEM"
	i=0
	while [ "$(ls "$dir" | grep -c '^started-')" -lt 2 ]; do
		i=$((i+1)); [ $i -gt 400 ] && { echo "no peer started"; exit 4; }
		sleep 0.05
	done ;;
esac
echo "$SATELLE_ITEM $SATELLE_EPOCH" >> "work-$SATELLE_ITEM.txt"
git add "work-$SATELLE_ITEM.txt"
"$SATELLE_BIN" commit -m "work on $SATELLE_ITEM"
"$SATELLE_BIN" push
# A lingering session records its pid before satelle done: once done has
# presented, the driver may stop the session before done itself returns.
lingers=
if { [ "$behaviour" = linger ] || [ "$behaviour" = linger-broken ]; } && [ "$SATELLE_EPOCH" -eq 1 ]; then
	lingers=1
	echo $$ > "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH"
	mv "$dir/.pid-$SATELLE_ITEM-$SATELLE_EPOCH" "$dir/pid-$SATELLE_ITEM-$SATELLE_EPOCH"
fi
"$SATELLE_BIN" done
if [ "$behaviour" = background ]; then
	touch "$dir/exiting-$SATELLE_ITEM"
fi
if [ -n "$lingers" ]; then
	exec sleep 600
fi
`

// fakeManager is a terminal manager: it starts the launch command in the
// background and returns at once (or, when manager-exit exists, fails with
// that status after starting it); the session lives while its pid does.
//
// While manager-block exists it has not started the session yet (a start
// in flight); while manager-hold exists it holds its acknowledgement
// after the session started. The session marks itself with .running-NAME
// in its directory, which the probe reads relative to where it runs.
const fakeManager = `#!/bin/sh
name=$1
shift
touch %[1]s/manager-entered
while [ -f %[1]s/manager-block ]; do sleep 0.05; done
touch ".running-$name"
"$@" > %[1]s/$name.out 2>&1 &
echo $! > %[1]s/$name.pid
while [ -f %[1]s/manager-hold ]; do sleep 0.05; done
if [ -f %[1]s/manager-exit ]; then exit "$(cat %[1]s/manager-exit)"; fi
`

// fakeReviewer is a cold reviewer of another family: its verdict goes to
// stdout. Per story (review-<item>) it waits on quota (default), approves,
// is busy with no reset (busy), approves once release-<item> exists (hold),
// or requests changes on its first call and approves after (reject-wait-once:
// the sibling approval waits once after that first rejection).
const fakeReviewer = `#!/bin/sh
dir=%s
item=${SATELLE_SESSION%%%%-*}
case "$SATELLE_SESSION" in
*-kaizen-*)
	echo "$1" > "$dir/kaizen-prompt-$item"
	echo run >> "$dir/kaizen-runs-$item"
	case "$(cat "$dir/kaizen-$item" 2>/dev/null || echo none)" in
	none) echo '{"change": false}' ;;
	hold)
		n=0
		while [ ! -e "$dir/release-kaizen-$item" ] && [ $n -lt 1200 ]; do n=$((n+1)); sleep 0.05; done
		echo '{"change": false}' ;;
	garbage) echo 'APPROVED' ;;
	esac
	exit 0 ;;
esac
echo "$SATELLE_AGENT $SATELLE_SESSION" >> "$dir/reviews-$item"
case "$(cat "$dir/review-$item" 2>/dev/null || echo wait)" in
approve) approved "$1" ;;
reject-once)
	if [ "$(wc -l < "$dir/reviews-$item")" -eq 1 ]; then
		printf '%%s\n' CHANGES_REQUESTED "acceptance-unmet work-$item.txt:1 AC1 introduced the holder is never shown"
	else
		approved "$1"
	fi ;;
reject-both-once)
	case "$(wc -l < "$dir/reviews-$item")" in
	1) printf '%%s\n' CHANGES_REQUESTED "acceptance-unmet work-$item.txt:1 AC1 introduced the holder is never shown" ;;
	2) printf '%%s\n' CHANGES_REQUESTED "free-holder-shown work-$item.txt:1 AC2 introduced a free story shows a holder" ;;
	*) approved "$1" ;;
	esac ;;
reject-wait-once)
	case "$(wc -l < "$dir/reviews-$item")" in
	1) printf '%%s\n' CHANGES_REQUESTED "acceptance-unmet work-$item.txt:1 AC1 introduced the holder is never shown" ;;
	2) echo 'SATELLE-WAIT quota 1999-01-01T00:00:00Z'; exit 75 ;;
	*) approved "$1" ;;
	esac ;;
busy) echo 'SATELLE-WAIT busy'; exit 75 ;;
hold)
	n=0
	while [ ! -e "$dir/release-$item" ] && [ $n -lt 1200 ]; do n=$((n+1)); sleep 0.05; done
	approved "$1" ;;
pass-wait-once)
	if [ "$(wc -l < "$dir/reviews-$item")" -eq 2 ]; then
		echo 'SATELLE-WAIT quota 1999-01-01T00:00:00Z'; exit 75
	fi
	approved "$1" ;;
*) echo 'SATELLE-WAIT quota 2099-01-01T00:00:00Z'; exit 75 ;;
esac
`

// fakeStop is the manager's stop command: it ends the session's process.
const fakeStop = `#!/bin/sh
kill "$(cat %s/$1.pid)" 2>/dev/null
exit 0
`

// fakeProbe is the manager's alive probe, run in the session's directory:
// 0 while the session's marker is there and its pid runs,
// 1 once it is gone; while probe-fail holds a count above zero it fails
// (exit 2, the state unknown) and counts down.
const fakeProbe = `#!/bin/sh
dir=%s
if [ -f "$dir/probe-fail" ]; then
	n=$(cat "$dir/probe-fail")
	if [ "$n" -gt 0 ]; then echo $((n-1)) > "$dir/probe-fail"; exit 2; fi
fi
[ -e ".running-$1" ] || exit 1
[ -f "$dir/$1.pid" ] || exit 1
kill -0 "$(cat "$dir/$1.pid")" 2>/dev/null || exit 1
`

type driverFixture struct {
	c                *cli
	repo, project    string
	agentDir, wtRoot string
}

// driverRepo is a control repository whose member self is worked by the
// driver: backlog (story shape) -> code (task code, pool) -> unit (enforce)
// -> approval (judge and approval) -> approved. The default launcher is
// a terminal manager: manager says whether it is installed (a fake one) or
// missing (headless is the fallback).
func driverRepo(t *testing.T, manager bool) *driverFixture {
	t.Helper()
	return driverRepoTuned(t, manager, nil)
}

func driverRepoTuned(t *testing.T, manager bool, tune func(project string)) *driverFixture {
	t.Helper()
	// The fixture identity is the process's (TestMain); the cache travels in
	// the command environment so the test may run in parallel.
	c := newCLI(t)
	c.env = append(c.env, "XDG_CACHE_HOME="+t.TempDir())
	x := &driverFixture{c: c, repo: filepath.Join(testutil.TempDir(t), "app"), agentDir: testutil.TempDir(t)}
	x.project = filepath.Join(x.repo, ".satelle")
	x.wtRoot = filepath.Join(filepath.Dir(x.repo), "app-wt")
	agent := filepath.Join(x.agentDir, "agent.sh")
	writeFile(t, agent, fmt.Sprintf(fakeAgent, x.agentDir))
	hc := filepath.Join(x.agentDir, "missing-manager")
	if manager {
		hc = filepath.Join(x.agentDir, "manager.sh")
		writeFile(t, hc, fmt.Sprintf(fakeManager, x.agentDir))
	}
	probe := filepath.Join(x.agentDir, "probe.sh")
	writeFile(t, probe, fmt.Sprintf(fakeProbe, x.agentDir))
	reviewer := filepath.Join(x.agentDir, "reviewer.sh")
	writeFile(t, reviewer, withApproved(fmt.Sprintf(fakeReviewer, x.agentDir)))
	stop := filepath.Join(x.agentDir, "stop.sh")
	writeFile(t, stop, fmt.Sprintf(fakeStop, x.agentDir))
	unit := filepath.Join(x.agentDir, "unit.sh")
	writeFile(t, unit, fmt.Sprintf("#!/bin/sh\nif test -e broken || test -e %s/flaky; then echo \"SATELLE-FINDING unit-broken the file broken must not exist\"; exit 1; fi\n", x.agentDir))
	for _, p := range []string{agent, hc, probe, reviewer, stop, unit} {
		_ = os.Chmod(p, 0o755)
	}
	if err := os.Mkdir(x.repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, x.repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(x.repo, ".git", "info", "exclude"), ".running-*\n")
	c.expect(0, x.repo, "init")
	writeFile(t, filepath.Join(x.project, "satelle.toml"), fmt.Sprintf(`name = "app"
mode = "observe"

[members.self]
origin = "git@example.com:app.git"

[members.self.commands]
unit = %q
strict = 'echo "SATELLE-FINDING strict-fail never passes"; exit 1'

[driver]
max_parallel = 2
`, unit))
	writeFile(t, filepath.Join(x.project, "agents.toml"), fmt.Sprintf(`[launchers]
default = "hc"
fallback = "headless"
hc = { start = [%q, "{session}", "{launch}"], alive = [%q, "{session}"], stop = [%q, "{session}"] }

[agents.claude]
harness = "fake"
family = "anthropic"
cost = "low"
suited_to = ["code"]
max_risk = "medium"
max_parallel = 2
launch = [%q, "{prompt}"]

[agents.pricey]
harness = "fake"
family = "anthropic"
cost = "high"
suited_to = ["code"]
max_risk = "high"
launch = [%q, "{prompt}"]

[agents.grok]
harness = "fake"
family = "xai"
suited_to = ["review"]
max_risk = "high"
read_only = true
launch = [%q, "{prompt}"]

[rosters]
code-review = ["grok"]

[judges]
session = "cold"
`, hc, probe, stop, agent, agent, reviewer))
	writeFile(t, filepath.Join(x.project, "gates.toml"), `[gates]
story-shape = { kind = "check", builtin = "fields", shape = true }
scope = { kind = "check", builtin = "scope" }
unit = { kind = "check", command = "unit", mode = "enforce" }
strict = { kind = "check", command = "strict", mode = "enforce" }
review = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all", mode = "enforce" }
approve = { kind = "approval", role = "reviewer", mode = "enforce" }
glance = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all" }
`)
	writeFile(t, filepath.Join(x.project, "kinds", "story.toml"), `criteria = "Acceptance criteria"
[[sections]]
heading = "Description"
required = true
[[sections]]
heading = "Acceptance criteria"
required = true
`)
	writeFile(t, filepath.Join(x.project, "workflows", "delivery.toml"), `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"

[stations]
backlog = { gates = ["story-shape"], next = "code" }
unit = { gates = ["unit"], return = "code", rounds = 3, next = "approval" }
approval = { gates = ["review", "approve"], return = "code", rounds = 3, next = "done" }
done = { terminal = true }

[stations.code]
role = "developer"
task = "code"
risk = "medium"
skill = "coder"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**"]
commands = ["unit"]
gates = ["scope"]
return = "code"
rounds = 3
next = "unit"
`)
	writeFile(t, filepath.Join(x.project, "constitution.md"), "CONSTITUTION-TEXT: stop at the source.\n")
	writeFile(t, filepath.Join(x.project, "principles", "small-steps.md"), "PRINCIPLE-TEXT: one behaviour per commit.\n")
	writeFile(t, filepath.Join(x.project, "skills", "coder.md"), "+++\nprinciples = [\"small-steps\"]\n+++\nSKILL-TEXT: write the test first.\n")
	writeFile(t, filepath.Join(x.project, "skills", "code-review.md"), "+++\nrubric = [\"acceptance-unmet\"]\n+++\nReview.\n")
	writeFile(t, filepath.Join(x.project, "skills", "approval.md"), read(t, filepath.Join("testdata", "approval.md")))
	c.expect(0, x.repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,intake,operator")
	c.expect(0, x.repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	if tune != nil {
		tune(x.project)
	}
	commit(t, x.repo, "delivery policy")
	c.expect(0, x.repo, "policy", "apply", "main")
	origin := filepath.Join(filepath.Dir(x.repo), "origin.git")
	git(t, filepath.Dir(x.repo), "init", "-q", "--bare", "-b", "main", origin)
	git(t, x.repo, "remote", "add", "origin", origin)
	git(t, x.repo, "push", "-q", "origin", "main")
	c.expect(0, x.repo, "member", "add", "self", "--checkout", x.repo, "--worktrees", x.wtRoot)
	return x
}

// story raises a story as the agent principal (intake), with a behaviour
// for the fake agent.
func (x *driverFixture) story(t *testing.T, title, behaviour string) string {
	t.Helper()
	file := writeTemp(t, fmt.Sprintf(`+++
title = %q
+++
## Description
As an operator, I want %s, so that I can see it.

## Acceptance criteria
1. Given a leased story, when I run status, then the holder is shown.
2. Given a free story, when I run status, then no holder is shown.
`, title, title))
	id := x.c.confirm(x.repo, x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
	if behaviour != "" {
		writeFile(t, filepath.Join(x.agentDir, "behaviour-"+id), behaviour)
	}
	return id
}

func (x *driverFixture) serve(t *testing.T, args ...string) string {
	t.Helper()
	// The fixture's stories are placed before its first serve, which would
	// park them (x01 D9): these tests adopt them.
	return x.c.expect(0, x.repo, append([]string{"serve", "--once", "--adopt-existing"}, args...)...)
}

// until runs serve --once until done holds for the snapshot, at most n times.
func (x *driverFixture) until(t *testing.T, n int, done func(*factory.State) bool, args ...string) (*factory.State, string) {
	t.Helper()
	var log strings.Builder
	for range n {
		log.WriteString(x.serve(t, args...))
		if s := snapshotOf(t, x.project); done(s) {
			return s, log.String()
		}
	}
	log.WriteString(sessionLogsText(filepath.Join(x.project, "runtime")))
	t.Fatalf("not reached after %d sweeps:\n%s", n, log.String())
	return nil, ""
}

func evidenceOf[T any](t *testing.T, s *factory.State, op, id string) []T {
	t.Helper()
	var out []T
	for _, e := range s.Events {
		if e.Operation == op && e.Subject == id {
			var v T
			if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
				t.Fatalf("%s: %v", op, err)
			}
			out = append(out, v)
		}
	}
	return out
}

type launchRecord struct {
	Agent, Launcher, Fallback, Prompt, Situation, Session, Worktree string
}

func (x *driverFixture) prompt(t *testing.T, id string, epoch int) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.agentDir, fmt.Sprintf("prompt-%s-%d.txt", id, epoch)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func atJudge(id string) func(*factory.State) bool {
	return func(s *factory.State) bool {
		it := s.Items[id]
		return it.Station == "approval" && it.CheckWait != nil
	}
}

// G14 up to the first judge station: one story from intake to the judge
// station, every transition the driver's, the agent selected from the pool
// with its reasons, launched through the fallback launcher with the exact
// prompt recorded, and the reviewer's quota wait recorded once and shown in
// the frame.
func TestServeDrivesAStoryToTheFirstJudgeStation(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "the lease holder", "")
	before := len(snapshotOf(t, x.project).Events)
	s, log := x.until(t, 6, atJudge(id))
	it := s.Items[id]
	if it.CheckWait.Cause != "quota" || it.CheckWait.Reset != "2099-01-01T00:00:00Z" || it.Hold != nil || it.Rejections["unit"] != 0 {
		t.Fatalf("at the judge station: %+v\n%s", it, log)
	}
	if !slices.Equal(it.Completed, []string{"backlog", "code", "unit"}) {
		t.Fatalf("completed %v", it.Completed)
	}
	// No event after intake is a person's: claims are the agent's, gates
	// and moves Satelle's.
	for _, e := range s.Events[before:] {
		if e.ActorKind == ledger.KindPerson {
			t.Fatalf("a person's event: %+v", e)
		}
		switch e.Operation {
		case "claim", "push", factory.OpPresent:
			if e.Actor != "claude" || e.ActorKind != ledger.KindAgent {
				t.Fatalf("%s by %s (%s)", e.Operation, e.Actor, e.ActorKind)
			}
		case factory.OpSelected, factory.OpLaunch, factory.OpGateResult, factory.OpAdvance:
			if e.Actor != "satelle" {
				t.Fatalf("%s by %s", e.Operation, e.Actor)
			}
		}
	}
	// Selection: the cheapest suited agent with a principal; the reasons
	// the others were dropped are recorded.
	type selection struct {
		Chosen, Why, Rule, Task, Risk string
		Candidates                    []struct{ Agent, Dropped string }
	}
	// The judge runner records its reviewers' selections too, at approval.
	var sels []selection
	for _, e := range s.Events {
		if e.Operation == factory.OpSelected && e.Subject == id && e.Station == "code" {
			var v selection
			if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
				t.Fatal(err)
			}
			sels = append(sels, v)
		}
	}
	if len(sels) != 1 || sels[0].Chosen != "claude" || sels[0].Task != "code" || sels[0].Risk != "medium" || sels[0].Rule == "" {
		t.Fatalf("selection: %+v", sels)
	}
	dropped := map[string]string{}
	for _, c := range sels[0].Candidates {
		dropped[c.Agent] = c.Dropped
	}
	if !strings.Contains(dropped["pricey"], "no agent principal") || !strings.Contains(dropped["grok"], "not suited") || dropped["claude"] != "" {
		t.Fatalf("candidates: %+v", sels[0].Candidates)
	}
	// Launch: the terminal manager is missing, so headless; the prompt the
	// agent received is exactly the recorded blob.
	launches := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
	if len(launches) != 1 || launches[0].Launcher != "headless" || !strings.Contains(launches[0].Fallback, "not installed") ||
		launches[0].Situation != "fresh" || launches[0].Worktree != filepath.Join(x.wtRoot, id) {
		t.Fatalf("launch: %+v", launches)
	}
	prompt := x.prompt(t, id, 1)
	if factory.BlobDigest([]byte(prompt)) != launches[0].Prompt {
		t.Fatalf("the recorded prompt %s is not what the session got", launches[0].Prompt)
	}
	for _, want := range []string{"CONSTITUTION-TEXT", "PRINCIPLE-TEXT", "SKILL-TEXT", "the lease holder", "As an operator",
		"AC1: Given a leased story", "AC2: Given a free story", "\".satelle/**\"", "unit: " + filepath.Join(x.agentDir, "unit.sh"), "\"$SATELLE_BIN\" done", "story/" + id} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	// Gates ran on the presented revision; the judge wait is recorded once.
	results := evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id)
	var got []string
	for _, r := range results {
		got = append(got, r.Gate+"="+r.Result)
	}
	if strings.Join(got, ",") != "story-shape=pass,scope=pass,unit=pass,review=wait,approve=wait" {
		t.Fatalf("gate results: %v", got)
	}
	// Story sto_5c430ce3 AC1, AC2: the performer's prompt holds the
	// constitution section before the principle and skill, and the
	// judge's recorded prompt holds the same section.
	section := "## Constitution\n\nThe factory's constitution, at the applied policy: what the repository is, its boundaries and its standing rules.\n" +
		"\n### .satelle/constitution.md\n\nCONSTITUTION-TEXT: stop at the source.\n"
	if c, p := strings.Index(prompt, section), strings.Index(prompt, "PRINCIPLE-TEXT"); c < 0 || p < c {
		t.Fatalf("the performer's prompt lacks the constitution before its principle:\n%s", prompt)
	}
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	judged := 0
	for _, r := range results {
		for _, a := range r.Reviews {
			blob, err := f.Blob(a.Prompt)
			if err != nil || !strings.Contains(string(blob), section) {
				t.Fatalf("%s: the reviewer's recorded prompt %s lacks the constitution (%v):\n%s", r.Gate, a.Prompt, err, blob)
			}
			judged++
		}
	}
	if judged == 0 {
		t.Fatal("no reviewer prompt was recorded")
	}
	n := len(s.Events)
	x.serve(t)
	if after := snapshotOf(t, x.project); len(after.Events) != n {
		t.Fatalf("a repeated judge wait was recorded again: %v", after.Events[n:])
	}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if st := fr.Stories[0]; st.State != "waiting" || st.Station != "approval" || st.Waiting == nil || !strings.Contains(*st.Waiting, "quota") {
		t.Fatalf("frame: %+v", st)
	}
}

// Two stories run at once, each in its own worktree: each fake session
// waits until the other has started, so both must be running together.
func TestServeRunsStoriesInParallel(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	a := x.story(t, "first", "wait-peer")
	b := x.story(t, "second", "wait-peer")
	s, log := x.until(t, 6, func(s *factory.State) bool { return atJudge(a)(s) && atJudge(b)(s) })
	for _, id := range []string{a, b} {
		l := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
		if len(l) != 1 || l[0].Worktree != filepath.Join(x.wtRoot, id) {
			t.Fatalf("%s launches: %+v\n%s", id, l, log)
		}
		if out, err := sessionLogText(t, x.project, id, 1); err != nil || strings.Contains(out, "no peer") {
			t.Fatalf("%s did not run beside the other: %s %v", id, out, err)
		}
	}
}

// An enforced unit gate rejects the presentation: the story returns to
// code with the finding, the next session's prompt carries it (rework),
// and the corrected presentation reaches the judge station.
func TestServeReturnsARejectedStoryWithFindings(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "rework", "broken-once")
	s, log := x.until(t, 10, atJudge(id))
	it := s.Items[id]
	if it.Rejections["unit"] != 1 || it.Epoch != 2 {
		t.Fatalf("rejections %v epoch %d\n%s", it.Rejections, it.Epoch, log)
	}
	type ret struct {
		From, To string
		Round    int
		Failed   []struct {
			Gate     string
			Findings []factory.Finding
		}
	}
	returns := evidenceOf[ret](t, s, factory.OpReturn, id)
	if len(returns) != 1 || returns[0].From != "unit" || returns[0].To != "code" || returns[0].Round != 1 ||
		len(returns[0].Failed) != 1 || returns[0].Failed[0].Findings[0].ID != "unit-broken" {
		t.Fatalf("returns: %+v", returns)
	}
	if strings.Contains(x.prompt(t, id, 1), "Findings from the last failed presentation") {
		t.Fatal("the first prompt has findings")
	}
	rework := x.prompt(t, id, 2)
	for _, want := range []string{"Situation: rework", "Findings from the last failed presentation", "unit: unit-broken: the file broken must not exist"} {
		if !strings.Contains(rework, want) {
			t.Fatalf("the rework prompt lacks %q:\n%s", want, rework)
		}
	}
}

// claimLapsed leaves id leased to claude by a worker that vanished: a lease
// whose expiry has passed.
func (x *driverFixture) claimLapsed(t *testing.T, id string) {
	t.Helper()
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = func() time.Time { return time.Now().Add(-time.Hour) }
	if _, err := f.Claim("claude", factory.Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
}

// A lapsed lease is re-dispatched once, with the earlier session's log in a
// resume context, through a terminal manager whose sessions outlive their
// start command; a second lapse (the session ends without done) holds the
// story as abandoned, and the frame shows it held.
func TestServeRedispatchesALapsedLeaseThenHolds(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, true)
	ok := x.story(t, "resumed", "")
	x.claimLapsed(t, ok)
	s, log := x.until(t, 6, atJudge(ok), "--tick", "100ms")
	lapses := evidenceOf[struct {
		Cause  string
		Epoch  int
		Lapses int
	}](t, s, factory.OpLapse, ok)
	if len(lapses) != 1 || lapses[0].Cause != "lapsed" || lapses[0].Epoch != 1 || lapses[0].Lapses != 1 {
		t.Fatalf("lapses: %+v\n%s", lapses, log)
	}
	l := evidenceOf[launchRecord](t, s, factory.OpLaunch, ok)
	if len(l) != 1 || l[0].Launcher != "hc" || l[0].Situation != "resume" || l[0].Session != ok+"-2" {
		t.Fatalf("launch: %+v", l)
	}
	if p := x.prompt(t, ok, 2); !strings.Contains(p, "## Resume") {
		t.Fatalf("resume prompt: %s", p)
	}
	if _, err := os.Stat(filepath.Join(x.agentDir, ok+"-2.pid")); err != nil {
		t.Fatalf("the manager did not start the session: %v", err)
	}

	gone := x.story(t, "abandoned", "die")
	x.claimLapsed(t, gone)
	x.serve(t, "--tick", "100ms")
	s = snapshotOf(t, x.project)
	it := s.Items[gone]
	if it.Hold == nil || it.Hold.Obligation != "abandoned" || it.Lease != nil {
		t.Fatalf("abandoned: %+v %+v", it.Hold, it.Lease)
	}
	causes := evidenceOf[struct{ Cause string }](t, s, factory.OpLapse, gone)
	if len(causes) != 2 || causes[0].Cause != "lapsed" || causes[1].Cause != "ended" {
		t.Fatalf("lapses: %+v", causes)
	}
	n := len(s.Events)
	x.serve(t, "--tick", "100ms")
	if after := snapshotOf(t, x.project); slices.ContainsFunc(after.Events[n:], func(e factory.Event) bool { return e.Operation != factory.OpSessionLogStored }) {
		t.Fatalf("a held story was dispatched again: %+v", after.Events[n:])
	}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	for _, st := range fr.Stories {
		if st.ID == gone && (st.State != "held" || st.Obligation != "abandoned") {
			t.Fatalf("frame: %+v", st)
		}
	}
}
