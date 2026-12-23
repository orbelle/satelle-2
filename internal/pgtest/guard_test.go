package pgtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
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

func TestAC5TheGuardOfAContainerCarriesNoMark(t *testing.T) {
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nenv > %q/$1\necho fakecontainer0123456789\n", dir)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(testutil.ReapEnv, "the-mark")
	for name, env := range map[string][]string{"the environment of the process": nil, "one that names the mark": append(os.Environ(), "GIVEN=1")} {
		_, remove, err := Run(t.Context(), env, "one")
		if err != nil {
			t.Fatal(err)
		}
		remove()
		for _, did := range []string{"create", "start", "attach", "rm"} {
			got, err := os.ReadFile(filepath.Join(dir, did))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(got), testutil.ReapEnv+"=") || strings.Contains(string(got), "GIVEN=1") != (env != nil) {
				t.Errorf("AC5: with %s docker %s is given\n%s", name, did, got)
			}
		}
	}
}
