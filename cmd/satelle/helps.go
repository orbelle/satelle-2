package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

const (
	asksHelp   = "--help"
	forMessage = "--for NUMBER is for the orchestrator: the message that this is done for, which the ledger then names as the cause.\n"
)

var takeJSON = []string{"story ls", "story show", "process ls", "status", "log", "doctor"}

func jsonUsage(names []string) string {
	last := len(names) - 1
	if last == 0 {
		return names[0] + " takes --json.\n"
	}
	return strings.Join(names[:last], ", ") + " and " + names[last] + " take --json.\n"
}

func commandIn(words []string) string {
	for n := 1; n <= len(words); n++ {
		if known(words[:n]) {
			return strings.Join(words[:n], " ")
		}
	}
	return ""
}

func helpOf(out io.Writer, name string, args []string) error {
	words := []string{name}
	for _, arg := range args {
		if arg != asksHelp {
			words = append(words, arg)
		}
	}
	asked, group := commandIn(words), strings.Join(words, " ")+" "
	var text string
	var printed []string
	prints := false
	for _, line := range strings.SplitAfter(usage, "\n") {
		entry, indented := strings.CutPrefix(line, "  ")
		if !indented {
			prints = false
		} else if entry[0] != ' ' {
			prints = false
			heading, _, _ := strings.Cut(entry, "  ")
			for _, form := range strings.Split(heading, ", ") {
				command := commandIn(strings.Fields(form))
				if asked != "" && command == asked || asked == "" && strings.HasPrefix(command, group) {
					prints = true
					printed = append(printed, command)
				}
			}
		}
		if prints {
			text += line
		}
	}
	if text == "" {
		return errUsage
	}
	var more string
	if json := slices.DeleteFunc(slices.Clone(takeJSON), func(name string) bool { return !slices.Contains(printed, name) }); len(json) != 0 {
		more = jsonUsage(json)
	}
	if strings.Contains(text, "[--for NUMBER]") {
		more += forMessage
	}
	if more != "" {
		text += "\n" + more
	}
	_, err := fmt.Fprint(out, text)
	return err
}
