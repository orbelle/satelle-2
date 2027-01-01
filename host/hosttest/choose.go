package hosttest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/work"
)

const (
	Fixes = "release/1.2"
	Fix   = "it is a fix for 1.2"
)

func (w *Trial) Says(name, reason string) work.Runner {
	return func(ctx context.Context, a engine.Action) (engine.Report, error) {
		w.T.Helper()
		if a.Step != "plan" || a.Gate != "" {
			w.T.Fatalf("it is at %s", a.Step)
		}
		s, err := w.Setting(ctx, a)
		Must(w.T, err)
		r := engine.Report{Verdict: engine.Passed, Branch: &engine.Chosen{Name: name, Reason: reason}}
		err = w.Choose(ctx, s, a, &r, time.Now())
		return r, err
	}
}

func (w *Trial) BranchOf(id string) *engine.Chosen {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	return it.Branch
}

func Choosing() map[string]string {
	flow := strings.Replace(Works, "writes = [\"**\"]\npass = \"last\"", "branches = [\"release/*\"]\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"", 1)
	return AgentWork("workflows/small.toml", flow)
}

func (fl *Fleet) Given(id string) []string {
	data, _ := os.ReadFile(filepath.Join(fl.Folder, "given"))
	for line := range strings.Lines(string(data)) {
		if words := strings.Fields(line); words[0] == id {
			return words[1:]
		}
	}
	return nil
}
