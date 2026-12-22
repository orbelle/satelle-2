package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/cloud"
)

type SignIn struct {
	Server    string `json:"server"`
	Hub       string `json:"hub"`
	Principal string `json:"principal"`
	Token     string `json:"token"`
}

func signInsFile() (string, error) {
	base, err := os.UserHomeDir()
	base = filepath.Join(base, ".config")
	if set := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(set) {
		base, err = set, nil
	}
	if err != nil {
		return "", err
	}
	path := filepath.Join(base, "satelle", "sign-ins.json")
	for at := filepath.Dir(path); at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, ".satelle", "satelle.toml")); err == nil {
			return "", fmt.Errorf("%s is in the factory %s, and a sign-in is never kept in one: set XDG_CONFIG_HOME to another folder", path, at)
		}
	}
	return path, nil
}

func SignIns() ([]SignIn, error) {
	path, err := signInsFile()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []SignIn
	if json.Unmarshal(data, &all) != nil {
		return nil, fmt.Errorf("%s cannot be read as sign-ins: remove it, and run satelle login URL", path)
	}
	return all, nil
}

func SignedIn(server string) (SignIn, error) {
	all, err := SignIns()
	if err != nil {
		return SignIn{}, err
	}
	i := slices.IndexFunc(all, func(s SignIn) bool { return s.Server == server })
	if i < 0 {
		return SignIn{}, fmt.Errorf("this machine is not signed in to %s: run satelle login %s", server, server)
	}
	return all[i], nil
}

func Which(server string) (SignIn, error) {
	if server != "" {
		origin, err := cloud.Origin(server)
		if err != nil {
			return SignIn{}, fmt.Errorf("%s: %w", server, err)
		}
		return SignedIn(origin)
	}
	all, err := SignIns()
	switch {
	case err != nil:
		return SignIn{}, err
	case len(all) == 0:
		return SignIn{}, errors.New("this machine is not signed in to a server: run satelle login URL")
	case len(all) > 1:
		var names []string
		for _, s := range all {
			names = append(names, s.Server)
		}
		return SignIn{}, fmt.Errorf("this machine is signed in to %s: say which one", strings.Join(names, " and "))
	}
	return all[0], nil
}

func change(do func([]SignIn) ([]SignIn, error)) error {
	path, err := signInsFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	all, err := SignIns()
	if err != nil {
		return err
	}
	if all, err = do(all); err != nil {
		return err
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	part, err := os.CreateTemp(filepath.Dir(path), "sign-ins-")
	if err != nil {
		return err
	}
	defer os.Remove(part.Name())
	_, err = part.Write(data)
	if err := errors.Join(err, part.Sync(), part.Close()); err != nil {
		return err
	}
	return os.Rename(part.Name(), path)
}

func without(all []SignIn, server string) []SignIn {
	return slices.DeleteFunc(all, func(s SignIn) bool { return s.Server == server })
}
