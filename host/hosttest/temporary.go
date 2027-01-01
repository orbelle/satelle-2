package hosttest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const SaysWhere = "printf %s \"$TMPDIR\" > \"$at/part-$name\"\nmv \"$at/part-$name\" \"$at/$name\"\n"

func TemporaryOf(t *testing.T, pid int) string {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	Must(t, err)
	for _, e := range strings.Split(string(data), "\x00") {
		if dir, ok := strings.CutPrefix(e, "TMPDIR="); ok {
			return dir
		}
	}
	t.Fatalf("%d has no TMPDIR", pid)
	return ""
}

func (m *Member) WhereOf(at, name string) string {
	m.T.Helper()
	m.Until(name+" runs", func() bool { return factory.Exists(filepath.Join(at, name)) })
	return Read(m.T, at, name)
}

func (w *Trial) TemporaryOfAStep(id string) (dir string) {
	w.T.Helper()
	at := w.T.TempDir()
	w.Put(map[string]string{"scripts/small": "#!/bin/sh\nat=" + at + " name=step\n" + SaysWhere + "test -d \"$TMPDIR\"\n"})
	w.Story(id, "child")
	w.Does(id, func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := w.RunCommand(ctx, a)
		if r.Verdict != engine.Passed {
			w.T.Errorf("the step is %s: %s, %v", r.Verdict, r.Reason, err)
		}
		return r, err
	})
	return Read(w.T, at, "step")
}

func (w *Trial) DoctorOnTemporary() factory.Finding {
	w.T.Helper()
	findings := factory.Doctor(w.T.Context(), w.Root, "dev", false)
	i := slices.IndexFunc(findings, func(f factory.Finding) bool { return f.What == "temporary folder" })
	if i < 0 {
		w.T.Fatalf("doctor finds %+v", findings)
	}
	return findings[i]
}
