package host

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const sharedMemory = "/dev/shm"

var ghTokens = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

func (f *Factory) ghFolders() string {
	return fmt.Sprintf("satelle-gh-%.8x-", sha256.Sum256([]byte(f.Root)))
}

func (f *Factory) signsGhIn() (dir string, err error) {
	token := os.Getenv(gitToken)
	from, err := url.Parse(os.Getenv("SATELLE_FACTORY_URL"))
	if !f.role.started || token == "" || err != nil || from.Scheme != "https" || from.Hostname() == "" {
		return "", nil
	}
	hosts, err := json.Marshal(map[string]map[string]string{strings.ToLower(from.Host): {"oauth_token": token, "user": "x-access-token"}})
	if err != nil {
		return "", err
	}
	if dir, err = os.MkdirTemp(sharedMemory, f.ghFolders()); err != nil {
		dir, err = os.MkdirTemp("", f.ghFolders())
	}
	if err != nil {
		return "", err
	}
	if err = errors.Join(os.WriteFile(filepath.Join(dir, "hosts.yml"), hosts, 0o600), os.WriteFile(filepath.Join(dir, "config.yml"), []byte("version: \"1\"\n"), 0o600)); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func (f *Factory) dropSignIns(spared []string) {
	for _, at := range []string{sharedMemory, os.TempDir()} {
		folders, _ := filepath.Glob(filepath.Join(at, f.ghFolders()+"*"))
		for _, dir := range folders {
			if !slices.Contains(spared, dir) {
				os.RemoveAll(dir)
			}
		}
	}
}
