package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

const stubClaude = `#!/bin/sh
dir=%s
printf '%%s\0' "$@" > "$dir/claude-argv-$SATELLE_ITEM-$SATELLE_EPOCH"
mode=default
prev=
for a in "$@"; do
	if [ "$prev" = --permission-mode ]; then mode=$a; fi
	case "$a" in --permission-mode=*) mode=${a#--permission-mode=} ;; esac
	prev=$a
done
if [ "$mode" != auto ]; then
	echo "stub claude: headless in mode $mode, every command waits for an approval no one gives"
	exit 0
fi
echo "$SATELLE_ITEM" > ".satelle/proposal-$SATELLE_ITEM.md"
git add ".satelle/proposal-$SATELLE_ITEM.md"
"$SATELLE_BIN" commit -m "propose $SATELLE_ITEM"
"$SATELLE_BIN" push
"$SATELLE_BIN" done
`

const headlessSubstrate = `name = "substrate"
kind = "story"
prefix = "sto"
version = 1
start = "propose"

[stations.propose]
role = "developer"
agent = "claude"
worktree = true
scope.write = [".satelle/**"]
scope.deny = [".satelle/runtime/**", ".satelle/*.local.toml"]
gates = ["scope"]
return = "propose"
rounds = 2
next = "done"

[stations.done]
terminal = true
`

type modeLaunch struct {
	Session string
	Mode    *struct{ Flag, Policy, Used string }
}

func TestAC4AFactoryLaunchingClaudeInAcceptEditsStillPerformsItsSubstrateStory(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	stub := filepath.Join(x.agentDir, "claude")
	writeFile(t, stub, fmt.Sprintf(stubClaude, x.agentDir))
	if err := os.Chmod(stub, 0o755); err != nil {
		t.Fatal(err)
	}
	agentsPath := filepath.Join(x.project, "agents.toml")
	agents := read(t, agentsPath)
	declared := fmt.Sprintf("[agents.claude]\nharness = \"fake\"\nfamily = \"anthropic\"\ncost = \"low\"\nsuited_to = [\"code\"]\nmax_risk = \"medium\"\nmax_parallel = 2\nlaunch = [%q, \"{prompt}\"]\n",
		filepath.Join(x.agentDir, "agent.sh"))
	if !strings.Contains(agents, declared) {
		t.Fatalf("the fixture's claude agent changed:\n%s", agents)
	}
	agents = strings.Replace(agents, declared, fmt.Sprintf("[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\ncost = \"low\"\nsuited_to = [\"code\"]\nmax_risk = \"medium\"\nmax_parallel = 2\nlaunch = [%q, \"-p\", \"{prompt}\", \"--permission-mode\", \"acceptEdits\"]\n", stub), 1)
	writeFile(t, agentsPath, agents)
	writeFile(t, filepath.Join(x.project, "workflows", "substrate.toml"), headlessSubstrate)
	commit(t, x.repo, "claude launched in acceptEdits, and a substrate workflow")
	x.c.expect(0, x.repo, "policy", "apply", "main")
	git(t, x.repo, "push", "-q", "origin", "main")

	file := writeTemp(t, "+++\ntitle = \"Correct the launcher\"\nworkflow = \"substrate\"\n+++\n## Description\nAs an owner, I want the launcher corrected, so that sessions run.\n\n## Acceptance criteria\n1. Given the launcher, when a session starts, then it runs commands.\n")
	id := x.c.confirm(x.repo, x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
	if st := snapshotOf(t, x.project).Items[id]; st.Station != "propose" {
		t.Fatalf("the substrate story is queued at %s, not propose", st.Station)
	}
	s, log := x.until(t, 6, func(s *factory.State) bool { return s.Items[id].Done })

	raw, err := os.ReadFile(filepath.Join(x.agentDir, "claude-argv-"+id+"-1"))
	if err != nil {
		t.Fatalf("the stub claude was not run: %v\n%s", err, log)
	}
	argv := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	if len(argv) != 4 || argv[0] != "-p" || !strings.Contains(argv[1], "Correct the launcher") || argv[2] != "--permission-mode" || argv[3] != "auto" {
		t.Fatalf("stub claude argv %q", argv)
	}
	it := s.Items[id]
	if it.Station != "done" || it.Git == nil || it.Git.Pushed == "" || len(eventsOf(s, factory.OpPresent, id)) != 1 {
		t.Fatalf("the session did not commit, push and present: %+v %+v\n%s", it, it.Git, log)
	}
	if files := git(t, x.repo, "ls-tree", "-r", "--name-only", "origin/story/"+id); !strings.Contains(files, ".satelle/proposal-"+id+".md") {
		t.Fatalf("the pushed branch lacks the proposal:\n%s", files)
	}

	launches := evidenceOf[modeLaunch](t, s, factory.OpLaunch, id)
	if len(launches) != 1 || launches[0].Mode == nil || launches[0].Mode.Flag != "--permission-mode" ||
		launches[0].Mode.Policy != "acceptEdits" || launches[0].Mode.Used != "auto" {
		t.Fatalf("AC2: session.launch %+v", launches)
	}
	line := "the driver replaced --permission-mode acceptEdits with auto"
	if show := x.c.expect(0, x.repo, "show", id); !strings.Contains(show, "mode:      session "+launches[0].Session+" (epoch 1): "+line) {
		t.Fatalf("AC2: satelle show does not say the driver replaced the mode:\n%s", show)
	}
	if session := read(t, filepath.Join(x.project, "runtime", "logs", launches[0].Session+".log")); !strings.Contains(session, "satelle: "+line) {
		t.Fatalf("AC2: the session log does not say the driver replaced the mode:\n%s", session)
	}
}
