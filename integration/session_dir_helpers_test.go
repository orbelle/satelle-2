package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
)

func sessionLogText(t *testing.T, project, id string, epoch uint64) (string, error) {
	t.Helper()
	runtime := filepath.Join(project, "runtime")
	if b, err := os.ReadFile(filepath.Join(hook.SessionDir(runtime, id, epoch), hook.SessionLogFile)); err == nil {
		return string(b), nil
	}
	f, err := factory.Open(runtime)
	if err != nil {
		return "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	l, ok := s.SessionLogOf(id, epoch)
	if !ok {
		return "", os.ErrNotExist
	}
	b, err := f.Blob(l.Log)
	return string(b), err
}

func sessionLogsText(runtime string) string {
	var out strings.Builder
	logs, _ := filepath.Glob(filepath.Join(runtime, hook.SessionsDir, "*", hook.SessionLogFile))
	for _, p := range logs {
		b, _ := os.ReadFile(p)
		out.WriteString("--- " + filepath.Base(filepath.Dir(p)) + "\n" + string(b))
	}
	return out.String()
}

func sessionContextPath(project, id string, epoch uint64) string {
	return filepath.Join(hook.SessionDir(filepath.Join(project, "runtime"), id, epoch), hook.SessionContextFile)
}
