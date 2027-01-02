package host

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestANewWorkerJudgesAnAgentThatDoesNotWorkOnceItsFallbackHasAnswered(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "git", "sh"} {
		at, err := exec.LookPath(name)
		must(t, err)
		at, err = filepath.Abs(at)
		must(t, err)
		must(t, os.Symlink(at, filepath.Join(bin, name)))
	}
	t.Setenv("PATH", bin)
	agent := func(name, program, more string) string {
		return "[agents." + name + "]\nprogram = \"" + program + "\"\nmodel = \"" + name + "\"\nfamily = \"" + name + "\"\nlimit = \"5m\"\n" + more
	}
	works, fails := engine.Report{Verdict: engine.Passed}, engine.Report{Verdict: engine.Cannot, Reason: "it crashed"}
	for name, c := range map[string]struct {
		program     string
		spare       *engine.Report
		said, fault string
	}{
		"the fallback works":                    {"grok", &works, "grok is not installed, and its fallback spare does its work here", ""},
		"the fallback fails":                    {"grok", &fails, "", "grok is not installed"},
		"the fallback says nothing":             {"grok", nil, "", "grok is not installed"},
		"the agent crashes, the fallback works": {"claude", &works, "claude is failing, and its fallback spare does its work here", ""},
	} {
		t.Run(name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				f := newSmall(t)
				f.put(map[string]string{agentsFile: agent("coder", c.program, "fallback = \"spare\"\n") + agent("spare", "claude", "") + agent("other", "claude", "")})
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				source, err := f.source()
				must(t, err)
				agents, err := f.agentsAt(ctx, source)
				must(t, err)
				must(t, f.heard("coder", agents["coder"], works))
				must(t, f.heard("spare", agents["spare"], fails))

				said, ended := make(chan Step, 2*len(agents)), make(chan error, 1)
				w := &newWorker{handedTo: handedTo{Machine: "nut"}, steps: steps{say: func(s Step) { said <- s }}, home: t.TempDir(), root: f.Root, f: f.Factory}
				go func() {
					ended <- w.agents(ctx)
					close(said)
				}()
				for f.asked().IsZero() {
					select {
					case err := <-ended:
						t.Fatalf("it ended before it asked: %v", err)
					case <-time.After(10 * time.Millisecond):
					}
				}
				if c.program == "claude" {
					must(t, f.heard("coder", agents["coder"], fails))
				}
				must(t, f.heard("other", agents["other"], works))
				if first := <-said; first.What != "agent other" {
					t.Errorf("before the fallback has answered it says %+v", first)
				}
				if c.spare == nil {
					cancel()
				} else {
					must(t, f.heard("spare", agents["spare"], *c.spare))
				}
				lines := 0
				for s := range said {
					if s.What != "agent coder" {
						continue
					}
					lines++
					if s.Said != c.said || s.Fault != c.fault || strings.HasPrefix(s.Fix, "ssh -t nut ") != (c.fault != "") {
						t.Errorf("it says %+v", s)
					}
				}
				if err := <-ended; err != nil || lines != 1 {
					t.Errorf("it names the agent %d times and ends with %v", lines, err)
				}
			})
		})
	}
}

func TestANewWorkerWithoutWorkOfAnAgentIsJudgedForNone(t *testing.T) {
	barePath(t, "agy")
	w := newSmall(t)
	files := someAgentWork("coder")
	for _, program := range []string{"agy", "grok"} {
		files[agentsFile] += "[agents." + program + "]\nprogram = \"" + program + "\"\nmodel = \"other\"\nfamily = \"two\"\nlimit = \"5m\"\n"
	}
	w.put(files)
	w.canRunByFile("tester")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var said []Step
	n := &newWorker{handedTo: handedTo{Machine: "nut"}, steps: steps{say: func(s Step) { said = append(said, s) }}, in: bufio.NewReader(strings.NewReader("")), home: t.TempDir(), root: w.Root, f: w.Factory}
	must(t, n.trusts(ctx))
	must(t, n.agents(ctx))
	if len(said) != 0 || n.wrong != 0 || ctx.Err() != nil {
		t.Errorf("it says %+v, and ends with %v", said, ctx.Err())
	}
}
