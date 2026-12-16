package kernel

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Unavailability is an agent's [agents.X.unavailable] table (SPEC 22.3
// decision 2). Output lists regular expressions matched against the output
// of a session that exits before it binds: a match means the agent's
// service was unavailable (quota, rate limit, an expired sign-in), not
// that the work failed. Cooldown is how long the agent cools after an
// unavailable launch whose reset is not known (default DefaultCooldown);
// it doubles at each consecutive unavailable launch up to MaxCooldown.
type Unavailability struct {
	Output   []string `json:",omitempty"`
	Cooldown string   `json:",omitempty"`
}

// The cooling bounds of an unavailable agent.
const (
	DefaultCooldown = 30 * time.Minute
	MaxCooldown     = 4 * time.Hour
)

// Unavailable causes (agent.unavailable).
const (
	CauseQuota     = "quota"
	CauseRateLimit = "rate-limit"
	CauseBusy      = "busy"
	CauseExpired   = "expired"
	CauseAuth      = "auth"
	CauseLaunch    = "launch"
)

// CooldownFor is the cooldown before the nth consecutive unavailable
// launch's cooling ends (n from 1): the declared cooldown (default
// DefaultCooldown), doubled for each earlier consecutive one, at most
// MaxCooldown.
func (u Unavailability) CooldownFor(n int) time.Duration {
	base := DefaultCooldown
	if d, err := time.ParseDuration(u.Cooldown); err == nil && d > 0 {
		base = d
	}
	d := base
	for i := 1; i < n && d < MaxCooldown; i++ {
		d *= 2
	}
	return min(d, max(MaxCooldown, base))
}

// Match reports the cause of the first output pattern that matches output
// ("" when none does or none is declared). The cause is read from the
// matched text, else from the pattern: an expired or signed-out session is
// expired, an exhausted quota or usage limit quota, a rate limit or busy
// service rate-limit, a refused credential auth, and anything else quota.
func (u Unavailability) Match(output string) string {
	for _, pattern := range u.Output {
		re, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}
		loc := re.FindStringIndex(output)
		if loc == nil {
			continue
		}
		return cmpOr(causeOf(output[loc[0]:loc[1]]), causeOf(pattern), CauseQuota)
	}
	return ""
}

func cmpOr(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func causeOf(text string) string {
	t := strings.ToLower(text)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("expire", "sign in", "sign-in", "signin", "log in", "login", "logged out"):
		return CauseExpired
	case has("quota", "exhaust", "usage limit", "limit reached", "credit", "billing"):
		return CauseQuota
	case has("rate", "429", "too many", "busy", "overload"):
		return CauseRateLimit
	case has("unauthori", "forbidden", "401", "403", "credential", "auth", "api key"):
		return CauseAuth
	}
	return ""
}

// diagnoseUnavailable checks each agent's [agents.X.unavailable]: every
// output pattern must compile and the cooldown must be a positive duration.
func (p Process) diagnoseUnavailable() Diagnostics {
	var out Diagnostics
	for _, name := range names(p.Agents) {
		u, loc := p.Agents[name].Unavailable, "agents."+name+".unavailable"
		for i, pattern := range u.Output {
			if _, err := regexp.Compile(pattern); err != nil {
				out = append(out, diagnostic(agentFile, fmt.Sprintf("%s.output[%d]", loc, i),
					fmt.Sprintf("agent %q: output pattern %q is not a valid regular expression: %v", name, pattern, err),
					"an unavailable launch of the agent cannot be told from a failed one",
					"fix the pattern (Go RE2 syntax, for example \"(?i)session (has )?expired\") or remove it"))
			}
		}
		if u.Cooldown != "" {
			if d, err := time.ParseDuration(u.Cooldown); err != nil || d <= 0 {
				out = append(out, diagnostic(agentFile, loc+".cooldown",
					fmt.Sprintf("agent %q: cooldown %q is not a positive duration", name, u.Cooldown),
					"the driver cannot tell how long the agent cools after an unavailable launch",
					fmt.Sprintf("use a duration such as \"30m\" or \"1h\", or omit it for the default %s", DefaultCooldown)))
			}
		}
	}
	return out
}

// WaitLine reads the SATELLE-WAIT convention from a session's output: a
// first line "SATELLE-WAIT CAUSE [RESET]" with cause quota, busy,
// rate-limit, expired or auth and an optional RFC 3339 reset. ok is false
// when the first line is not one; reset is "" when absent or unreadable.
func WaitLine(output []byte) (cause, reset string, ok bool) {
	line, _, _ := strings.Cut(string(output), "\n")
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "SATELLE-WAIT" {
		return "", "", false
	}
	switch fields[1] {
	case CauseQuota, CauseBusy, CauseRateLimit, CauseExpired, CauseAuth:
		cause = fields[1]
	default:
		return "", "", false
	}
	if len(fields) >= 3 {
		if t, err := time.Parse(time.RFC3339, fields[2]); err == nil {
			reset = t.UTC().Format(time.RFC3339)
		}
	}
	return cause, reset, true
}
