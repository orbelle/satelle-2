package host

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	startedFile = "started.json"
	attempts    = 3

	stepSignIn = "sign in"
	stepBring  = "bring the factory"
	stepJoin   = "join"
	stepEquip  = "bring the repositories and the tools"
)

type Start struct {
	Server string
	Key    string
	Pass   string
	Remote string
	From   string
	Root   string
	Lead   bool
	Type   string
	CanRun []string
}

type Starting struct {
	Step  string
	Fault string `json:",omitempty"`
}

type begun struct {
	Tools        map[string]string
	Repositories map[string]string
	Type         string   `json:",omitempty"`
	CanRun       []string `json:",omitempty"`
}

func startingFile() (string, error) { return client.Folder("start.json") }

func StillStarting() (s Starting, is bool) {
	path, err := startingFile()
	if err != nil {
		return s, false
	}
	data, err := os.ReadFile(path)
	return s, err == nil && json.Unmarshal(data, &s) == nil
}

func (s Starting) keep() error {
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
	return writeSynced(path, data)
}

func (s Start) Prepare(ctx context.Context, tell func(string)) error {
	for _, step := range []struct {
		name string
		do   func(context.Context) error
	}{{stepSignIn, s.signIn}, {stepBring, s.bring}, {stepJoin, s.join}} {
		if err := until(ctx, step.name, step.do, tell); err != nil {
			return err
		}
	}
	if err := (Starting{Step: stepEquip}).keep(); err != nil {
		return err
	}
	if err := s.equip(ctx, tell); err != nil {
		return err
	}
	if err := (pulse{}).keep(s.pulseFile()); err != nil {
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
		if err := now.keep(); err != nil {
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
		now.Fault = veil(err.Error())
		tell(fmt.Sprintf("start: %s failed, and is tried again in %s: %s", name, pause, now.Fault))
		if err := now.keep(); err != nil {
			return err
		}
		wait(ctx, pause)
	}
}

func (s Start) signIn(ctx context.Context) error {
	if s.Key != "" {
		_, err := client.LoginWithKey(ctx, s.Server, s.Key)
		return err
	}
	_, err := client.LoginWithPass(ctx, s.Server, s.Pass, s.Remote)
	return err
}

func ReadPass(ctx context.Context, in io.Reader) (string, error) {
	type read struct {
		pass string
		err  error
	}
	done := make(chan read, 1)
	go func() {
		lines := bufio.NewScanner(in)
		for lines.Scan() {
			if pass := strings.TrimSpace(lines.Text()); pass != "" {
				conceal(pass)
				done <- read{pass: pass}
				return
			}
		}
		done <- read{err: lines.Err()}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-done:
		return r.pass, r.err
	}
}

func (s Start) bring(ctx context.Context) error {
	if err := plain("the factory", s.From); err != nil {
		return err
	}
	err := cloned(ctx, s.From, "", s.Root)
	if err == nil {
		return nil
	}
	if why := tokenRefused(err.Error(), false); why != "" {
		return errors.Join(err, s.tellsRefused(ctx, why))
	}
	return err
}

func cloned(ctx context.Context, from, branch, to string) error {
	if exists(to) {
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
	if _, err := (tree{dir: filepath.Dir(to)}).git(ctx, append(args, "--", from, part)...); err != nil {
		os.RemoveAll(part)
		return err
	}
	return os.Rename(part, to)
}

func (s Start) join(ctx context.Context) error {
	f, err := Open(s.Root)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := s.takesUp(ctx, f); err != nil {
		return err
	}
	source, err := f.source()
	if err != nil {
		return err
	}
	if err := f.hold(ctx, source); err != nil {
		return err
	}
	_, err = f.Config(ctx)
	return err
}

func (s Start) takesUp(ctx context.Context, f *Factory) error {
	signed, err := client.Which(s.Server)
	if err != nil {
		return err
	}
	does := ""
	if s.Lead {
		does = staff.Lead
	}
	if s.Lead && signed.Work {
		return errors.New("this sign-in is only for work and cannot lead: SATELLE_DOES=lead needs a key of a person with the right manage, made without --work")
	}
	j, err := f.Join(ctx, s.Server, does)
	if err != nil {
		return err
	}
	f.role.know(j.Hosts)
	f.begun.CanRun = s.CanRun
	leads := s.Lead
	if can := f.canRun(cloud.Host{This: true}); len(can.Roles) != 0 {
		leads = !signed.Work && !can.handsBack()
	}
	if leads {
		return nil
	}
	return f.HandBack(ctx)
}

func (s Start) equip(ctx context.Context, tell func(string)) error {
	f, err := Open(s.Root)
	if err != nil {
		return err
	}
	defer f.Close()
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	source, err := f.source()
	if err != nil {
		return err
	}
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return err
	}
	tools, err := toolsIn(dir)
	if err != nil {
		return err
	}
	at := f.runtime("tools")
	if err := os.RemoveAll(at); err != nil {
		return err
	}
	if err := os.Setenv("PATH", filepath.Join(at, "bin")+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		return err
	}
	b := begun{Tools: map[string]string{}, Repositories: map[string]string{}, Type: s.Type, CanRun: s.CanRun}
	for name := range c.Repositories {
		b.Repositories[name] = "it was not brought yet"
	}
	for name := range tools {
		b.Tools[name] = "it was not installed yet"
	}
	for i := range attempts {
		all := b.look("repository", b.Repositories, tell, func(name string) error {
			r := c.Repositories[name]
			if r.URL == "" && !exists(r.Path) {
				return fmt.Errorf("%s is not there, and %s does not say with repositories.%s.url where it comes from", r.Path, configFile, name)
			}
			return cloned(ctx, r.URL, r.Branch, r.Path)
		})
		all = b.look("tool", b.Tools, tell, func(name string) error { return tools[name].install(ctx, name, at) }) && all
		if all || i == attempts-1 {
			break
		}
		wait(ctx, again)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return writeSynced(f.runtime(startedFile), data)
}

func (b begun) look(what string, of map[string]string, tell func(string), do func(name string) error) (all bool) {
	all = true
	for _, name := range slices.Sorted(maps.Keys(of)) {
		if of[name] == "" {
			continue
		}
		said := "start: " + what + " " + name + ": ready"
		of[name] = ""
		if err := do(name); err != nil {
			of[name], all = veil(err.Error()), false
			said = "start: " + what + " " + name + " failed: " + of[name]
		}
		tell(said)
	}
	return all
}

func (f *Factory) started() (b begun, started bool, err error) {
	data, err := os.ReadFile(f.runtime(startedFile))
	if errors.Is(err, os.ErrNotExist) {
		return b, false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &b)
	}
	return b, true, err
}
