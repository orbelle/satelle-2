package host_test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestANewWorkerJudgesAnAgentThatDoesNotWorkOnceItsFallbackHasAnswered(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"claude", "git", "sh"} {
		at, err := exec.LookPath(name)
		hosttest.Must(t, err)
		at, err = filepath.Abs(at)
		hosttest.Must(t, err)
		hosttest.Must(t, os.Symlink(at, filepath.Join(bin, name)))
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
			f := hosttest.NewSmall(t)
			f.Put(map[string]string{factory.AgentsFile: agent("coder", c.program, "fallback = \"spare\"\n") + agent("spare", "claude", "") + agent("other", "claude", "")})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			source, err := f.Source()
			hosttest.Must(t, err)
			agents, err := f.AgentsAt(ctx, source)
			hosttest.Must(t, err)
			hosttest.Must(t, f.Heard("coder", agents["coder"], works))
			hosttest.Must(t, f.Heard("spare", agents["spare"], fails))

			said, ended := make(chan host.Step, 2*len(agents)), make(chan error, 1)
			w := &host.NewWorker{HandedTo: host.HandedTo{Machine: "nut"}, Steps: host.Steps{Say: func(s host.Step) { said <- s }}, Home: t.TempDir(), AtRoot: f.Root, F: f.Factory}
			go func() {
				ended <- w.Agents(ctx)
				close(said)
			}()
			for f.Asked().IsZero() {
				select {
				case err := <-ended:
					t.Fatalf("it ended before it asked: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if c.program == "claude" {
				hosttest.Must(t, f.Heard("coder", agents["coder"], fails))
			}
			hosttest.Must(t, f.Heard("other", agents["other"], works))
			if first := <-said; first.What != "agent other" {
				t.Errorf("before the fallback has answered it says %+v", first)
			}
			if c.spare == nil {
				cancel()
			} else {
				hosttest.Must(t, f.Heard("spare", agents["spare"], *c.spare))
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
	}
}

func TestANewWorkerWithoutWorkOfAnAgentIsJudgedForNone(t *testing.T) {
	barePath(t, "agy")
	w := hosttest.NewSmall(t)
	files := hosttest.SomeAgentWork("coder")
	for _, program := range []string{"agy", "grok"} {
		files[factory.AgentsFile] += "[agents." + program + "]\nprogram = \"" + program + "\"\nmodel = \"other\"\nfamily = \"two\"\nlimit = \"5m\"\n"
	}
	w.Put(files)
	w.CanRunByFile("tester")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var said []host.Step
	n := &host.NewWorker{HandedTo: host.HandedTo{Machine: "nut"}, Steps: host.Steps{Say: func(s host.Step) { said = append(said, s) }}, In: bufio.NewReader(strings.NewReader("")), Home: t.TempDir(), AtRoot: w.Root, F: w.Factory}
	hosttest.Must(t, n.Trusts(ctx))
	hosttest.Must(t, n.Agents(ctx))
	if len(said) != 0 || n.Wrong != 0 || ctx.Err() != nil {
		t.Errorf("it says %+v, and ends with %v", said, ctx.Err())
	}
}

func TestAFaultOfAnAgentIsNamedWithWhatMendsIt(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "factory")
	path := filepath.Join(home, factory.Agy.Trust.File)
	now := time.Now()
	a := factory.Agent{Program: "agy", Model: "one"}
	failing := cloud.Agent{Program: "agy", Model: "one", State: cloud.Failing, Reason: "it stopped", Checked: now}
	expired := cloud.Agent{Program: "agy", Model: "one", State: cloud.AtLimit, Until: now.Add(-time.Minute), Checked: now.Add(-time.Hour)}
	const again = "satelle worker nut"
	for _, c := range []struct {
		name, settings, root string
		kept                 cloud.Agent
		now                  bool
		fault, fix           string
	}{
		{"not in the list", "{}", root, failing, true, "agy does not trust the folder " + root + ": it stopped", again + " --trust"},
		{"settings that are not plain JSON", "{ // a note\n}", root, failing, true, "agy does not work: it stopped; " + path + " is not plain JSON", "ssh -t nut 'cd " + root + " && agy'"},
		{"the home folder", "{}", home, failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a folder that holds the home folder", "{}", filepath.Dir(home), failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a limit that is over", "{}", root, expired, false, "it is not checked yet: it was at its limit until ", again},
	} {
		hosttest.Write(t, path, c.settings)
		var said []host.Step
		w := &host.NewWorker{HandedTo: host.HandedTo{Machine: "nut"}, Steps: host.Steps{Say: func(s host.Step) { said = append(said, s) }}, Home: home, AtRoot: c.root}
		w.Judge("coder", a, c.kept, c.now, "")
		if len(said) != 1 || !strings.Contains(said[0].Fault, c.fault) || said[0].Fix != c.fix {
			t.Errorf("%s: it says %+v", c.name, said)
		}
	}
}
