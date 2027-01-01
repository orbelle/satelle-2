package factory

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	ToolsFile  = "tools.toml"
	systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
)

var sum256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Tool struct {
	Version string
	URL     string
	SHA256  string
	Bin     []string
	Check   []string
	Secrets []string

	Repositories []string
	Workflows    []string
}

func toolsIn(dir string) (map[string]Tool, error) {
	var file struct{ Tools map[string]Tool }
	path := filepath.Join(dir, ToolsFile)
	if !Exists(path) {
		return nil, nil
	}
	if err := Decode(path, &file); err != nil {
		return nil, err
	}
	for name, t := range file.Tools {
		if err := t.fault(name); err != nil {
			return nil, fmt.Errorf("%s: tools.%s%w", ToolsFile, name, err)
		}
	}
	return file.Tools, nil
}

func (t Tool) fault(name string) error {
	switch {
	case !filepath.IsLocal(name) || filepath.Base(name) != name || name == ".":
		return errors.New(" is no name of a file")
	case t.Version == "":
		return errors.New(".version is missing")
	case !strings.HasPrefix(t.URL, "https://"):
		return errors.New(".url is not an https address")
	case !sum256.MatchString(t.SHA256):
		return errors.New(".sha256 is not the 64 hex digits of a sha256")
	case slices.ContainsFunc(t.Bin, func(at string) bool { return !filepath.IsLocal(at) || filepath.Clean(at) == "." }):
		return errors.New(".bin names a program outside its archive")
	case t.Secrets != nil && len(t.Secrets) == 0:
		return errors.New(".secrets is empty")
	case t.Repositories != nil && len(t.Repositories) == 0:
		return errors.New(".repositories is empty")
	case t.Workflows != nil && len(t.Workflows) == 0:
		return errors.New(".workflows is empty")
	case slices.Contains(t.Repositories, ""):
		return errors.New(".repositories holds an empty name")
	case slices.Contains(t.Workflows, ""):
		return errors.New(".workflows holds an empty name")
	case len(t.Secrets) != 0 && t.Scoped():
		return errors.New(" has secrets beside repositories or workflows, and only one of the two can say what needs it")
	}
	if err := Plain("the tool", t.URL); err != nil {
		return fmt.Errorf(".url: %w", err)
	}
	return nil
}

func (t Tool) Scoped() bool { return len(t.Repositories)+len(t.Workflows) != 0 }

func (t Tool) Everywhere() bool { return len(t.Secrets) == 0 && !t.Scoped() }

func (t Tool) scope() string {
	var of []string
	for _, name := range t.Repositories {
		of = append(of, "repository "+name)
	}
	for _, name := range t.Workflows {
		of = append(of, "workflow "+name)
	}
	return strings.Join(of, " and ")
}

func ToolOf(name, version string) string { return OfTool + name + " " + version }

func UsersOf(program string, agents map[string]Agent) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if agents[name].Program == program {
			names = append(names, name)
		}
	}
	return names
}

func (f *Factory) ToolsDir() string { return filepath.Join(f.Root, Folder, "runtime", "tools") }

func (f *Factory) path() string {
	bin, path := filepath.Join(f.ToolsDir(), "bin"), os.Getenv("PATH")
	if first, _, _ := strings.Cut(path, string(os.PathListSeparator)); first == bin || !Exists(bin) {
		return path
	}
	return bin + string(os.PathListSeparator) + path
}

func (f *Factory) Finds(program string) (string, error) {
	if at, err := exec.LookPath(filepath.Join(f.ToolsDir(), "bin", program)); err == nil {
		return at, nil
	}
	return exec.LookPath(program)
}

func (f *Factory) ToolsAt(ctx context.Context, commit string) (map[string]Tool, error) {
	dir, err := f.Substrate(ctx, commit)
	if err != nil {
		return nil, err
	}
	return f.tooled.read(dir, toolsIn, ToolsFile)
}

func (f *Factory) ToolsFor(ctx context.Context, c Config, a engine.Action) (needs []string) {
	where, err := f.Target(a.Item)
	if err != nil {
		return nil
	}
	tools, err := f.ToolsAt(ctx, c.Source)
	if err != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if t := tools[name]; slices.Contains(t.Repositories, where) || slices.Contains(t.Workflows, a.Workflow) {
			needs = append(needs, ToolOf(name, t.Version))
		}
	}
	return needs
}

func (t Tool) Program(name string) string {
	if len(t.Bin) != 0 {
		return filepath.Base(t.Bin[0])
	}
	return name
}

func (t Tool) Gone(name, fault string) bool { return strings.HasPrefix(fault, t.Program(name)+offPath) }

func (f *Factory) ToolFault(ctx context.Context, name string, t Tool) (at string, err error) {
	defer func() {
		if err != nil && t.Scoped() {
			err = fmt.Errorf("%w; it is for %s", err, t.scope())
		}
	}()
	program := t.Program(name)
	if at, err = f.Finds(program); err != nil {
		return "", errors.New(program + offPath)
	}
	if err := t.answers(ctx, at, f.path()); err != nil {
		return at, fmt.Errorf("%s is not the right one: %w", at, err)
	}
	return at, nil
}

func (f *Factory) mendsTool(name string, t Tool) string {
	if f.Role.Started {
		return "this machine installs " + name + " " + t.Version + " by itself while satelle serve runs"
	}
	const way = "run satelle machine tools in the folder of this factory on that machine"
	if at, err := f.Finds(t.Program(name)); err == nil && filepath.Dir(at) == filepath.Join(f.ToolsDir(), "bin") {
		return way
	}
	return fmt.Sprintf("install %s %s from %s on the PATH of its login shell, or %s", name, t.Version, t.URL, way)
}

func (f *Factory) LacksTool(ctx context.Context, name string, t Tool) error {
	_, err := f.ToolFault(ctx, name, t)
	if err == nil {
		return nil
	}
	if why := f.notInstalled(name, t); why != "" {
		err = fmt.Errorf("%w; the last attempt to install it failed: %s", err, why)
	}
	return fmt.Errorf("%w; %s", err, f.mendsTool(name, t))
}

func (f *Factory) lacksToolOf(ctx context.Context, secret string) error {
	source, err := f.Source()
	if err != nil {
		return err
	}
	tools, err := f.ToolsAt(ctx, source)
	if err != nil {
		return err
	}
	var faults []string
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if !slices.Contains(t.Secrets, secret) {
			continue
		}
		if err := f.LacksTool(ctx, name, t); err != nil {
			faults = append(faults, ToolOf(name, t.Version)+": "+err.Error())
		}
	}
	if len(faults) != 0 {
		return errors.New(strings.Join(faults, "; "))
	}
	return nil
}

type fit struct {
	tool  Tool
	why   string
	next  time.Time
	pause time.Duration
}

type Fits struct {
	mu sync.Mutex
	of map[string]fit
}

func (s *Fits) last(name string) (last fit, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, known = s.of[name]
	return last, known
}

func (s *Fits) Due(name string, t Tool, missing bool, now time.Time) bool {
	last, known := s.last(name)
	return !known || !reflect.DeepEqual(last.tool, t) || (missing || last.why != "") && !now.Before(last.next)
}

func (s *Fits) Tried(name string, t Tool, err error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := fit{tool: t, next: now.Add(Again)}
	if err != nil {
		if last := s.of[name]; reflect.DeepEqual(last.tool, t) {
			next.pause = last.pause
		}
		next.why, next.pause = Veil(err.Error()), Longer(next.pause)
		next.next = now.Add(next.pause)
	}
	if s.of == nil {
		s.of = map[string]fit{}
	}
	s.of[name] = next
}

func (s *Fits) keepOnly(tools map[string]Tool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.of, func(name string, _ fit) bool { _, listed := tools[name]; return !listed })
}

func (f *Factory) lastFailure(name string) string {
	if last, known := f.fits.last(name); known {
		return last.why
	}
	return f.Begun.Tools[name]
}

func (f *Factory) notInstalled(name string, t Tool) string {
	if last, known := f.fits.last(name); known && !reflect.DeepEqual(last.tool, t) {
		return ""
	}
	return f.lastFailure(name)
}

func (f *Factory) Equips(ctx context.Context, tell func(string), beside func(func())) {
	if !f.Role.Started {
		return
	}
	source, err := f.Source()
	if err != nil || f.LacksAt(ctx, source) != nil {
		return
	}
	tools, err := f.ToolsAt(ctx, source)
	if err != nil {
		return
	}
	agents, err := f.AgentsAt(ctx, source)
	if err != nil {
		return
	}
	f.fits.keepOnly(tools)
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		need := ToolOf(name, t.Version)
		missing := f.Able.Misses(need)
		if len(t.Secrets) != 0 {
			if !f.Able.reads(t.Secrets) {
				continue
			}
			missing = f.Able.lacksToolFor(t.Secrets)
		}
		if !f.fits.Due(name, t, missing, time.Now()) {
			continue
		}
		var err error
		_, fault := f.ToolFault(ctx, name, t)
		if fault != nil && ctx.Err() == nil {
			err = t.Install(ctx, name, f.ToolsDir())
		}
		if ctx.Err() != nil {
			return
		}
		f.fits.Tried(name, t, err, time.Now())
		switch {
		case err != nil:
			tell(need + ": not installed, and it is tried again: " + err.Error())
		case fault != nil:
			f.Able.Forget(need)
			for _, secret := range t.Secrets {
				f.Able.Forget(SecretOf(secret))
			}
			for _, user := range UsersOf(t.Program(name), agents) {
				beside(func() {
					defer f.OnlyAsker(user)()
					f.Able.Forget(AgentOf(user))
				})
			}
			tell(need + ": installed")
		}
	}
}

func (f *Factory) InstallTools(ctx context.Context, say, tell func(string)) error {
	source, err := f.Source()
	if err != nil {
		return err
	}
	tools, err := f.ToolsAt(ctx, source)
	if err != nil {
		return err
	}
	c, err := f.ConfigAt(ctx, source)
	if err != nil {
		return err
	}
	if len(tools) == 0 {
		say("this factory lists no tool in " + ToolsFile)
		return nil
	}
	own := os.Getenv("PATH")
	defer os.Setenv("PATH", own)
	paths := []string{own}
	if path, _, err := LoginEnvironment(ctx, systemPath); err != nil {
		tell(err.Error() + "; the tools are looked for only on the PATH of this command")
	} else if path != own {
		paths = append(paths, path)
	}
	var failed []string
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		said, err := f.installsHere(ctx, c, name, t, paths)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			said = "failed: " + err.Error()
			failed = append(failed, name)
		}
		say(strings.Join(strings.Fields(Veil(ToolOf(name, t.Version)+": "+said)), " "))
	}
	if len(failed) != 0 {
		return errors.New("this machine still lacks " + strings.Join(failed, ", ") + " as " + ToolsFile + " has it")
	}
	return nil
}

func (f *Factory) installsHere(ctx context.Context, c Config, name string, t Tool, paths []string) (said string, err error) {
	said = "not needed: this machine reads none of its secrets"
	installed := false
	for _, path := range paths {
		if err := os.Setenv("PATH", path); err != nil {
			return "", err
		}
		if len(t.Secrets) != 0 && !f.ReadsAny(ctx, c, t.Secrets) {
			continue
		}
		at, err := f.ToolFault(ctx, name, t)
		if err != nil && !installed {
			err = t.Install(ctx, name, f.ToolsDir())
			at, installed = filepath.Join(f.ToolsDir(), "bin", t.Program(name)), true
		}
		if err != nil {
			return "", err
		}
		said = "right already: " + at
		if installed {
			said = "installed: " + at
		}
	}
	return said, nil
}

func (t Tool) Install(ctx context.Context, name, dir string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, Fetching)
	defer cancel()
	all, bin := filepath.Join(dir, name), filepath.Join(dir, "bin")
	if err := errors.Join(os.MkdirAll(all, 0o755), os.MkdirAll(bin, 0o755)); err != nil {
		return err
	}
	own, err := os.MkdirTemp(all, t.SHA256[:12]+"-")
	if err != nil {
		return err
	}
	linked := false
	defer func() {
		if err != nil && !linked {
			os.RemoveAll(own)
		}
	}()
	if err := os.Chmod(own, 0o755); err != nil {
		return err
	}
	file := filepath.Join(own, name)
	if len(t.Bin) != 0 {
		file = own + ".part"
	}
	if err := t.fetch(ctx, file); err != nil {
		return err
	}
	programs := []string{file}
	if len(t.Bin) != 0 {
		defer os.Remove(file)
		if out, err := exec.CommandContext(ctx, "tar", "-xf", file, "-C", own).CombinedOutput(); err != nil {
			return fmt.Errorf("%s cannot be unpacked: %w: %s", t.URL, err, Short(string(out)))
		}
		programs = nil
		for _, at := range t.Bin {
			programs = append(programs, filepath.Join(own, at))
		}
	}
	for _, program := range programs {
		if info, err := os.Stat(program); err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			return fmt.Errorf("%s holds no program %s", t.URL, strings.TrimPrefix(program, own+"/"))
		}
	}
	if err := t.answers(ctx, programs[0], bin+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		return err
	}
	for _, program := range programs {
		link := filepath.Join(bin, filepath.Base(program))
		part := link + ".part"
		if err := errors.Join(os.RemoveAll(part), os.Symlink(program, part)); err != nil {
			return err
		}
		if err := os.Rename(part, link); err != nil {
			return err
		}
		linked = true
	}
	return nil
}

func (t Tool) fetch(ctx context.Context, path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	err = Download(ctx, t.URL, io.MultiWriter(file, hash))
	if got := fmt.Sprintf("%x", hash.Sum(nil)); err == nil && got != t.SHA256 {
		err = fmt.Errorf("the sha256 of %s is %s, and %s says %s", t.URL, got, ToolsFile, t.SHA256)
	}
	if err == nil {
		err = file.Chmod(0o755)
	}
	if err := errors.Join(err, file.Close()); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func (t Tool) answers(ctx context.Context, program, path string) error {
	ctx, cancel := context.WithTimeout(ctx, Trying)
	defer cancel()
	check := t.Check
	if check == nil {
		check = []string{"--version"}
	}
	cmd := exec.CommandContext(ctx, program, check...)
	cmd.Dir = filepath.Dir(program)
	cmd.Env = []string{"PATH=" + path, "HOME=" + os.Getenv("HOME")}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	asked := strings.Join(append([]string{filepath.Base(program)}, check...), " ")
	if err != nil {
		return fmt.Errorf("%s ended with %w: %s", asked, err, Short(string(out)))
	}
	if !strings.Contains(string(out), t.Version) {
		return fmt.Errorf("%s does not say %s: %s", asked, t.Version, Short(string(out)))
	}
	return nil
}
