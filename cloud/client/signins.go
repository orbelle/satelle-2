package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/orbelle/satelle/v2/cloud"
)

type SignIn struct {
	Server    string `json:"server"`
	Hub       string `json:"hub"`
	Principal string `json:"principal"`
	Token     string `json:"token"`
	Key       string `json:"key,omitempty"`
	Work      bool   `json:"work,omitempty"`
	Factory   string `json:"factory,omitempty"`
}

func signInsFolder() (string, error) { return Folder("sign-ins") }

func Folder(name string) (string, error) {
	base, err := os.UserHomeDir()
	base = filepath.Join(base, ".config")
	if set := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(set) {
		base, err = set, nil
	}
	if err != nil {
		return "", err
	}
	folder := filepath.Join(base, "satelle", name)
	for at := folder; at != filepath.Dir(at); at = filepath.Dir(at) {
		if _, err := os.Stat(filepath.Join(at, ".satelle", "satelle.toml")); err == nil {
			return "", fmt.Errorf("%s is in the factory %s, and what Satelle keeps for a user is never in one: set XDG_CONFIG_HOME to another folder", folder, at)
		}
	}
	return folder, nil
}

func signInFile(server string) (string, error) {
	folder, err := signInsFolder()
	return filepath.Join(folder, url.PathEscape(server)+".json"), err
}

func kept(server string) (SignIn, error) {
	path, err := signInFile(server)
	if err != nil {
		return SignIn{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return SignIn{}, nil
	}
	if err != nil {
		return SignIn{}, err
	}
	var s SignIn
	if json.Unmarshal(data, &s) != nil || s.Server != server {
		return SignIn{}, fmt.Errorf("%s cannot be read as the sign-in to %s: remove it, and run satelle login %s", path, server, server)
	}
	return s, nil
}

func SignIns() ([]SignIn, error) {
	folder, err := signInsFolder()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var all []SignIn
	for _, f := range files {
		name, is := strings.CutSuffix(f.Name(), ".json")
		server, err := url.PathUnescape(name)
		if !is || err != nil {
			continue
		}
		s, err := kept(server)
		if err != nil {
			return nil, err
		}
		if s.Server != "" {
			all = append(all, s)
		}
	}
	return all, nil
}

func SignedIn(server string) (SignIn, error) {
	s, err := kept(server)
	if err == nil && s.Server == "" {
		err = fmt.Errorf("this machine is not signed in to %s: run satelle login %s", server, server)
	}
	return s, err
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

func hold(server string, do func(path string) error) error {
	path, err := signInFile(server)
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
	return do(path)
}

func (s SignIn) keep(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	part, err := os.CreateTemp(filepath.Dir(path), "part-")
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
