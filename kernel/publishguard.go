package kernel

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

const PublishGuardRule = "publish-workflow"

type PublishGuard struct {
	Command  string
	Workflow string
	Station  string
}

func (g PublishGuard) Reason() string {
	return fmt.Sprintf("%s is the work of station %s of workflow %s: publishing is a workflow, never a chain of agent commands", g.Command, g.Station, g.Workflow)
}

func (g PublishGuard) Instead() string {
	return fmt.Sprintf("raise or move an item on workflow %s; the primary dispatches, waits and records each run as a gate result, and each worker updates itself between sweeps", g.Workflow)
}

var (
	shellSeparator = regexp.MustCompile(`&&|\|\||[;&|\n()]`)
	shellAssign    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	ghValueFlags   = map[string]bool{"-R": true, "--repo": true, "-r": true, "--ref": true, "-f": true, "--raw-field": true, "-F": true, "--field": true}
	cliValueFlags  = map[string]bool{"-dir": true, "--dir": true, "-root": true, "--root": true, "-actor": true, "--actor": true,
		"-server": true, "--server": true, "-hub": true, "--hub": true, "-token-file": true, "--token-file": true}
)

func workflowKey(name string) string {
	name = strings.ToLower(strings.Trim(name, `"'`))
	name = path.Base(name)
	for _, ext := range []string{".yml", ".yaml"} {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}

func (p Process) publishStations() (dispatch map[string]PublishGuard, update *PublishGuard) {
	dispatch = map[string]PublishGuard{}
	for _, wf := range names(p.Workflows) {
		flow := p.Workflows[wf]
		for _, name := range stationNames(flow.Stations) {
			st := flow.Stations[name]
			switch {
			case st.Action == "run" && st.Actions != "":
				key := workflowKey(st.Actions)
				if _, seen := dispatch[key]; !seen {
					dispatch[key] = PublishGuard{Command: "gh workflow run " + st.Actions, Workflow: wf, Station: name}
				}
			case st.Action == "update" && update == nil:
				update = &PublishGuard{Command: "satelle update", Workflow: wf, Station: name}
			}
		}
	}
	return dispatch, update
}

func (p Process) UpdateGuard() (PublishGuard, bool) {
	_, update := p.publishStations()
	if update == nil {
		return PublishGuard{}, false
	}
	return *update, true
}

func operands(args []string, valued map[string]bool) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := strings.Trim(args[i], `"'`)
		switch {
		case strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && valued[a]:
			i++
		case strings.HasPrefix(a, "-"):
		default:
			out = append(out, a)
		}
	}
	return out
}

func satelleProgram(word string) bool {
	word = strings.Trim(word, `"'`)
	base := path.Base(word)
	return base == "satelle" || base == "satelle-2" || strings.Contains(word, "SATELLE_BIN")
}

func (p Process) GuardedPublish(command string) (PublishGuard, bool) {
	dispatch, update := p.publishStations()
	if len(dispatch) == 0 && update == nil {
		return PublishGuard{}, false
	}
	for _, segment := range shellSeparator.Split(command, -1) {
		words := strings.Fields(segment)
		for len(words) > 0 && (shellAssign.MatchString(words[0]) || words[0] == "env" || words[0] == "exec" || words[0] == "command") {
			words = words[1:]
		}
		if len(words) < 2 {
			continue
		}
		switch {
		case path.Base(strings.Trim(words[0], `"'`)) == "gh":
			ops := operands(words[1:], ghValueFlags)
			if len(ops) >= 3 && ops[0] == "workflow" && ops[1] == "run" {
				if g, ok := dispatch[workflowKey(ops[2])]; ok {
					return g, true
				}
			}
		case satelleProgram(words[0]) && update != nil:
			ops := operands(words[1:], cliValueFlags)
			if len(ops) > 0 && ops[0] == "update" && !readOnlyUpdate(words[1:]) {
				return *update, true
			}
		}
	}
	return PublishGuard{}, false
}

func readOnlyUpdate(args []string) bool {
	for _, a := range args {
		if a == "--check" || a == "-check" {
			return true
		}
	}
	return false
}
