package hook

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2CommandProgramsSeesThroughShellWrappersEnvAndPaths(t *testing.T) {
	for command, want := range map[string][]string{
		"fly status":                                     {"fly"},
		"/home/u/.fly/bin/flyctl deploy":                 {"flyctl"},
		"FLY_API_TOKEN=x fly deploy":                     {"fly"},
		"env FLY_APP=a -u HOME fly logs":                 {"env", "fly"},
		"env -S 'fly status'":                            {"env", "fly"},
		`bash -c "cd infra && fly deploy"`:               {"bash", "cd", "fly"},
		"sh -lc 'flyctl apps list | head'":               {"sh", "flyctl", "head"},
		"echo $(fly version) `flyctl auth whoami`":       {"echo", "fly", "flyctl"},
		`echo "$(fly version)"`:                          {"echo", "fly"},
		"sudo -u bob fly status 2>&1 > out.txt":          {"sudo", "fly"},
		"timeout -s KILL 30 nice -n 5 fly status":        {"timeout", "nice", "fly"},
		"git status; ls && (cd x; \\fly status) || true": {"git", "ls", "cd", "fly", "true"},
		"eval 'fly status'":                              {"eval", "fly"},
		"find . -exec fly status \\;":                    {"find", "fly"},
		"xargs -n 1 fly deploy < apps":                   {"xargs", "fly"},
		"echo fly; grep fly README.md # fly status":      {"echo", "grep"},
		"command -v fly":                                 {"command"},
		"if true; then fly status; fi":                   {"true", "fly"},
		`echo $(echo "a)b"; fly status)`:                 {"echo", "fly"},
		"sudo --user root fly status":                    {"sudo", "fly"},
		"sudo -nu bob --chdir /tmp fly status":           {"sudo", "fly"},
		"bash -c -o pipefail 'fly status'":               {"bash", "fly"},
		"bash -eo pipefail -c 'fly status'":              {"bash", "fly"},
		"watch -d fly status":                            {"watch", "fly"},
		"watch -n 5 -x fly status":                       {"watch", "fly"},
		"env -iS 'fly status'":                           {"env", "fly"},
		"env -i --split-string='fly status'":             {"env", "fly"},
		"$'fly' status":                                  {"fly"},
		"bash -c $'fly status'":                          {"bash", "fly"},
		`$'\x66ly' status`:                               {"fly"},
		"bash <<< 'fly status'":                          {"bash", "fly"},
		"bash <<'EOF'\nfly deploy\nEOF":                  {"bash", "fly"},
		"sudo sh -s <<EOF\nfly deploy\nEOF":              {"sudo", "sh", "fly"},
		"echo 'fly status' | sh":                         {"echo", "sh", "fly"},
		"cat <<EOF | bash\nfly status\nEOF":              {"cat", "bash", "fly"},
		"flock /tmp/l -c 'fly deploy'":                   {"flock", "fly"},
		"fish -c 'fly status'":                           {"fish", "fly"},
		"echo -n 'fly status' | sh":                      {"echo", "sh", "fly"},
		"echo -e 'fly status' | sh":                      {"echo", "sh", "fly"},
		"echo -ne 'cd x\\nfly status' | sh":              {"echo", "sh", "cd", "fly"},
		`printf '%s\n' 'fly status' | sh`:                {"printf", "sh", "fly"},
		"printf 'fly status\\n' | bash":                  {"printf", "bash", "fly"},
		`printf -- '%s %s\n' fly status | sh`:            {"printf", "sh", "fly"},
		"sudo -s 'fly status'":                           {"sudo", "fly"},
		"sudo -i fly status":                             {"sudo", "fly"},
		"sudo --shell -u bob fly status":                 {"sudo", "fly"},
		"sudo -s <<EOF\nfly deploy\nEOF":                 {"sudo", "fly"},
		"env -S 'VAR=1 -u FOO fly status'":               {"env", "fly"},
		"env -S '-i fly status'":                         {"env", "fly"},
		"env -S '-u FOO fly status'":                     {"env", "fly"},
		"env -S '--unset=FOO fly status'":                {"env", "fly"},
		"env -S 'fly' status":                            {"env", "fly"},
		"eval -- 'fly status'":                           {"eval", "fly"},
		"env -a foo fly status":                          {"env", "fly"},
		"env --argv0 foo fly status":                     {"env", "fly"},
		"su -c 'fly status' bob":                         {"su", "fly"},
		"su - bob -c 'fly status'":                       {"su", "fly"},
		"runuser -u bob -- fly status":                   {"runuser", "fly"},
		"script -qc 'fly status' /dev/null":              {"script", "fly"},
		"chroot /srv fly status":                         {"chroot", "fly"},
		"taskset -c 0 fly status":                        {"taskset", "fly"},
		"chrt -f 10 fly status":                          {"chrt", "fly"},
		"unshare -n fly status":                          {"unshare", "fly"},
		"nsenter -t 1 -m fly status":                     {"nsenter", "fly"},
		`$'\1' fly`:                                      {"\x01"},
		`$'fly\x' status`:                                {"x"},
	} {
		got := CommandPrograms(command)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", command, got, want)
		}
	}
}

func TestAC3CommandProgramsLeavesDataThatRunsNothing(t *testing.T) {
	for command, want := range map[string][]string{
		"cat <<'EOF' > notes.md\nfly status\nflyctl deploy\nEOF":            {"cat"},
		"cat <<EOF\nrun fly deploy, then $(date)\nEOF":                      {"cat", "date"},
		"git commit -m \"$(cat <<'EOF'\nfly deploy runs in infra\nEOF\n)\"": {"git", "cat"},
		"grep -n 'fly status' <<< \"$text\"":                                {"grep"},
		"bash scripts/check.sh fly":                                         {"bash"},
		"echo 'fly status' | grep fly":                                      {"echo", "grep"},
		"echo \"a)b\" # fly status":                                         {"echo"},
	} {
		got := CommandPrograms(command)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", command, got, want)
		}
	}
}

func (r *repo) applyPrograms(claude string) {
	r.t.Helper()
	body := `name = "demo"
mode = "observe"
[members.self]
origin = ""
default_workflow = "delivery"
[members.self.commands]
test = "go test ./..."
[members.infra]
origin = "git@example.com:me/infra.git"
default_workflow = "delivery"
programs = ["fly", "flyctl"]
[members.infra.commands]
test = "sh scripts/check.sh"
`
	if claude != "" {
		body += "[hooks.claude]\nmode = \"" + claude + "\"\n"
	}
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), body)
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "--allow-empty", "-m", "programs "+claude)
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func bash(command string) map[string]any {
	return map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}}
}

func evidenceOf(t *testing.T, e factory.Event) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(e.Evidence), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

var flyCommands = []string{
	"fly status",
	"/usr/local/bin/fly deploy",
	"env FLY_APP=satelle flyctl logs",
	`bash -c "cd deploy && fly secrets list"`,
}

func TestAC2AnotherMembersSessionIsRefusedADeclaredProgramInEnforceAndRecordedInObserve(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.applyPrograms("")
	w := r.leaseOf("self")
	r.applyPrograms("enforce")
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	for _, command := range flyCommands {
		reason := deny(t, r.runIn(w.Worktree, "PreToolUse", "s1", bash(command)))
		for _, want := range []string{"rule member-program", "declared by member infra", "this session works for member self", "Instead: raise a story of member infra on its workflow delivery"} {
			if !strings.Contains(reason, want) {
				t.Errorf("%s: refusal lacks %q: %s", command, want, reason)
			}
		}
	}
	if out := r.runIn(w.Worktree, "PreToolUse", "s1", bash("go test ./... && git status")); len(out) != 0 {
		t.Fatalf("an undeclared program was judged: %s", out)
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != len(flyCommands) {
		t.Fatalf("want %d refused events, got %+v", len(flyCommands), ev)
	}
	got := evidenceOf(t, ev[2])
	for k, want := range map[string]any{"rule": "member-program", "program": "flyctl", "owner": "infra", "member": "self", "route": "delivery", "mode": "enforce", "tool": "Bash"} {
		if got[k] != want {
			t.Errorf("refused %s = %v, want %v", k, got[k], want)
		}
	}
	if ev[2].Subject != w.Item || strings.Contains(ev[2].Evidence, "FLY_APP") {
		t.Errorf("refused names the story and never the command text: %+v", ev[2])
	}

	o := newRepo(t)
	o.apply()
	o.applyPrograms("")
	ow := o.leaseOf("self")
	o.runIn(ow.Worktree, "SessionStart", "s1", nil)
	for _, command := range flyCommands {
		if out := o.runIn(ow.Worktree, "PreToolUse", "s1", bash(command)); len(out) != 0 {
			t.Fatalf("observe printed %s", out)
		}
	}
	would := o.events(factory.OpWouldRefuse)
	if len(would) != len(flyCommands) || len(o.events(factory.OpRefused)) != 0 {
		t.Fatalf("observe: would_refuse %+v", would)
	}
	for i, e := range would {
		got := evidenceOf(t, e)
		if program, _ := got["program"].(string); !strings.Contains(flyCommands[i], program) || !strings.HasPrefix(program, "fly") {
			t.Errorf("%s: program %v", flyCommands[i], got["program"])
		}
		if got["owner"] != "infra" || got["mode"] != "observe" || got["rule"] != "member-program" {
			t.Errorf("%s: would_refuse %s", flyCommands[i], e.Evidence)
		}
	}
}

func TestAC3TheOwningMembersSessionRunsItsDeclaredProgram(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.applyPrograms("")
	w := r.leaseOf("infra")
	r.applyPrograms("enforce")
	r.runIn(w.Worktree, "SessionStart", "s1", nil)
	if b := r.state().BoundStory("s1"); b == nil || b.Member != "infra" {
		t.Fatalf("not bound to the infra story: %+v", b)
	}
	for _, command := range flyCommands {
		if out := r.runIn(w.Worktree, "PreToolUse", "s1", bash(command)); len(out) != 0 {
			t.Fatalf("%s: the owning member's session was refused: %s", command, out)
		}
	}
	if n := len(r.events(factory.OpRefused)) + len(r.events(factory.OpWouldRefuse)); n != 0 {
		t.Fatalf("the owning member's session was recorded %d times", n)
	}
}

func TestAC4TheOrchestratorIsRefusedADeclaredProgramAndToldTheOwningMembersWorkflow(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.applyPrograms("enforce")
	r.env.Orchestrator = OrchestratorSession{Harness: "claude", Revision: r.rev}
	r.run("SessionStart", "orch", nil)
	reason := deny(t, r.run("PreToolUse", "orch", bash("fly status --app satelle")))
	for _, want := range []string{"rule member-program", "fly", "declared by member infra", "the orchestrator performs no station's work",
		"Instead: route the work through member infra's workflow: raise a story of member infra on its workflow delivery"} {
		if !strings.Contains(reason, want) {
			t.Errorf("orchestrator refusal lacks %q: %s", want, reason)
		}
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 1 {
		t.Fatalf("refused: %+v", ev)
	}
	if got := evidenceOf(t, ev[0]); got["orchestrator"] != true || got["route"] != "delivery" || got["owner"] != "infra" {
		t.Fatalf("orchestrator evidence: %s", ev[0].Evidence)
	}
}
