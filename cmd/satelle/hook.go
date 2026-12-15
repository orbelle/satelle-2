package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
)

func checkHook(a authority, actor string) error {
	var input struct {
		ID, Repo, Station, Tool string
		Epoch                   uint64
	}
	if err := readJSON("-", &input); err != nil {
		return err
	}
	result, err := a.Do(actor, factory.Command{
		Op: "hook", ID: input.ID, Repo: input.Repo, Station: input.Station,
		Epoch: input.Epoch, Tool: input.Tool,
	})
	if err != nil {
		return err
	}
	if result.ID != input.ID || result.Message != "allowed" {
		return errors.New("no explicit hook permission")
	}
	return printJSON(result)
}

func hookName() string {
	if runtime.GOOS == "windows" {
		return "pre-action.exe"
	}
	return "pre-action"
}

// Both hook protocols use state beside this executable, never cwd discovery.
func runHook(exe string) error {
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		if err := runAgentHook(filepath.Dir(exe), os.Args[2:]); err != nil {
			return fmt.Errorf("%w: %v", errAgentStopped, err)
		}
		return nil
	}
	actor := os.Getenv("SATELLE_ACTOR")
	if actor == "" || len(os.Args) != 1 {
		return errors.New("pre-action requires SATELLE_ACTOR and no arguments")
	}
	return checkHook(&factory.Factory{Dir: filepath.Dir(exe)}, actor)
}

// Install a native, self-contained copy. No shell, interpreter, home directory
// configuration or harness registration is needed on any supported host.
func installHook(dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	source, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer source.Close()
	path := filepath.Join(abs, hookName())
	file, err := os.CreateTemp(abs, "pre-action-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := io.Copy(file, source)
	if err := errors.Join(writeErr, file.Chmod(0700), file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); err != nil {
		return err
	}
	if err := hostfs.SyncDir(abs); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}
