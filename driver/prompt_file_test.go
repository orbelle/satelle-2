package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestPerformerPromptInlineOrPointer(t *testing.T) {
	const ctx = "/srv/factory/.satelle/runtime/context/sto_1-1.md"
	agent := kernel.Agent{Launch: []string{"agy", "-p", "{prompt}", "--file", "{prompt_file}"}}
	small := "Station code. Work the story.\n"
	var v Vars
	v.promptVars(agent.Launch, small, ctx)
	plan := Resolve(kernel.Launcher{Name: kernel.Headless}, agent, v, nil)
	if got := plan.Start; len(got) != 5 || got[2] != small || got[4] != ctx {
		t.Fatalf("small prompt not inline byte for byte: %q", got)
	}
	big := strings.Repeat("context line\n", (300<<10)/13+1)
	v = Vars{}
	v.promptVars(agent.Launch, big, ctx)
	plan = Resolve(kernel.Launcher{Name: kernel.Headless}, agent, v, nil)
	arg := plan.Start[2]
	if len(arg) > 2048 || !strings.Contains(arg, kernel.PromptFileLabel+ctx+"\n") || !strings.Contains(arg, "satelle done") || plan.Start[4] != ctx {
		t.Fatalf("large prompt not replaced by a pointer to the context file: %q", arg)
	}
}
