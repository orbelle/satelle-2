package integration

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type hooks struct {
	Hooks struct {
		PreToolUse []struct{ Hooks []struct{ Command string } }
	}
}

func (m *machine) hookOfASession() (refuses func(command string) bool) {
	t := m.w.t
	t.Helper()
	m.ok("claude", "install", "owns")
	var installed hooks
	if err := json.Unmarshal([]byte(readIf(t, filepath.Join(m.factory, ".claude", "settings.json"))), &installed); err != nil || len(installed.Hooks.PreToolUse) != 1 || len(installed.Hooks.PreToolUse[0].Hooks) != 1 {
		t.Fatalf("the hook is not installed: %v %+v", err, installed)
	}
	return func(command string) bool {
		t.Helper()
		call, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": command}})
		if err != nil {
			t.Fatal(err)
		}
		cmd := fixtureCommand(t, "sh", "-c", installed.Hooks.PreToolUse[0].Hooks[0].Command)
		cmd.Dir, cmd.Env, cmd.Stdin = m.factory, append(slices.Clone(m.env), "CLAUDECODE=1", "CLAUDE_PROJECT_DIR="+m.factory), strings.NewReader(string(call))
		said, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the hook ends with %v\n%s", err, said)
		}
		return strings.Contains(string(said), `"deny"`)
	}
}

func TestAPersonOpensAnExceptionWhileTheServerIsAwayAndItsRequestGoesOnAfterwards(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	prime := w.machine("prime", w.newer)
	prime.makeFactory("trial", map[string]string{
		"workflows/heard.toml": "name = \"heard\"\nstart = \"first\"\n[steps.first]\ncommand = \"look\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": rules + "[requests]\nworkflow = \"heard\"\n",
		"owns.toml":            "longest_exception = \"4h\"\n[[owns]]\nrepositories = [\"trial\"]\ncommands = [\"press\"]\n",
	})
	prime.works()
	w.await("the first machine is prime", func() bool { return prime.status().prime() })
	other := w.machine("other", w.newer)
	other.clones("trial")
	other.works()
	w.await("the second machine stands by with the same ledger", func() bool {
		s := other.status()
		return s.Serving && len(s.Joined.Hosts) == 2 && !s.prime() && len(other.log()) == len(prime.log())
	})
	refuses := other.hookOfASession()
	const owned = "press print --token made-up-4711"
	if !refuses(owned) {
		t.Fatal("without an exception the command runs")
	}

	for _, s := range slices.Backward(w.services) {
		s.kill()
	}
	said := other.ok("exception", "begin", "trial", "--for", "1h", "the press is down")
	id, request := regexp.MustCompile(`exc_\w+`).FindString(said), regexp.MustCompile(`sto_\w+`).FindString(said)
	if refuses(owned) {
		t.Error("the command is refused under the exception")
	}
	if shown := other.ok("status"); !strings.Contains(shown, "exception "+id+" is open for repository trial") || !strings.Contains(shown, "the press is down") {
		t.Errorf("status does not show the exception:\n%s", shown)
	}
	other.ok("exception", "end", "new plates")
	if !refuses(owned) {
		t.Error("the command runs after the end")
	}
	for _, s := range w.services {
		s.start()
	}
	w.await("the request is raised, and its work ends", func() bool { return request != "" && prime.ended(request) })
	if text := prime.ok("story", "show", request); !strings.Contains(text, "Ran under it: press\n") || !strings.Contains(text, "new plates") {
		t.Errorf("the request does not say what ran and what was changed:\n%s", text)
	}
	log := prime.log()
	for _, did := range []string{"created", "exception.begun", "exception.ran", "exception.ended"} {
		if n := log.times(request, did, "first"); n != 1 {
			t.Errorf("the log holds %d entries %s of the request", n, did)
		}
	}
	if strings.Contains(prime.ok("log", "--json"), "made-up-4711") {
		t.Error("the log holds an argument of the command")
	}
	w.endedOnce(log, request)
}
