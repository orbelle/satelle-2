package factory

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	runsProgram = []string{"Bash", "run_terminal_cmd", "run_terminal_command", "run_command", "command", "unsandboxed"}
	quotedText  = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	inQuotes    = strings.NewReplacer(`"`, "", "'", "", ";", "_", "&", "_", "|", "_", "\n", "_", "\r", "_", " ", "_", "\t", "_")
)

func missedCall(call string, commands []string, dir string) string {
	tool, line, _ := strings.Cut(call, " ")
	if !slices.Contains(runsProgram, tool) {
		return ""
	}
	line = quotedText.ReplaceAllStringFunc(line, inQuotes.Replace)
	for _, part := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(";&|\r\n", r) }) {
		if words := strings.Fields(part); len(words) != 0 && meant(words[0], commands, dir) {
			return call
		}
	}
	return ""
}

func meant(program string, commands []string, dir string) bool {
	if slices.Contains(commands, program) {
		return false
	}
	name := filepath.Base(program)
	near := false
	for _, command := range commands {
		of := filepath.Base(command)
		if name == of {
			return true
		}
		near = near || 2*apart(name, of) < max(len(name), len(of))
	}
	if !near {
		return false
	}
	known := exec.Command("/bin/sh", "-c", `command -v -- "$1"`, "sh", program)
	known.Dir = dir
	return known.Run() != nil
}

func apart(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		before := row[0]
		row[0]++
		for j := range len(b) {
			changed := before
			if a[i] != b[j] {
				changed++
			}
			before = row[j+1]
			row[j+1] = min(changed, before+1, row[j]+1)
		}
	}
	return row[len(b)]
}
