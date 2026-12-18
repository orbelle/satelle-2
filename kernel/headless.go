package kernel

import (
	"slices"
	"strings"
)

type HeadlessMode struct {
	Print     []string
	Flag      string
	Mode      string
	Keep      []string
	KeepFlags []string
}

type ModeChange struct {
	Flag   string `json:"flag"`
	Policy string `json:"policy"`
	Used   string `json:"used"`
}

func (m HeadlessMode) Enforce(argv []string) ([]string, *ModeChange) {
	if m.Flag == "" || len(argv) == 0 {
		return argv, nil
	}
	tail := argv[1:]
	if !slices.ContainsFunc(tail, func(a string) bool { return slices.Contains(m.Print, a) }) ||
		slices.ContainsFunc(tail, func(a string) bool { return slices.Contains(m.KeepFlags, a) }) {
		return argv, nil
	}
	named, at := "", []int{}
	for i := 1; i < len(argv); i++ {
		if argv[i] == m.Flag && i+1 < len(argv) {
			named = argv[i+1]
			at = append(at, i+1)
			i++
			continue
		}
		if v, ok := strings.CutPrefix(argv[i], m.Flag+"="); ok {
			named = v
			at = append(at, i)
		}
	}
	if len(at) > 0 && slices.Contains(m.Keep, named) {
		return argv, nil
	}
	out := slices.Clone(argv)
	for _, i := range at {
		if strings.HasPrefix(out[i], m.Flag+"=") {
			out[i] = m.Flag + "=" + m.Mode
			continue
		}
		out[i] = m.Mode
	}
	if len(at) == 0 {
		p := 1 + slices.IndexFunc(tail, func(a string) bool { return slices.Contains(m.Print, a) })
		out = slices.Insert(out, p+1, m.Flag, m.Mode)
	}
	return out, &ModeChange{Flag: m.Flag, Policy: named, Used: m.Mode}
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
