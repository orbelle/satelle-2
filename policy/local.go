package policy

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Local paths and credentials are never part of a policy revision.
type Local struct {
	MemberPaths
	HubSettings
}

type HostSettings struct {
	Driver HostDriver `toml:"driver"`
}

type HostDriver struct {
	Update      string             `toml:"update,omitempty"`
	UpdateEvery string             `toml:"update_every,omitempty"`
	MaxParallel *int               `toml:"max_parallel,omitempty"`
	Pressure    map[string]float64 `toml:"pressure,omitempty"`
	PressureDir string             `toml:"pressure_dir,omitempty"`
	Buffers     map[string]int     `toml:"buffers,omitempty"`
}

func (d HostDriver) Sessions(policyMax int) (int, error) {
	factoryLimit := max(policyMax, 1)
	if d.MaxParallel == nil {
		return factoryLimit, nil
	}
	if n := *d.MaxParallel; n > factoryLimit {
		return factoryLimit, invalid(HostFile, "driver.max_parallel", fmt.Sprintf("max_parallel = %d is above the policy's [driver] max_parallel = %d: a host can lower the factory's limit, never raise it", n, factoryLimit))
	}
	return *d.MaxParallel, nil
}

func (d HostDriver) Every(fallback time.Duration) time.Duration {
	if v, err := time.ParseDuration(d.UpdateEvery); err == nil && v > 0 {
		return v
	}
	return fallback
}

const (
	HostFile      = "host.local.toml"
	UpdateRelease = "release"
)

func LoadHostSettings(repo string) (HostSettings, error) {
	var settings HostSettings
	if err := loadOptional(repo, HostFile, &settings); err != nil {
		return HostSettings{}, err
	}
	if u := settings.Driver.Update; u != "" && u != UpdateRelease {
		return HostSettings{}, invalid(HostFile, "driver.update", fmt.Sprintf("update = %q: the only value is %q (absent: the driver never updates itself)", u, UpdateRelease))
	}
	if e := settings.Driver.UpdateEvery; e != "" {
		if v, err := time.ParseDuration(e); err != nil || v <= 0 {
			return HostSettings{}, invalid(HostFile, "driver.update_every", fmt.Sprintf("update_every = %q is not a positive duration (for example \"15m\")", e))
		}
	}
	if n := settings.Driver.MaxParallel; n != nil && *n < 0 {
		return HostSettings{}, invalid(HostFile, "driver.max_parallel", fmt.Sprintf("max_parallel = %d is not zero or more", *n))
	}
	for _, name := range slices.Sorted(maps.Keys(settings.Driver.Pressure)) {
		if why := kernel.ValidPressureLimit(name, settings.Driver.Pressure[name]); why != "" {
			return HostSettings{}, invalid(HostFile, "driver.pressure."+name, why)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(settings.Driver.Buffers)) {
		if why := kernel.ValidBuffer(name, settings.Driver.Buffers[name]); why != "" {
			return HostSettings{}, invalid(HostFile, "driver.buffers."+name, why)
		}
	}
	if d := settings.Driver.PressureDir; d != "" && !filepath.IsAbs(d) {
		return HostSettings{}, invalid(HostFile, "driver.pressure_dir", fmt.Sprintf("pressure_dir = %q is not an absolute directory", d))
	}
	return settings, nil
}

type MemberPaths struct {
	Members map[string]struct{ Checkout, Worktrees string }
	Scratch string `toml:"scratch,omitempty"`
}

// HubSettings is hub.local.toml. Auth is "login" for a checkout joined by
// satelle login: it then has no token file, and its bearer is the sign-in
// credential in $XDG_CONFIG_HOME/satelle/hubs.toml.
type HubSettings struct {
	Hub       string
	CA        string `toml:"ca,omitempty"`
	Auth      string `toml:"auth,omitempty"`
	TokenFile string `toml:"token_file,omitempty"`
	Host      string `toml:"host,omitempty"`
	Timeout   string `toml:"timeout,omitempty"`
}

// AuthLogin is HubSettings.Auth for a checkout joined by sign-in.
const AuthLogin = "login"

// LoadLocal reads the two optional machine files, not the token itself.
func LoadLocal(repo string) (Local, error) {
	var local Local
	var err error
	if local.MemberPaths, err = LoadMemberPaths(repo); err != nil {
		return Local{}, err
	}
	if local.HubSettings, err = LoadHubSettings(repo); err != nil {
		return Local{}, err
	}
	return local, nil
}

// LoadMemberPaths reads the optional members.local.toml on its own, so a
// corrupt hub.local.toml does not hide it.
func LoadMemberPaths(repo string) (MemberPaths, error) {
	var paths MemberPaths
	err := loadOptional(repo, "members.local.toml", &paths)
	if err != nil {
		return MemberPaths{}, err
	}
	return paths, nil
}

// LoadHubSettings reads the optional hub.local.toml on its own, so a
// corrupt members.local.toml does not hide it.
func LoadHubSettings(repo string) (HubSettings, error) {
	var settings HubSettings
	err := loadOptional(repo, "hub.local.toml", &settings)
	if err != nil {
		return HubSettings{}, err
	}
	return settings, nil
}

func loadOptional(repo, name string, dst any) error {
	data, err := os.ReadFile(filepath.Join(repo, ".satelle", name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return decode(name, data, dst)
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
