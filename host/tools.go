package host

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
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const toolsFile = "tools.toml"

var sum256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Tool struct {
	Version string
	URL     string
	SHA256  string
	Bin     []string
	Check   []string
}

func toolsIn(dir string) (map[string]Tool, error) {
	var file struct{ Tools map[string]Tool }
	path := filepath.Join(dir, toolsFile)
	if !exists(path) {
		return nil, nil
	}
	if err := decode(path, &file); err != nil {
		return nil, err
	}
	for name, t := range file.Tools {
		if err := t.fault(name); err != nil {
			return nil, fmt.Errorf("%s: tools.%s%w", toolsFile, name, err)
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
	}
	if err := plain("the tool", t.URL); err != nil {
		return fmt.Errorf(".url: %w", err)
	}
	return nil
}

func toolOf(name, version string) string { return ofTool + name + " " + version }

func usersOf(program string, agents map[string]Agent) (names []string) {
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if agents[name].Program == program {
			names = append(names, name)
		}
	}
	return names
}

func (f *Factory) toolsDir() string { return filepath.Join(f.Root, folder, "runtime", "tools") }

func (f *Factory) path() string {
	bin, path := filepath.Join(f.toolsDir(), "bin"), os.Getenv("PATH")
	if first, _, _ := strings.Cut(path, string(os.PathListSeparator)); first == bin || !exists(bin) {
		return path
	}
	return bin + string(os.PathListSeparator) + path
}

func (f *Factory) finds(program string) (string, error) {
	if at, err := exec.LookPath(filepath.Join(f.toolsDir(), "bin", program)); err == nil {
		return at, nil
	}
	return exec.LookPath(program)
}

func (f *Factory) toolsAt(ctx context.Context, commit string) (map[string]Tool, error) {
	dir, err := f.substrate(ctx, commit)
	if err != nil {
		return nil, err
	}
	return toolsIn(dir)
}

func (f *Factory) toolNeeds(ctx context.Context, a engine.Action) (needs []string, err error) {
	if a.Agent != "" && len(a.Commands) == 0 {
		return nil, nil
	}
	source, err := f.source()
	if err != nil {
		return nil, err
	}
	tools, err := f.toolsAt(ctx, source)
	if err != nil || len(tools) == 0 {
		return nil, err
	}
	agents, err := f.agentsAt(ctx, source)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if usersOf(name, agents) == nil {
			needs = append(needs, toolOf(name, tools[name].Version))
		}
	}
	return needs, nil
}

func (t Tool) program(name string) string {
	if len(t.Bin) != 0 {
		return filepath.Base(t.Bin[0])
	}
	return name
}

func (f *Factory) toolFault(ctx context.Context, name string, t Tool) (at string, err error) {
	program := t.program(name)
	if at, err = f.finds(program); err != nil {
		return "", fmt.Errorf("%s is not on the PATH", program)
	}
	if err := t.answers(ctx, at, f.path()); err != nil {
		return at, fmt.Errorf("%s is not the right one: %w", at, err)
	}
	return at, nil
}

func (f *Factory) mendsTool(name string, t Tool) string {
	if f.role.started {
		return "start this machine again, which installs " + name + " " + t.Version
	}
	const way = "run satelle worker MACHINE --tools on a machine that reaches it by ssh"
	if at, err := f.finds(t.program(name)); err == nil && filepath.Dir(at) == filepath.Join(f.toolsDir(), "bin") {
		return way
	}
	return fmt.Sprintf("install %s %s from %s on the PATH of its login shell, or %s", name, t.Version, t.URL, way)
}

func (t Tool) install(ctx context.Context, name, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, fetching)
	defer cancel()
	own, bin := filepath.Join(dir, name, t.SHA256[:12]), filepath.Join(dir, "bin")
	if err := errors.Join(os.RemoveAll(own), os.MkdirAll(own, 0o755), os.MkdirAll(bin, 0o755)); err != nil {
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
			return fmt.Errorf("%s cannot be unpacked: %w: %s", t.URL, err, short(string(out)))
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
	}
	return nil
}

func (t Tool) fetch(ctx context.Context, path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	err = download(ctx, t.URL, io.MultiWriter(file, hash))
	if got := fmt.Sprintf("%x", hash.Sum(nil)); err == nil && got != t.SHA256 {
		err = fmt.Errorf("the sha256 of %s is %s, and %s says %s", t.URL, got, toolsFile, t.SHA256)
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
	ctx, cancel := context.WithTimeout(ctx, trying)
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
		return fmt.Errorf("%s ended with %w: %s", asked, err, short(string(out)))
	}
	if !strings.Contains(string(out), t.Version) {
		return fmt.Errorf("%s does not say %s: %s", asked, t.Version, short(string(out)))
	}
	return nil
}
