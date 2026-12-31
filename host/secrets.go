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
		if !c.lets(where, name) {
			return fmt.Errorf("the work of repository %q may not use secret %s", where, name)
		}
	}
	return nil
}

func (c Config) lets(repository, name string) bool {
	_, ok := c.Secrets[name]
	return ok && slices.Contains(c.Repositories[repository].Secrets, name)
}

func (f *Factory) secretsFor(c Config, a engine.Action) (needs []string) {
	where, err := f.target(a.Item)
	if err != nil || f.mayUse(c, a) != nil {
		return nil
	}
	for _, name := range append(slices.Clone(a.Secrets), f.secretsBeforePush(a)...) {
		if c.lets(where, name) {
			needs = append(needs, secretOf(name))
		}
	}
	return needs
}

func (f *Factory) withoutNeed(ctx context.Context, c Config, a engine.Action, o offer) (why string, needs []string) {
	target, err := f.target(a.Item)
	if err != nil {
		return err.Error(), nil
	}
	if needs = o.missing(slices.Concat(f.repositoryNeeds(o, a, target), f.secretsFor(c, a), f.equipmentFor(ctx, c, a))); len(needs) != 0 {
		why, _ = o.hasNot(needs)
		why = nobody + why
	}
	return why, needs
}

type unreadSecret struct {
	name string
	err  error
	tool bool
}

func (u unreadSecret) Error() string {
	if u.tool {
		return "secret " + u.name + " cannot be used here: " + u.err.Error()
	}
	return "secret " + u.name + " cannot be read: " + u.err.Error()
}

func (u unreadSecret) Unwrap() error { return u.err }

func (f *Factory) marksUnread(err error) (why string) {
	var unread unreadSecret
	if !errors.As(err, &unread) {
		return ""
	}
	f.able.fails(secretOf(unread.name), err)
	if err := f.noteLacks(); err != nil {
		f.tell("what this machine lacks cannot be written: " + err.Error())
	}
	f.share.hurry.Store(true)
	return veil(err.Error())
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
	within, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	cmd := exec.CommandContext(within, argv[0], argv[1:]...)
	cmd.Dir = f.Root
	cmd.Env = append(os.Environ(), "PATH="+f.path(), "SATELLE_SECRET="+name)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return group{id: cmd.Process.Pid, kept: true}.signal() }
	out, err := cmd.Output()
	value := strings.TrimRight(string(out), "\r\n")
	if err != nil {
		err = fmt.Errorf("%s ended with %w", filepath.Base(s.Command), err)
	} else if value == "" {
		err = fmt.Errorf("%s printed nothing", filepath.Base(s.Command))
	}
	if err != nil && ctx.Err() != nil {
		return "", fmt.Errorf("secret %s was not read: %w", name, err)
	}
	if err != nil {
		return "", unreadSecret{name: name, err: err}
	}
	conceal(value)
	return value, nil
}

func (f *Factory) readWithTools(ctx context.Context, c Config, name string) (string, error) {
	value, err := f.read(ctx, name, c.Secrets[name])
	if err != nil {
		return "", err
	}
	err = f.lacksToolOf(ctx, name)
	switch {
	case err != nil && ctx.Err() != nil:
		return "", fmt.Errorf("the tools of secret %s were not looked for: %w", name, err)
	case err != nil:
		return "", unreadSecret{name: name, err: err, tool: true}
	}
	return value, nil
}

func (f *Factory) readsAny(ctx context.Context, c Config, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		_, err := f.read(ctx, name, c.Secrets[name])
		return err == nil
	})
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
