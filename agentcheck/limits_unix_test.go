//go:build !windows

package agentcheck

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func block(out, agent string) string {
	var b strings.Builder
	in := false
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "agent "+agent+" "):
			in = true
		case strings.HasPrefix(l, "agent "), strings.HasPrefix(l, "summary:"):
			in = false
		}
		if in {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func limitsCheck(t *testing.T, goos string, starts map[string]StartSample, declare func(map[string]kernel.Agent)) (string, error) {
	t.Helper()
	bin := testutil.TempDir(t)
	t.Setenv("PATH", bin)
	fakeCLI(t, bin, "claude", "2.1.348 (Claude Code)", "Usage: claude [options]")
	fakeCLI(t, bin, "agy", "1.5.32", "Usage of agy:")
	fakeCLI(t, bin, "grok", "grok 2.0.21 (x) [unified]", "Grok Build TUI")
	fakeCLI(t, bin, "pi", "1.8.0", "pi - AI coding assistant with read, bash, edit, write tools")
	settings := filepath.Join(testutil.TempDir(t), "claude-settings.json")
	if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := factoryProcess()
	declare(p.Agents)
	var w bytes.Buffer
	_, err := Check(context.Background(), &w, Options{Process: p, Revision: "rev", Settings: settings, Starts: starts, GOOS: goos})
	return w.String(), err
}

func sample(total int) StartSample {
	s := kernel.Start{}
	s.Add(kernel.PartConstitution, 3000)
	s.Add(kernel.PartSkill, 500)
	s.Add(kernel.PartStory, total-4000)
	s.Finish(total)
	return StartSample{Item: "sto_big", Station: "code", Start: s}
}

func TestAC8DoctorListsEachAgentsLimitsMarkedByOrigin(t *testing.T) {
	out, err := limitsCheck(t, "linux", nil, func(a map[string]kernel.Agent) {
		claude := a["claude"]
		arg, prompt := 65536, 400000
		claude.MaxArgBytes, claude.MaxPromptBytes = &arg, &prompt
		a["claude"] = claude
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for agent, wants := range map[string][]string{
		"claude": {"max_arg_bytes 65536 (declared)", "max_prompt_bytes 400000 (declared)"},
		"gemini": {"max_arg_bytes 98304 (built-in: three quarters of linux MAX_ARG_STRLEN 131072)", "max_prompt_bytes none declared, so no limit (agy's own limit: unverified)"},
		"grok":   {"max_arg_bytes 98304 (built-in", "max_prompt_bytes none declared, so no limit (grok --system-prompt-file 524288 is built-in: documented"},
		"spare":  {"max_arg_bytes 98304 (built-in", "pi's own limit: unverified"},
	} {
		b := block(out, agent)
		for _, want := range wants {
			if !strings.Contains(b, want) {
				t.Errorf("%s lacks %q:\n%s", agent, want, b)
			}
		}
	}
	mac, _ := limitsCheck(t, "darwin", nil, func(map[string]kernel.Agent) {})
	if b := block(mac, "gemini"); !strings.Contains(b, "max_arg_bytes 24576 (unverified default: no verified argument limit for darwin") {
		t.Fatalf("darwin:\n%s", b)
	}
	if !strings.Contains(block(out, "claude"), "largest start: none") {
		t.Fatalf("no open item, yet a start:\n%s", out)
	}
}

func TestAC8DoctorShowsTheLargestStartAndItsHeadroom(t *testing.T) {
	limit := 100000
	limited := func(a map[string]kernel.Agent) {
		claude := a["claude"]
		claude.MaxPromptBytes = &limit
		a["claude"] = claude
	}
	out, err := limitsCheck(t, "linux", map[string]StartSample{"claude": sample(50000)}, limited)
	b := block(out, "claude")
	if err != nil || !strings.Contains(b, "largest start: sto_big at code, 50000 bytes (constitution 3000, skill 500, story 46000, rest 500)") ||
		!strings.Contains(b, "headroom 48304 bytes (49%) to max_arg_bytes 98304, 50000 bytes (50%) to max_prompt_bytes 100000") || strings.Contains(b, "warning:") {
		t.Fatalf("%v\n%s", err, b)
	}
	out, err = limitsCheck(t, "linux", map[string]StartSample{"claude": sample(95000)}, limited)
	b = block(out, "claude")
	if err != nil || !strings.Contains(b, "warning: headroom under 10% to max_arg_bytes for sto_big: 3304 bytes (3%)") ||
		!strings.Contains(b, "warning: headroom under 10% to max_prompt_bytes for sto_big: 5000 bytes (5%)") || !strings.Contains(b, " pass") {
		t.Fatalf("tight: %v\n%s", err, b)
	}
	out, err = limitsCheck(t, "linux", map[string]StartSample{"claude": sample(120000)}, limited)
	b = block(out, "claude")
	if !errors.Is(err, ErrFailed) || !strings.Contains(b, "fail: the start of sto_big at code would be refused: start 120000 bytes over max_prompt_bytes 100000 (largest parts: story 116000, constitution 3000, skill 500)") ||
		!strings.Contains(b, "note: the start of sto_big goes by the prompt file: prompt by file: 120000 bytes over max_arg_bytes 98304") ||
		!strings.Contains(line(out, "claude"), " fail") {
		t.Fatalf("refused: %v\n%s", err, b)
	}
	var w bytes.Buffer
	HostLimits(&w)
	if !strings.Contains(w.String(), "limits: built-in linux MAX_ARG_STRLEN 131072 (measured 2026-12-16") ||
		!strings.Contains(w.String(), "limits: built-in grok --system-prompt-file 524288 (documented") {
		t.Fatalf("host limits:\n%s", w.String())
	}
}
