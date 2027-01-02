package factory_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestCheckRefusesAFallbackThatCannotStandIn(t *testing.T) {
	for _, c := range []struct{ coder, writer, want string }{
		{"writer", "", ""},
		{"coder", "", "agents.coder.fallback names the agent itself"},
		{"nobody", "", `agents.coder.fallback names agent "nobody", which is not there`},
		{"writer", "planner", "agents.coder.fallback names agent writer, which has a fallback itself"},
	} {
		w := hosttest.NewTrial(t)
		w.Edit(factory.AgentsFile, "[agents.coder]", "[agents.coder]\nfallback = \""+c.coder+"\"")
		w.Edit(factory.AgentsFile, "[agents.writer]", "[agents.writer]\nfallback = \""+c.writer+"\"")
		_, err := factory.Check(w.Root)
		if c.want == "" {
			hosttest.Must(t, err)
			continue
		}
		hosttest.Holds(t, err, c.want)
	}
}

func TestEachAdapterKnowsTheLimitOfItsProgram(t *testing.T) {
	sydney, err := time.LoadLocation("Australia/Sydney")
	hosttest.Must(t, err)
	now := time.Date(2026, 11, 25, 17, 44, 21, 0, sydney)
	evening := time.Date(2026, 11, 25, 19, 30, 0, 0, sydney)
	night := time.Date(2026, 11, 26, 1, 30, 0, 0, sydney)
	for _, c := range []struct {
		program, said string
		reached       bool
		until         time.Time
	}{
		{"claude", "You've hit your 5-hour limit · resets 7:30pm (Australia/Sydney)", true, evening},
		{"claude", "You've hit your individual spend limit · run /usage-credits to ask your admin for a higher limit · your 5-hour limit resets 1:30am (Australia/Sydney)", true, night},
		{"claude", "You've hit your org's monthly spend limit · run /usage-credits to ask your admin for a higher limit", true, time.Time{}},
		{"claude", "API Error: 529 Overloaded", false, time.Time{}},
		{"claude", "Prompt is too long", false, time.Time{}},
		{"agy", "Individual quota reached for model x. Resets in 41m25s", true, now.Add(41*time.Minute + 25*time.Second)},
		{"agy", "Individual quota reached. Resets in 2d3h", true, now.Add(51 * time.Hour)},
		{"agy", "Model quota reached", true, time.Time{}},
		{"agy", "503 Service Unavailable: No capacity available for model x", false, time.Time{}},
		{"grok", "You’ve hit the rate limit for your plan. Upgrade your account or try again later.", true, time.Time{}},
		{"grok", "You’ve reached your free Grok Build usage limit for now. Get SuperGrok for much higher limits, or try again later: https://grok.com/supergrok?referrer=grok-build", true, time.Time{}},
		{"grok", "You’ve hit your team’s API rate limit. Ask a team admin to purchase more credits for higher limits, or try again later.", true, time.Time{}},
		{"grok", "You hit your weekly limit.", true, time.Time{}},
		{"grok", "The model hit its output limit.", false, time.Time{}},
		{"grok", "Not signed in", false, time.Time{}},
	} {
		until, reached := factory.Adapters[c.program].Limit(c.said, now)
		if reached != c.reached || !until.Equal(c.until) {
			t.Errorf("%s, %q: %v until %s", c.program, c.said, reached, until)
		}
	}
	a := factory.Answer{Calls: map[string]string{}}
	factory.Claude.Out([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1798092000,"rateLimitType":"seven_day","overageStatus":"rejected"}}`), &a)
	if !a.Until.IsZero() {
		t.Error("a warning counts as a limit")
	}
	factory.Claude.Out([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795595400,"rateLimitType":"five_hour","overageStatus":"rejected","overageDisabledReason":"out_of_credits","isUsingOverage":false}}`), &a)
	if !a.Until.Equal(evening) {
		t.Errorf("the limit ends at %s", a.Until)
	}
}

func TestOnlyASessionThatEndedAtALimitReportsOne(t *testing.T) {
	w := hosttest.NewTrial(t)
	path := os.Getenv("PATH")
	hour, minute := engine.Duration(time.Hour), engine.Duration(time.Minute)
	const text = "You've hit your 5-hour limit"
	for _, c := range []struct {
		name, script string
		again        engine.Duration
		wait         time.Duration
	}{
		{"no time is named", `echo '{"type":"result","is_error":true,"result":"` + text + `"}'; exit 1`, hour, time.Hour},
		{"no time is named or set", `echo '{"type":"result","is_error":true,"result":"` + text + `"}'; exit 1`, 0, time.Minute},
		{"a time is named", `echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":` + strconv.FormatInt(time.Now().Add(2*time.Hour).Unix(), 10) + `}}'; echo '{"type":"result","is_error":true,"result":"` + text + `"}'; exit 1`, hour, 2 * time.Hour},
		{"the time is over", `echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1795595400}}'; echo '{"type":"result","is_error":true,"result":"` + text + `"}'; exit 1`, hour, time.Hour},
		{"it is only printed to the error output", "echo \"" + text + "\" >&2; exit 1", hour, time.Hour},
		{"a verdict of failed", `echo '{"type":"result","is_error":false,"structured_output":{"verdict":"failed","reason":"` + text + `"}}'`, hour, 0},
		{"a verdict of cannot", `echo '{"type":"result","is_error":false,"structured_output":{"verdict":"cannot","reason":"` + text + `"}}'`, hour, 0},
		{"another fault", `echo '{"type":"result","is_error":true,"result":"API Error: 500"}'; exit 1`, hour, 0},
		{"no verdict", `echo '{"type":"result","is_error":false,"result":"` + text + `"}'`, hour, 0},
	} {
		bin := t.TempDir()
		hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\n"+strings.ReplaceAll(c.script, "You've", `You'"'"'ve`)+"\n")
		if strings.Contains(c.script, ">&2") {
			hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\ncat > /dev/null\n"+c.script+"\n")
		}
		hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
		t.Setenv("PATH", bin+":"+path)
		before := time.Now()
		r := w.AskAgent(t.Context(), factory.Agent{Program: "claude", Model: "m", Limit: minute, Again: c.again}, factory.AgentSession{ID: factory.NewUUID(), Dir: bin}, nil)
		if r.Unread != (c.name == "no verdict") {
			t.Errorf("%s: %+v", c.name, r)
		}
		if c.wait == 0 {
			if r.Limit != nil || strings.HasPrefix(c.name, "a verdict") && r.Reason != text {
				t.Errorf("%s: %+v", c.name, r.Limit)
			}
			continue
		}
		if r.Limit == nil || r.Limit.Named != (c.name == "a time is named") {
			t.Errorf("%s: %+v", c.name, r.Limit)
			continue
		}
		if r.Limit.Named {
			before = before.Add(-time.Minute)
		}
		if r.Limit.Until.Before(before.Add(c.wait)) || r.Limit.Until.After(time.Now().Add(c.wait)) || r.Limit.Model != "m" || r.Verdict != engine.Cannot {
			t.Errorf("%s: %+v %+v", c.name, r, r.Limit)
		}
	}
}
