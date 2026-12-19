package kernel

import (
	"fmt"
	"strings"
)

func (p Process) diagnoseRecoveryCount() Diagnostics {
	var recovery []string
	for _, name := range names(p.Workflows) {
		if p.Workflows[name].Recovery {
			recovery = append(recovery, name)
		}
	}
	if len(recovery) < 2 {
		return nil
	}
	return Diagnostics{diagnostic(".satelle/workflows/"+recovery[1]+".toml", "recovery",
		fmt.Sprintf("%d workflows declare recovery = true (%s); a factory declares at most one", len(recovery), strings.Join(recovery, ", ")),
		"satelle serve --recovery cannot choose the workflow a stopped factory recovers by", "keep recovery = true on one workflow")}
}

func (p Process) diagnoseRecovery(file string, f Flow) Diagnostics {
	if !f.Recovery {
		return nil
	}
	var out Diagnostics
	start, ok := f.Stations[f.Start]
	if ok && (!start.Worktree || start.Task == "" && start.Agent == "") {
		out = append(out, diagnostic(file, stationLocation(f.Start), "a recovery workflow starts at an agent station with a worktree",
			"the recovery story has no session to build its change", "set worktree = true and a task or agent on the start station"))
	}
	for _, name := range stationNames(f.Stations) {
		st := f.Stations[name]
		loc := stationLocation(name)
		if st.Terminal {
			continue
		}
		if st.Wait != "" || st.Action != "" || st.Command != "" {
			out = append(out, diagnostic(file, loc, "a recovery station waits, acts or runs a post-land command",
				"a recovery runs without the hub and lands only by the owner's merge", "remove wait, action and command from the recovery workflow"))
		}
		if name != f.Start && (st.Task != "" || st.Agent != "") {
			out = append(out, diagnostic(file, loc, "a recovery workflow has one agent station, its start",
				"a recovery runs one session to build its change", "keep task and agent on the start station only"))
		}
		for _, g := range st.Gates {
			if k := p.Gates[g].Kind; k != "check" && k != "judge" && k != "" {
				out = append(out, diagnostic(file, loc, fmt.Sprintf("gate %s of kind %s cannot run in a recovery", g, k),
					"a recovery runs checks and reviews only; the owner's merge is its approval", "use check and judge gates in the recovery workflow"))
			}
		}
	}
	reviewed := false
	for st := range normalPath(f, f.Start) {
		for _, g := range st.Gates {
			reviewed = reviewed || p.Gates[g].Kind == "judge"
		}
		if st.Terminal && !reviewed {
			return append(out, diagnostic(file, "flow", "a recovery workflow's route has no judge gate",
				"a recovery is recorded only once a reviewer of another family passed it", "add a judge gate to a station before the terminal one"))
		}
		if st.Terminal {
			return out
		}
	}
	return append(out, diagnostic(file, "flow", "a recovery workflow's next routes end at a terminal station",
		"a recovery never reaches its pull request", "route each station by next to a terminal station"))
}
