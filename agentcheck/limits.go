package agentcheck

import (
	"fmt"
	"io"
	"runtime"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

type StartSample struct {
	Item, Station string
	Start         kernel.Start
}

const tightHeadroom = 10

func argCell(a kernel.Agent, goos string) string {
	return "max_arg_bytes " + a.ArgLimitOn(goos).String()
}

func promptCell(a kernel.Agent) string {
	if l, ok := a.PromptLimit(); ok {
		return "max_prompt_bytes " + l.String()
	}
	if b, ok := kernel.Builtin(a.Harness); ok {
		return fmt.Sprintf("max_prompt_bytes none declared, so no limit (%s %s %d is %s: %s)", b.Subject, b.Limit, b.Bytes, kernel.OriginBuiltin, b.Source)
	}
	return fmt.Sprintf("max_prompt_bytes none declared, so no limit (%s's own limit: unverified)", orNone(a.Harness))
}

func headroom(total int, l kernel.Limit, key string) (string, bool) {
	left := l.Bytes - total
	pct := 0
	if l.Bytes > 0 {
		pct = left * 100 / l.Bytes
	}
	return fmt.Sprintf("%d bytes (%d%%) to %s %d", left, pct, key, l.Bytes), left >= 0 && pct < tightHeadroom
}

func (r *Report) limits(a kernel.Agent, goos string, sample *StartSample) {
	r.Limits = append(r.Limits, argCell(a, goos)+"; "+promptCell(a))
	if sample == nil {
		r.Limits = append(r.Limits, "largest start: none (no open item is at a station this agent performs)")
		return
	}
	st := sample.Start
	line := fmt.Sprintf("largest start: %s at %s, %d bytes (%s)", sample.Item, sample.Station, st.Total, kernel.DescribeParts(st.Parts))
	arg := a.ArgLimitOn(goos)
	text, tight := headroom(st.Total, arg, kernel.KeyMaxArgBytes)
	heads := []string{text}
	if tight {
		r.Warnings = append(r.Warnings, fmt.Sprintf("headroom under %d%% to %s for %s: %s", tightHeadroom, kernel.KeyMaxArgBytes, sample.Item, text))
	}
	if st.Total > arg.Bytes {
		r.Notes = append(r.Notes, fmt.Sprintf("the start of %s goes by the prompt file: %s", sample.Item, kernel.PromptByFile(st.Total, arg.Bytes)))
	}
	if l, ok := a.PromptLimit(); ok {
		text, tight := headroom(st.Total, l, kernel.KeyMaxPromptBytes)
		heads = append(heads, text)
		if tight {
			r.Warnings = append(r.Warnings, fmt.Sprintf("headroom under %d%% to %s for %s: %s", tightHeadroom, kernel.KeyMaxPromptBytes, sample.Item, text))
		}
		if over := a.OverPrompt(st.Total); over != "" {
			r.Problems = append(r.Problems, fmt.Sprintf("the start of %s at %s would be refused: %s; shorten what it carries or raise agents.%s.%s through a process item",
				sample.Item, sample.Station, st.Refusal(over), r.Agent, kernel.KeyMaxPromptBytes))
		}
	}
	r.Limits = append(r.Limits, line+"; headroom "+strings.Join(heads, ", "))
}

func HostLimits(w io.Writer) {
	goos := runtime.GOOS
	argMax := "ARG_MAX unverified on " + goos
	if l, ok := kernel.HostArgMax(); ok {
		argMax = "ARG_MAX " + l.String()
	}
	fmt.Fprintf(w, "limits: host %s, %s, default max_arg_bytes %s\n", goos, argMax, kernel.HostMaxArgBytes(goos))
	for _, b := range kernel.BuiltinLimits() {
		fmt.Fprintf(w, "limits: built-in %s %s %d (%s)\n", b.Subject, b.Limit, b.Bytes, b.Source)
	}
}
