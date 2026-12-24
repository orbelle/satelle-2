package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	pulseFile  = "pulse.json"
	stillAfter = 10 * time.Minute

	signingIn     = "signing in"
	working       = "working"
	shutOut       = "signed out"
	standingStill = "standing still"
)

var phases = map[string]string{
	stepSignIn: signingIn,
	stepBring:  "cloning",
	stepJoin:   "joining",
	stepEquip:  "installing",
}

type pulse struct{ Out bool }

func (p pulse) keep(path string) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	part := path + ".part"
	if err := writeFile(part, string(data)); err != nil {
		return err
	}
	return os.Rename(part, path)
}

func (s Start) pulseFile() string { return filepath.Join(s.Root, folder, "runtime", pulseFile) }

func (s Start) Well() (phase string, well bool) {
	if now, is := StillStarting(); is {
		return phases[now.Step], true
	}
	info, err := os.Stat(s.pulseFile())
	if err != nil {
		return signingIn, true
	}
	var p pulse
	data, err := os.ReadFile(s.pulseFile())
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	switch {
	case err == nil && p.Out:
		return shutOut, false
	case time.Since(info.ModTime()) > stillAfter:
		return standingStill, false
	}
	return working, true
}

func (s Start) Forget() error {
	starting, err := startingFile()
	if err != nil {
		return err
	}
	for _, path := range []string{starting, s.pulseFile()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
