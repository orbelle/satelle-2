package hosttest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

var SaysPassed = map[string]string{
	"claude": `echo '{"type":"result","structured_output":{"verdict":"passed","reason":"ok"}}'`,
	"grok":   `echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"ok\"}"}'`,
	"agy":    `echo '{"event":"result","result":{"structured_output":{"verdict":"passed","reason":"ok"}}}'`,
}

func StandIns(t *testing.T, ends map[string]string) (told func(program string) []string) {
	t.Helper()
	bin := t.TempDir()
	for program := range factory.Adapters {
		end := ends[program]
		if end == "" {
			end = SaysPassed[program]
		}
		path := filepath.Join(bin, program)
		Write(t, path, "#!/bin/sh\n{ printf '%s\\n' \"$@\"; echo \"variable $CLAUDE_CODE_EFFORT_LEVEL\"; } > \"$0.told\"\ncat > /dev/null\n"+end+"\n")
		Must(t, os.Chmod(path, 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return func(program string) []string {
		return strings.Split(strings.TrimSpace(Read(t, bin, program+".told")), "\n")
	}
}

func AgentText(name, program, model, more string) string {
	return fmt.Sprintf("[agents.%s]\nprogram = %q\nmodel = %q\nfamily = %q\nlimit = \"50s\"\n%s\n", name, program, model, program, more)
}

func (w *Trial) Hires(more ...string) {
	w.T.Helper()
	text := strings.Join(more, "")
	for _, name := range []string{"planner", "coder", "writer", "reviewer"} {
		if !strings.Contains(text, "[agents."+name+"]") {
			text += AgentText(name, "claude", name+"-model", "")
		}
	}
	Write(w.T, filepath.Join(w.Root, factory.Folder, factory.AgentsFile), text)
	Git(w.T, w.Root, "commit", "--quiet", "--allow-empty", "-am", "Agents")
}

func (w *Trial) Asks(name string) engine.Report {
	w.T.Helper()
	a, err := w.Agent(w.T.Context(), "", name)
	Must(w.T, err)
	return w.AskAgent(w.T.Context(), a, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, nil)
}
