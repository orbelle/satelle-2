package kernel

import (
	"strings"
	"testing"
)

func TestPromptPlanInlinesSmallPromptsOnly(t *testing.T) {
	small := strings.Repeat("x", 1000)
	big := strings.Repeat("x", 300<<10)
	limit := HostMaxArgBytes("linux").Bytes
	edge := strings.Repeat("x", limit)
	for _, tc := range []struct {
		name          string
		launch        []string
		prompt        string
		file, pointer bool
	}{
		{"small inline", []string{"agy", "-p", "{prompt}"}, small, false, false},
		{"at the limit inline", []string{"agy", "-p", "{prompt}"}, edge, false, false},
		{"embedded past the limit", []string{"agy", "--prompt={prompt}"}, edge, true, true},
		{"large", []string{"agy", "-p", "{prompt}"}, big, true, true},
		{"stdin", []string{"agy"}, big, false, false},
		{"file declared", []string{"tool", "--file", "{prompt_file}"}, small, true, false},
		{"file and large prompt", []string{"tool", "{prompt_file}", "{prompt}"}, big, true, true},
	} {
		file, pointer := PromptPlan(tc.launch, tc.prompt, limit)
		if file != tc.file || pointer != tc.pointer {
			t.Errorf("%s: file %v pointer %v, want %v %v", tc.name, file, pointer, tc.file, tc.pointer)
		}
	}
}

func TestPromptPointerNamesTheFileAndTheContract(t *testing.T) {
	p := PromptPointer("/run/x/satelle-prompt-1.md", 307200, "Print only APPROVED.")
	for _, want := range []string{"307200 bytes", "\n" + PromptFileLabel + "/run/x/satelle-prompt-1.md\n", "completely", "follow it exactly", "Print only APPROVED.\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("pointer lacks %q:\n%s", want, p)
		}
	}
	if len(p) > 1024 {
		t.Fatalf("pointer is %d bytes", len(p))
	}
}
