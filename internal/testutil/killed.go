package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const startedEnv = "GO_TEST_STARTED"

func ToBeKilled() bool { return os.Getenv(startedEnv) != "" }

func Started(t testing.TB, what string) {
	t.Helper()
	path := os.Getenv(startedEnv)
	if err := os.WriteFile(path+".part", []byte(what), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".part", path); err != nil {
		t.Fatal(err)
	}
	select {}
}

func Killed(t testing.TB, run *exec.Cmd, sig os.Signal) (what string) {
	t.Helper()
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	said := func() string {
		data, _ := os.ReadFile(out.Name())
		return string(data)
	}
	run.Env = append(run.Environ(), startedEnv+"="+started)
	run.Stdout, run.Stderr = out, out
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = run.Wait()
	}()
	t.Cleanup(func() { _ = run.Process.Kill(); <-ended })
	Until(t, 50*time.Millisecond, "the run has started what it starts", func() bool {
		select {
		case <-ended:
			t.Fatalf("the run ended by itself:\n%s", said())
		default:
		}
		data, err := os.ReadFile(started)
		what = string(data)
		return err == nil
	}, said)
	if err := run.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	<-ended
	return what
}
