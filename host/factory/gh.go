package factory

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const (
	SharedMemory = "/dev/shm"
	hostsFile    = "hosts.yml"
)

type signedIn struct {
	Token string `json:"oauth_token"`
	User  string `json:"user"`
}

var GhTokens = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

func (f *Factory) ghFolders() string {
	return fmt.Sprintf("satelle-gh-%.8x-", sha256.Sum256([]byte(f.Root)))
}

func (f *Factory) SignsGhIn() (dir string, err error) {
	host, token := tokenOfWorker()
	if !f.Role.Started || token == "" {
		return "", nil
	}
	hosts, err := json.Marshal(map[string]signedIn{host: {Token: token, User: AsToken}})
	if err != nil {
		return "", err
	}
	in := SharedMemory
	if os.Getenv(IsApart) != "" {
		in = ""
	}
	if dir, err = os.MkdirTemp(in, f.ghFolders()); err != nil {
		dir, err = os.MkdirTemp("", f.ghFolders())
	}
	if err != nil {
		return "", err
	}
	if err = errors.Join(os.WriteFile(filepath.Join(dir, hostsFile), hosts, 0o600), os.WriteFile(filepath.Join(dir, "config.yml"), []byte("version: \"1\"\n"), 0o600)); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func (f *Factory) DropSignIns(spared []string) {
	for _, at := range []string{SharedMemory, os.TempDir()} {
		folders, _ := filepath.Glob(filepath.Join(at, f.ghFolders()+"*"))
		for _, dir := range folders {
			if !slices.Contains(spared, dir) {
				os.RemoveAll(dir)
			}
		}
	}
}
