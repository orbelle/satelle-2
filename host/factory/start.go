package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	StartedFile = "started.json"
	attempts    = 3

	StepSignIn = "sign in"
	StepBring  = "bring the factory"
	StepJoin   = "join"
	StepEquip  = "bring the repositories and the tools"
)

type Start struct {
	Home   string
	Server string
	Key    string
	From   string
	Root   string
	Type   string
	Tags   []string
	CanRun []string

	MaxStories int
}

type Starting struct {
	Step  string
	Fault string `json:",omitempty"`
}

type Begun struct {
	Tools        map[string]string
	Repositories map[string]string
	Type         string   `json:",omitempty"`
	Tags         []string `json:",omitempty"`
	MaxStories   int      `json:",omitempty"`
	CanRun       []string `json:",omitempty"`
}

func startingFile() (string, error) { return client.Folder("start.json") }

func (s Start) startingFile() (string, error) {
	if s.Home != "" {
		return filepath.Join(s.Home, ".config", "satelle", "start.json"), nil
	}
	return startingFile()
}

func StillStarting() (Starting, bool) { return Start{}.Starting() }

func (at Start) Starting() (s Starting, is bool) {
	path, err := at.startingFile()
	if err != nil {
		return s, false
	}
	data, err := os.ReadFile(path)
	return s, err == nil && json.Unmarshal(data, &s) == nil
}

func (s Starting) Keep() error {
	path, err := startingFile()
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return WriteSynced(path, data)
}

func (s Start) Prepare(ctx context.Context, tell func(string)) error {
	for _, step := range []struct {
		name string
		do   func(context.Context) error
	}{{StepSignIn, s.signIn}, {StepBring, s.Bring}, {StepJoin, s.Join}} {
		if err := until(ctx, step.name, step.do, tell); err != nil {
			return err
		}
	}
	if err := (Starting{Step: StepEquip}).Keep(); err != nil {
		return err
	}
	if err := s.Equip(ctx, tell); err != nil {
		return err
	}
	if err := (Pulse{}).Keep(s.PulseFile()); err != nil {
		return err
	}
	path, err := startingFile()
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func until(ctx context.Context, name string, do func(context.Context) error, tell func(string)) error {
	now := Starting{Step: name}
	for {
		if err := now.Keep(); err != nil {
			return err
		}
		err := do(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			tell("start: " + name + ": ready")
			return nil
		}
		now.Fault = Veil(err.Error())
		tell(fmt.Sprintf("start: %s failed, and is tried again in %s: %s", name, Pause, now.Fault))
		if err := now.Keep(); err != nil {
			return err
		}
		Wait(ctx, Pause)
	}
}

func (s Start) signIn(ctx context.Context) error {
	_, err := client.LoginWithKey(ctx, s.Server, s.Key)
	return err
}

func (s Start) Bring(ctx context.Context) error {
	if err := Plain("the factory", s.From); err != nil {
		return err
	}
	return cloned(ctx, s.From, "", s.Root)
}

func cloned(ctx context.Context, from, branch, to string) error {
	if Exists(to) {
		return nil
	}
	part := to + ".part"
	if err := errors.Join(os.RemoveAll(part), os.MkdirAll(filepath.Dir(to), 0o755)); err != nil {
		return err
	}
	args := []string{"clone", "--quiet"}
	if branch != "" {
		args = append(args, "--branch="+branch)
	}
	if _, err := (Tree{Dir: filepath.Dir(to)}).Git(ctx, append(args, "--", from, part)...); err != nil {
		os.RemoveAll(part)
		return err
	}
	return os.Rename(part, to)
}

func (s Start) Join(ctx context.Context) error {
	f, err := Open(s.Root)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.takesUp(ctx, f); err != nil {
		return err
	}
	source, err := f.Source()
	if err != nil {
		return err
	}
	if err := f.HoldCommit(ctx, source); err != nil {
		return err
	}
	_, err = f.Config(ctx)
	return err
}

func (s Start) takesUp(ctx context.Context, f *Factory) error {
	j, err := f.Join(ctx, s.Server, "")
	if err != nil {
		return err
	}
	f.Role.Know(j.Hosts)
	f.Begun.CanRun = s.CanRun
	if can := f.CanRun(cloud.Host{This: true}); len(can.Roles) != 0 && !HandsBack(can) {
		return nil
	}
	return f.HandBack(ctx)
}

func (s Start) Equip(ctx context.Context, tell func(string)) error {
	f, err := Open(s.Root)
	if err != nil {
		return err
	}
	defer f.Close()
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	source, err := f.Source()
	if err != nil {
		return err
	}
	dir, err := f.Substrate(ctx, source)
	if err != nil {
		return err
	}
	tools, err := toolsIn(dir)
	if err != nil {
		return err
	}
	maps.DeleteFunc(tools, func(_ string, t Tool) bool { return len(t.Secrets) != 0 })
	at := f.Runtime("tools")
	if err := os.RemoveAll(at); err != nil {
		return err
	}
	if err := os.Setenv("PATH", filepath.Join(at, "bin")+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		return err
	}
	b := Begun{Tools: map[string]string{}, Repositories: map[string]string{}, Type: s.Type, Tags: s.Tags, MaxStories: s.MaxStories, CanRun: s.CanRun}
	for name := range c.Repositories {
		b.Repositories[name] = "it was not brought yet"
	}
	for name := range tools {
		b.Tools[name] = "it was not installed yet"
	}
	for i := range attempts {
		all := b.look("repository", b.Repositories, tell, func(name string) error {
			r := c.Repositories[name]
			if r.URL == "" && !Exists(r.Path) {
				return fmt.Errorf("%s is not there, and %s does not say with repositories.%s.url where it comes from", r.Path, ConfigFile, name)
			}
			return cloned(ctx, r.URL, r.Branch, r.Path)
		})
		all = b.look("tool", b.Tools, tell, func(name string) error { return tools[name].Install(ctx, name, at) }) && all
		if all || i == attempts-1 {
			break
		}
		Wait(ctx, Again)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return WriteSynced(f.Runtime(StartedFile), data)
}

func (b Begun) look(what string, of map[string]string, tell func(string), do func(name string) error) (all bool) {
	all = true
	for _, name := range slices.Sorted(maps.Keys(of)) {
		if of[name] == "" {
			continue
		}
		said := "start: " + what + " " + name + ": ready"
		of[name] = ""
		if err := do(name); err != nil {
			of[name], all = Veil(err.Error()), false
			said = "start: " + what + " " + name + " failed: " + of[name]
		}
		tell(said)
	}
	return all
}

func (f *Factory) started() (b Begun, started bool, err error) {
	data, err := os.ReadFile(f.Runtime(StartedFile))
	if errors.Is(err, os.ErrNotExist) {
		return b, false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &b)
	}
	return b, true, err
}
