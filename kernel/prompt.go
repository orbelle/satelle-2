package kernel

import (
	"fmt"
	"slices"
	"strings"
)

// MaxInlinePrompt is the largest expanded launch argument that carries a
// prompt inline. Linux limits one argument to 128 KiB (MAX_ARG_STRLEN); a
// launch whose {prompt} argument would be larger gets the full prompt in a
// file and a short pointer prompt in its place, so a large diff never
// fails the exec with "argument list too long".
const MaxInlinePrompt = 96 << 10

// PromptFilePlaceholder always expands to the absolute path of a file
// holding the full prompt (mode 0600), for harnesses that take a file.
const PromptFilePlaceholder = "{prompt_file}"

// PromptFileLabel starts the pointer prompt's line that names the file.
const PromptFileLabel = "Prompt file: "

// PromptPlan says how a launch argv receives prompt: whether a prompt file
// is needed (the argv names {prompt_file}, or its {prompt} argument would
// exceed MaxInlinePrompt) and whether {prompt} is replaced by a pointer.
func PromptPlan(launch []string, prompt string) (file, pointer bool) {
	for _, arg := range launch {
		if strings.Contains(arg, "{prompt}") &&
			len(arg)+strings.Count(arg, "{prompt}")*(len(prompt)-len("{prompt}")) > MaxInlinePrompt {
			pointer = true
		}
	}
	return pointer || DeclaresPromptFile(launch), pointer
}

// DeclaresPromptFile reports whether argv names {prompt_file}.
func DeclaresPromptFile(argv []string) bool {
	return slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, PromptFilePlaceholder) })
}

// PromptPointer is the short prompt given in place of one too large to
// pass as an argument: read the file completely and follow it exactly,
// then the output contract the full prompt defines, restated.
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
