package factory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	PulseFile  = "pulse.json"
	StillAfter = 10 * time.Minute

	SigningIn     = "signing in"
	working       = "working"
	ShutOut       = "signed out"
	StandingStill = "standing still"
)

var phases = map[string]string{
	StepSignIn: SigningIn,
	StepBring:  "cloning",
	StepJoin:   "joining",
	StepEquip:  "installing",
}

type Pulse struct{ Out bool }

func (p Pulse) Keep(path string) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	part := path + ".part"
	if err := WriteFile(part, string(data)); err != nil {
		return err
	}
	return os.Rename(part, path)
}

func (s Start) PulseFile() string { return filepath.Join(s.Root, Folder, "runtime", PulseFile) }

func (s Start) Well() (phase string, well bool) {
	if now, is := s.Starting(); is {
		return phases[now.Step], true
	}
	info, err := os.Stat(s.PulseFile())
	if err != nil {
		return SigningIn, true
	}
	var p Pulse
	data, err := os.ReadFile(s.PulseFile())
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	switch {
	case err == nil && p.Out:
		return ShutOut, false
	case time.Since(info.ModTime()) > StillAfter:
		return StandingStill, false
	}
	return working, true
}

func (s Start) Forget() error {
	starting, err := s.startingFile()
	if err != nil {
		return err
	}
	for _, path := range []string{starting, s.PulseFile()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
