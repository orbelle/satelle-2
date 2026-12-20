package kernel

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type BuiltinLimit struct {
	Subject string
	Limit   string
	Bytes   int
	Source  string
}

var builtinLimits = []BuiltinLimit{
	{Subject: "linux", Limit: "MAX_ARG_STRLEN", Bytes: 131072,
		Source: "measured 2026-12-16 on Linux 7.3.6: one argument of 131071 bytes execs, and one of 131072 fails with \"Argument list too long\""},
	{Subject: "grok", Limit: "--system-prompt-file", Bytes: 512 << 10,
		Source: "documented by grok 2.0.21 (user guide, headless mode): --system-prompt-file takes at most 512 KiB"},
}

func BuiltinLimits() []BuiltinLimit { return slices.Clone(builtinLimits) }

func Builtin(subject string) (BuiltinLimit, bool) {
	i := slices.IndexFunc(builtinLimits, func(l BuiltinLimit) bool { return l.Subject == subject })
	if i < 0 {
		return BuiltinLimit{}, false
	}
	return builtinLimits[i], true
}

const UnverifiedMaxArgBytes = 24576

const (
	OriginDeclared   = "declared"
	OriginBuiltin    = "built-in"
	OriginUnverified = "unverified default"
	OriginHost       = "host"
)

type Limit struct {
	Bytes  int    `json:"bytes"`
	Origin string `json:"origin"`
	Source string `json:"source,omitempty"`
}

func (l Limit) String() string {
	if l.Source == "" {
		return fmt.Sprintf("%d (%s)", l.Bytes, l.Origin)
	}
	return fmt.Sprintf("%d (%s: %s)", l.Bytes, l.Origin, l.Source)
}

func HostMaxArgBytes(goos string) Limit {
	if l, ok := Builtin(goos); ok && l.Limit == "MAX_ARG_STRLEN" {
		return Limit{Bytes: l.Bytes / 4 * 3, Origin: OriginBuiltin,
			Source: fmt.Sprintf("three quarters of %s %s %d", goos, l.Limit, l.Bytes)}
	}
	return Limit{Bytes: UnverifiedMaxArgBytes, Origin: OriginUnverified,
		Source: "no verified argument limit for " + goos + "; it stays under Windows' 32,767-character command line"}
}

func (a Agent) ArgLimit() Limit { return a.ArgLimitOn(runtime.GOOS) }

func (a Agent) ArgLimitOn(goos string) Limit {
	if a.MaxArgBytes != nil {
		return Limit{Bytes: *a.MaxArgBytes, Origin: OriginDeclared}
	}
	return HostMaxArgBytes(goos)
}

func (a Agent) PromptLimit() (Limit, bool) {
	if a.MaxPromptBytes != nil {
		return Limit{Bytes: *a.MaxPromptBytes, Origin: OriginDeclared}, true
	}
	return Limit{}, false
}

func (a Agent) OverPrompt(total int) string {
	if l, ok := a.PromptLimit(); ok && total > l.Bytes {
		return fmt.Sprintf("start %d bytes over max_prompt_bytes %d", total, l.Bytes)
	}
	return ""
}

func ExecBytes(argv, env []string) int {
	pointer := strconv.IntSize / 8
	n := 0
	for _, list := range [][]string{argv, env} {
		for _, s := range list {
			n += len(s) + 1 + pointer
		}
	}
	return n
}

func OverArgMax(bytes int, argMax Limit) string {
	return fmt.Sprintf("argv and environment %d bytes over ARG_MAX %d", bytes, argMax.Bytes)
}

const (
	PartConstitution = "constitution"
	PartPrinciples   = "principles"
	PartSkill        = "skill"
	PartStory        = "story"
	PartRecords      = "records"
	PartFindings     = "findings"
	PartResume       = "resume"
	PartDiff         = "diff"
	PartRest         = "rest"
)

type StartPart struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

type Start struct {
	Parts    []StartPart `json:"parts"`
	Total    int         `json:"total"`
	Exec     int         `json:"exec,omitempty"`
	Delivery string      `json:"delivery,omitempty"`
}

func (s *Start) Add(name string, n int) {
	if n <= 0 {
		return
	}
	if i := slices.IndexFunc(s.Parts, func(p StartPart) bool { return p.Name == name }); i >= 0 {
		s.Parts[i].Bytes += n
		return
	}
	s.Parts = append(s.Parts, StartPart{Name: name, Bytes: n})
}

func (s *Start) Finish(total int) {
	named := 0
	for _, p := range s.Parts {
		if p.Name != PartRest {
			named += p.Bytes
		}
	}
	s.Parts = slices.DeleteFunc(s.Parts, func(p StartPart) bool { return p.Name == PartRest })
	s.Total = total
	s.Add(PartRest, total-named)
}

func (s Start) Largest(n int) []StartPart {
	parts := slices.Clone(s.Parts)
	slices.SortStableFunc(parts, func(x, y StartPart) int { return cmp.Compare(y.Bytes, x.Bytes) })
	return parts[:min(n, len(parts))]
}

func DescribeParts(parts []StartPart) string {
	var out []string
	for _, p := range parts {
		out = append(out, fmt.Sprintf("%s %d", p.Name, p.Bytes))
	}
	return strings.Join(out, ", ")
}

func (s Start) Refusal(reason string) string {
	return fmt.Sprintf("%s (largest parts: %s)", reason, DescribeParts(s.Largest(3)))
}

const (
	KeyMaxArgBytes    = "max_arg_bytes"
	KeyMaxPromptBytes = "max_prompt_bytes"
)

func ByteLimitDiagnostic(agent, key string, value any) (Diagnostic, bool) {
	if n, ok := value.(int64); ok && n > 0 {
		return Diagnostic{}, false
	}
	if n, ok := value.(int); ok && n > 0 {
		return Diagnostic{}, false
	}
	unset := "the host's built-in value"
	if key == KeyMaxPromptBytes {
		unset = "no prompt limit"
	}
	return diagnostic(agentFile, "agents."+agent+"."+key,
		fmt.Sprintf("agent %s: %s must be a positive integer of bytes, not %#v", agent, key, value),
		"the agent's launch limit is ambiguous",
		fmt.Sprintf("set agents.%s.%s to a positive whole number of bytes, or remove it for %s", agent, key, unset)), true
}

func (p Process) diagnoseByteLimits() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Agents) {
		a := p.Agents[name]
		for key, v := range map[string]*int{KeyMaxArgBytes: a.MaxArgBytes, KeyMaxPromptBytes: a.MaxPromptBytes} {
			if v == nil {
				continue
			}
			if d, bad := ByteLimitDiagnostic(name, key, *v); bad {
				out = append(out, d)
			}
		}
	}
	slices.SortFunc(out, func(x, y Diagnostic) int { return strings.Compare(x.Location, y.Location) })
	return out
}
