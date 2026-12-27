package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	hidden       = "[hidden]"
	secretLength = 8
)

var secretName = regexp.MustCompile(`(?i)token|secret|key|passw|credential`)

var gitSetting = regexp.MustCompile(`^` + gitKey + `[0-9]+$`)

func looksSecret(name string) bool {
	return secretName.MatchString(name) && !gitSetting.MatchString(name)
}

var concealed struct {
	sync.Mutex
	values []string
}

func conceal(value string) {
	concealed.Lock()
	defer concealed.Unlock()
	if value != "" && !slices.Contains(concealed.values, value) {
		concealed.values = append(concealed.values, value)
	}
}

func Withhold(name string) string {
	value := strings.TrimSpace(os.Getenv(name))
	conceal(value)
	os.Unsetenv(name)
	return value
}

func (c Config) environ(keep ...string) []string {
	return slices.DeleteFunc(os.Environ(), func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		_, named := c.Secrets[name]
		return len(c.Secrets) != 0 && !slices.Contains(keep, name) && (named || looksSecret(name))
	})
}

func (f *Factory) environ(c Config, keep ...string) []string {
	return append(c.environ(keep...), "PATH="+f.path())
}

func (f *Factory) around(ctx context.Context, c Config, agent Agent) ([]string, error) {
	env := f.environ(c, agent.SignIn...)
	if !f.role.started {
		return env, nil
	}
	agents, err := f.agentsAt(ctx, c.source)
	if err != nil {
		return nil, err
	}
	named := map[string]bool{}
	for _, a := range agents {
		for _, name := range a.SignIn {
			named[name] = true
		}
	}
	return slices.DeleteFunc(env, func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		return !slices.Contains(agent.SignIn, name) && (named[name] || looksSecret(name))
	}), nil
}

func (f *Factory) mayUse(c Config, a engine.Action) error {
	where, err := f.target(a.Item)
	if err != nil {
		return err
	}
	for _, name := range a.Secrets {
		if _, ok := c.Secrets[name]; !ok || !slices.Contains(c.Repositories[where].Secrets, name) {
			return fmt.Errorf("the work of repository %q may not use secret %s", where, name)
		}
	}
	return nil
}

func (f *Factory) read(ctx context.Context, name string, s Secret) (string, error) {
	if h := f.self(); !h.TakesAny() {
		return "", fmt.Errorf("secret %s is not read here: this machine does %s, and only one that does %s or %s is given a secret", name, h.DoesNow(), staff.Lead, staff.Work)
	}
	file, through, err := f.registered(ofScript, "")
	if err != nil {
		return "", err
	}
	defer ended(file)
	argv := append(through, s.Command)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = f.Root
	cmd.Env = append(os.Environ(), "PATH="+f.path(), "SATELLE_SECRET="+name)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return group{id: cmd.Process.Pid, kept: true}.signal() }
	out, err := cmd.Output()
	value := strings.TrimRight(string(out), "\r\n")
	if err != nil {
		return "", fmt.Errorf("secret %s cannot be read: %s ended with %w", name, filepath.Base(s.Command), err)
	}
	if value == "" {
		return "", fmt.Errorf("secret %s cannot be read: %s printed nothing", name, filepath.Base(s.Command))
	}
	conceal(value)
	return value, nil
}

func veil(text string) string {
	for _, s := range secrets() {
		text = strings.ReplaceAll(text, s, hidden)
	}
	return text
}

func veiled(texts []string) []string {
	texts = slices.Clone(texts)
	for i := range texts {
		texts[i] = veil(texts[i])
	}
	return texts
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data[1 : len(data)-1])
}

func Veiled(err error) error {
	if err == nil || veil(err.Error()) == err.Error() {
		return err
	}
	return errors.New(veil(err.Error()))
}

func secrets() (all []string) {
	add := func(value string) {
		all = append(all, value, quoted(value))
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= secretLength {
				all = append(all, line, quoted(line))
			}
		}
	}
	concealed.Lock()
	for _, value := range concealed.values {
		add(value)
	}
	concealed.Unlock()
	for _, e := range os.Environ() {
		name, value, _ := strings.Cut(e, "=")
		if len(value) >= secretLength && looksSecret(name) {
			add(value)
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return all
}
