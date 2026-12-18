package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var LandPlaceholders = []string{"{sha}", "{main}", "{remote}", "{base}", "{item}", "{branch}", "{scripts}"}

var landPlaceholder = regexp.MustCompile(`\{[a-zA-Z_][a-zA-Z0-9_-]*\}`)

func UnknownLandPlaceholders(command string) []string {
	var out []string
	for _, at := range landPlaceholder.FindAllStringIndex(command, -1) {
		ph := command[at[0]:at[1]]
		if at[0] > 0 && command[at[0]-1] == '$' || slices.Contains(LandPlaceholders, ph) || slices.Contains(out, ph) {
			continue
		}
		out = append(out, ph)
	}
	return out
}

func (p Process) landCommands() map[string][]string {
	used := map[string][]string{}
	for _, wf := range names(p.Workflows) {
		flow := p.Workflows[wf]
		for _, name := range stationNames(flow.Stations) {
			st := flow.Stations[name]
			next, hasNext := flow.Stations[st.Next]
			landing := st.Action == "land" || st.Action == "run" || hasNext && next.Action == "apply"
			if !landing || st.Command == "" {
				continue
			}
			runners := p.Runners(flow)
			if len(runners) == 0 {
				runners = names(p.Members)
			}
			for _, m := range runners {
				if !slices.Contains(used[m], st.Command) {
					used[m] = append(used[m], st.Command)
				}
			}
		}
	}
	return used
}

func (p Process) diagnoseLandPlaceholders() Diagnostics {
	var out Diagnostics
	used := p.landCommands()
	for _, m := range names(used) {
		commands := slices.Clone(used[m])
		slices.Sort(commands)
		for _, cmd := range commands {
			for _, ph := range UnknownLandPlaceholders(p.Members[m].Commands[cmd]) {
				out = append(out, diagnostic(repoFile, fmt.Sprintf("members.%s.commands.%s", m, cmd),
					fmt.Sprintf("land command %q of member %s names placeholder %s, which neither satelle land nor the release train expands (they expand %s)", cmd, m, ph, strings.Join(LandPlaceholders, ", ")),
					"the command runs with the literal placeholder text in place of a value",
					"use only "+strings.Join(LandPlaceholders, ", ")+" or a literal value"))
			}
		}
	}
	return out
}
