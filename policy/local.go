package policy

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Local paths and credentials are never part of a policy revision.
type Local struct {
	MemberPaths
	HubSettings
}

type MemberPaths struct {
	Members map[string]struct{ Checkout, Worktrees string }
}

// HubSettings is hub.local.toml. Auth is "login" for a checkout joined by
// satelle login: it then has no token file, and its bearer is the sign-in
// credential in $XDG_CONFIG_HOME/satelle/hubs.toml.
type HubSettings struct {
	Hub       string
	CA        string `toml:"ca,omitempty"`
	Auth      string `toml:"auth,omitempty"`
	TokenFile string `toml:"token_file,omitempty"`
}

// AuthLogin is HubSettings.Auth for a checkout joined by sign-in.
const AuthLogin = "login"

// LoadLocal reads the two optional machine files, not the token itself.
func LoadLocal(repo string) (Local, error) {
	var local Local
	optional := func(name string, dst any) error {
		data, err := os.ReadFile(filepath.Join(repo, ".satelle", name))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return decode(name, data, dst)
	}
	if err := optional("members.local.toml", &local.MemberPaths); err != nil {
		return Local{}, err
	}
	if err := optional("hub.local.toml", &local.HubSettings); err != nil {
		return Local{}, err
	}
	return local, nil
}

// FactoryRef is the tracked pointer in a member, not a second process.
type FactoryRef struct{ Factory, Hub string }

func LoadFactoryRef(repo string) (FactoryRef, error) {
	data, err := os.ReadFile(filepath.Join(repo, ".satelle", "factory.toml"))
	if err != nil {
		return FactoryRef{}, err
	}
	var ref FactoryRef
	err = decode("factory.toml", data, &ref)
	return ref, err
}
