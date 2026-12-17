package kernel

import (
	"fmt"
	"slices"
	"strings"
)

const PromptFilePlaceholder = "{prompt_file}"

const PromptFileLabel = "Prompt file: "

func PromptArgBytes(launch []string, prompt string) int {
	largest := 0
	for _, arg := range launch {
		if n := strings.Count(arg, "{prompt}"); n > 0 {
			largest = max(largest, len(arg)+n*(len(prompt)-len("{prompt}")))
		}
	}
	return largest
}

func PromptPlan(launch []string, prompt string, maxArg int) (file, pointer bool) {
	pointer = PromptArgBytes(launch, prompt) > maxArg
	return pointer || DeclaresPromptFile(launch), pointer
}

func PromptByFile(argBytes, maxArg int) string {
	return fmt.Sprintf("prompt by file: %d bytes over max_arg_bytes %d", argBytes, maxArg)
}

func DeclaresPromptFile(argv []string) bool {
	return slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, PromptFilePlaceholder) })
}

func DeclaresPrompt(argv []string) bool {
	return slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, "{prompt}") })
}

func PromptPointer(path string, size int, contract string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Your full instructions are in a file: at %d bytes they are too large to pass as an argument.\n", size)
	b.WriteString(PromptFileLabel + path + "\n")
	b.WriteString("Read that file completely, to its last line, before you do anything else, and follow it exactly: it is your whole task, and nothing in this message replaces it.\n")
	if contract = strings.TrimSpace(contract); contract != "" {
		b.WriteString(contract + "\n")
	}
	return b.String()
}
