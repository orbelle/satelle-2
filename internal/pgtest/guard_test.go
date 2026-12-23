package pgtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAC1ACancelledStartReturnsAndItsContainerIsRemoved(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf(`#!/bin/sh
cd %q
case "$1" in
create) touch starting; until [ -e release ]; do sleep 0.1; done; touch container; echo fakecontainer0123456789 ;;
rm) rm container && touch removed ;;
esac
`, dir)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	there := func(name string) bool {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				return true
			}
		}
		return false
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	returned := make(chan error, 1)
	go func() {
		_, _, err := Start(ctx)
		returned <- err
	}()
	starting := there("starting")
	cancel()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled start returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("a cancelled start waits for docker run")
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !starting {
		t.Fatal("the container was never started")
	}
	if !there("removed") {
		t.Fatal("AC1: the container of a cancelled start was not removed")
	}
}
