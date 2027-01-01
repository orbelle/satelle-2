package factory_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestEachProgramSaysWhichCommandOfItsStepItMissed(t *testing.T) {
	w := hosttest.NewTrial(t)
	const wrong = "/wrong/test ./host"
	for _, c := range []struct{ verdict, want string }{{"cannot", wrong}, {"passed", ""}} {
		t.Run(c.verdict, func(t *testing.T) {
			output := `{"verdict":"` + c.verdict + `","reason":"I looked","lacks":"a pen","missed":" ` + wrong + ` "}`
			quoted, err := json.Marshal(output)
			hosttest.Must(t, err)
			hosttest.StandIns(t, map[string]string{
				"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
				"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
				"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
			})
			for program := range factory.Adapters {
				for _, offered := range []bool{true, false} {
					s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: factory.Question, Misses: offered}
					if r := w.Answers(program, s); string(r.Verdict) != c.verdict || r.Missed != c.want || r.Lacks != "" {
						t.Errorf("%s: %+v", program, r)
					}
					told := strings.Join(factory.Adapters[program].Args(s), " ")
					if program == "grok" {
						told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
					}
					if strings.Contains(told, `"missed"`) != offered || strings.Contains(told, factory.MissedOf) != offered {
						t.Errorf("%s: offered %t, it is told %s", program, offered, told)
					}
				}
			}
		})
	}
	for _, s := range []factory.AgentSession{{Misses: true}, {Misses: true, Lacks: true, Actions: true, Raises: &engine.Raises{}, Criteria: []string{"AC1"}}} {
		var schema struct {
			Properties map[string]any
			Required   []string
		}
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &schema))
		if schema.Properties["missed"] == nil || !slices.Contains(schema.Required, "missed") {
			t.Errorf("%+v", schema)
		}
	}
}

func TestARefusedCallCountsAsMissedOnlyWhenACommandOfTheStepWasMeant(t *testing.T) {
	w := hosttest.NewTrial(t)
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	commands := []string{filepath.Join(scripts, "test"), filepath.Join(scripts, "no-comments"), filepath.Join(scripts, "vet")}
	for _, c := range []struct {
		name, tool, call, output string
		missed                   bool
	}{
		{"a wrong folder", "Bash", "/wrong/test ./host", "", true},
		{"a misspelt name", "Bash", scripts + "/no-coments", "", true},
		{"a wrong path after another program", "Bash", "cd x && /wrong/vet", "", true},
		{"a wrong path in quotes", "Bash", "'/wrong/vet'", "", true},
		{"the right path", "Bash", commands[0] + " ./host", "", false},
		{"another program", "Bash", "curl example.com", "", false},
		{"a program that is not there", "Bash", "jq . x", "", false},
		{"a word of the shell", "Bash", "set -e", "", false},
		{"a name in the text that is looked for", "Bash", `grep "a|vet" x`, "", false},
		{"a file that may not be read", "Read", "/wrong/test", "", false},
		{"the agent says that it missed none", "Bash", "/wrong/test", `{"verdict":"cannot","reason":"no disk","missed":""}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			use, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
				map[string]any{"type": "tool_use", "id": "t1", "name": c.tool, "input": map[string]string{"command": c.call}}}}})
			hosttest.Must(t, err)
			end := `{"type":"result","result":"no more to say"}`
			if c.output != "" {
				end = `{"type":"result","structured_output":` + c.output + `}`
			}
			hosttest.StandIns(t, map[string]string{"claude": "cat <<'END'\n" + string(use) + "\n" +
				`{"type":"system","subtype":"permission_denied","tool_name":"` + c.tool + `","tool_use_id":"t1"}` + "\n" + end + "\nEND"})
			want := ""
			if c.missed {
				want = c.tool + " " + c.call
			}
			r := w.Answers("claude", factory.AgentSession{ID: factory.NewUUID(), Dir: dir, Prompt: factory.Question, Commands: commands, Misses: true})
			if r.Verdict != engine.Cannot || r.Missed != want || !strings.Contains(r.Reason, c.tool+" "+c.call) {
				t.Errorf("%+v", r)
			}
		})
	}
}
