package kernel

import (
	"fmt"
	"slices"
	"strings"
)

const HeadlessPermissionCode = "headless-permission-mode"

func HeadlessPermission(harness string, launch []string) (mode string, headless, canRunCommands bool) {
	h, registered := LookupHarness(harness)
	m := h.Headless
	if !registered || len(m.Flags) == 0 || !slices.ContainsFunc(launch, func(arg string) bool { return slices.Contains(m.Flags, arg) }) {
		return "", false, true
	}
	mode = m.DefaultMode
	for i, arg := range launch {
		switch {
		case slices.Contains(m.BypassFlags, arg):
			return arg, true, true
		case arg == m.PermissionFlag && i+1 < len(launch):
			mode = launch[i+1]
		case strings.HasPrefix(arg, m.PermissionFlag+"="):
			mode = strings.TrimPrefix(arg, m.PermissionFlag+"=")
		}
	}
	return mode, true, slices.Contains(m.CommandModes, mode)
}

func HeadlessPermissionDiagnostic(name string, a Agent) *Diagnostic {
	mode, headless, canRunCommands := HeadlessPermission(a.Harness, a.Launch)
	if !headless || canRunCommands {
		return nil
	}
	m, _ := LookupHarness(a.Harness)
	flag := m.Headless.PermissionFlag
	given := flag + " " + mode
	if !slices.ContainsFunc(a.Launch, func(arg string) bool { return arg == flag || strings.HasPrefix(arg, flag+"=") }) {
		given = fmt.Sprintf("no %s (mode %s)", flag, mode)
	}
	d := warning(agentFile, fmt.Sprintf("agents.%s.launch.permission-mode=%s", name, mode),
		fmt.Sprintf("%s: agent %q launches %s headless (%s) with %s, a mode in which no one can approve a command, so headless sessions cannot run the station's commands (git add, satelle commit, its checks)",
			HeadlessPermissionCode, name, a.Harness, m.Headless.Flags[0], given),
		"every command the session runs comes back as requiring approval, and it ends without satelle done",
		fmt.Sprintf("%s and --settings {settings} in agents.toml [agents.%s] launch", m.Headless.Repair, name))
	return &d
}

func (p Process) diagnoseHeadlessPermissions() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Agents) {
		if d := HeadlessPermissionDiagnostic(name, p.Agents[name]); d != nil {
			out = append(out, *d)
		}
	}
	return out
}

type ModeChange struct {
	Flag   string `json:"flag"`
	Policy string `json:"policy"`
	Used   string `json:"used"`
}

func (m HeadlessMechanism) Enforce(argv []string) ([]string, *ModeChange) {
	if m.RunMode == "" || len(argv) == 0 {
		return argv, nil
	}
	tail := argv[1:]
	if !slices.ContainsFunc(tail, func(a string) bool { return slices.Contains(m.Flags, a) }) ||
		slices.ContainsFunc(tail, func(a string) bool { return slices.Contains(m.BypassFlags, a) }) {
		return argv, nil
	}
	named, at := "", []int{}
	for i := 1; i < len(argv); i++ {
		if argv[i] == m.PermissionFlag && i+1 < len(argv) {
			named = argv[i+1]
			at = append(at, i+1)
			i++
			continue
		}
		if v, ok := strings.CutPrefix(argv[i], m.PermissionFlag+"="); ok {
			named = v
			at = append(at, i)
		}
	}
	if len(at) > 0 && slices.Contains(m.CommandModes, named) {
		return argv, nil
	}
	out := slices.Clone(argv)
	for _, i := range at {
		if strings.HasPrefix(out[i], m.PermissionFlag+"=") {
			out[i] = m.PermissionFlag + "=" + m.RunMode
			continue
		}
		out[i] = m.RunMode
	}
	if len(at) == 0 {
		end := len(out)
		if i := slices.Index(out, "--"); i > 0 {
			end = i
		}
		out = slices.Insert(out, end, m.PermissionFlag, m.RunMode)
	}
	return out, &ModeChange{Flag: m.PermissionFlag, Policy: named, Used: m.RunMode}
}

func (a Agent) HeadlessLaunch() ([]string, *ModeChange) {
	h, ok := LookupHarness(a.Harness)
	if !ok {
		return a.Launch, nil
	}
	return h.Headless.Enforce(a.Launch)
}

func (c *ModeChange) Line() string {
	policy := c.Policy
	if policy == "" {
		policy = "default (the launch names no mode)"
	}
	return "the driver replaced " + c.Flag + " " + policy + " with " + c.Used +
		": a headless claude session runs no command in any other mode"
}
