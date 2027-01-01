package factory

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
	Hidden       = "[hidden]"
	secretLength = 8
)

var secretName = regexp.MustCompile(`(?i)token|secret|key|passw|credential`)

var gitSetting = regexp.MustCompile(`^` + GitKey + `[0-9]+$`)

func looksSecret(name string) bool {
	return secretName.MatchString(name) && !gitSetting.MatchString(name)
}

var Concealed struct {
	sync.Mutex
	Values []string
}

func Conceal(value string) {
	Concealed.Lock()
	defer Concealed.Unlock()
	if value != "" && !slices.Contains(Concealed.Values, value) {
		Concealed.Values = append(Concealed.Values, value)
	}
}

func Withhold(name string) string {
	value := strings.TrimSpace(os.Getenv(name))
	Conceal(value)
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

func (f *Factory) Environ(c Config, keep ...string) []string {
	return append(c.environ(keep...), "PATH="+f.path())
}

func (f *Factory) around(ctx context.Context, c Config, agent Agent) ([]string, error) {
	env := f.Environ(c, agent.SignIn...)
	if !f.Role.Started {
		return env, nil
	}
	agents, err := f.AgentsAt(ctx, c.Source)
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

func (f *Factory) MayUse(c Config, a engine.Action) error {
	where, err := f.Target(a.Item)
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

func (f *Factory) SecretsFor(c Config, a engine.Action) (needs []string) {
	where, err := f.Target(a.Item)
	if err != nil || f.MayUse(c, a) != nil {
		return nil
	}
	for _, name := range append(slices.Clone(a.Secrets), f.secretsBeforePush(a)...) {
		if c.lets(where, name) {
			needs = append(needs, SecretOf(name))
		}
	}
	return needs
}

func (f *Factory) WithoutNeed(ctx context.Context, c Config, a engine.Action, o Offer) (why string, needs []string) {
	target, err := f.Target(a.Item)
	if err != nil {
		return err.Error(), nil
	}
	if needs = o.MissingOf(slices.Concat(RepositoryParts(target), f.SecretsFor(c, a), f.EquipmentFor(ctx, c, a))); len(needs) != 0 {
		why, _ = o.HasNot(needs)
		why = Nobody + why
	}
	return why, needs
}

type UnreadSecret struct {
	name string
	err  error
	tool bool
}

func (u UnreadSecret) Error() string {
	if u.tool {
		return "secret " + u.name + " cannot be used here: " + u.err.Error()
	}
	return "secret " + u.name + " cannot be read: " + u.err.Error()
}

func (u UnreadSecret) Unwrap() error { return u.err }

func (f *Factory) MarksUnread(err error) (why string) {
	var unread UnreadSecret
	if !errors.As(err, &unread) {
		return ""
	}
	f.Able.Fails(SecretOf(unread.name), err)
	if err := f.NoteLacks(); err != nil {
		f.Say("what this machine lacks cannot be written: " + err.Error())
	}
	f.Share.Hurry.Store(true)
	return Veil(err.Error())
}

func (f *Factory) Read(ctx context.Context, name string, s Secret) (string, error) {
	if h := f.Self(); !h.TakesAny() {
		return "", fmt.Errorf("secret %s is not read here: this machine does %s, and only one that does %s or %s is given a secret", name, h.DoesNow(), staff.Lead, staff.Work)
	}
	file, through, err := f.Registered(OfScript, "")
	if err != nil {
		return "", err
	}
	defer EndLeft(file)
	argv := append(through, s.Command)
	within, cancel := context.WithTimeout(ctx, Trying)
	defer cancel()
	cmd := exec.CommandContext(within, argv[0], argv[1:]...)
	cmd.Dir = f.Root
	cmd.Env = append(os.Environ(), "PATH="+f.path(), "SATELLE_SECRET="+name)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return Group{ID: cmd.Process.Pid, kept: true}.signal() }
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
		return "", UnreadSecret{name: name, err: err}
	}
	Conceal(value)
	return value, nil
}

func (f *Factory) ReadWithTools(ctx context.Context, c Config, name string) (string, error) {
	value, err := f.Read(ctx, name, c.Secrets[name])
	if err != nil {
		return "", err
	}
	err = f.lacksToolOf(ctx, name)
	switch {
	case err != nil && ctx.Err() != nil:
		return "", fmt.Errorf("the tools of secret %s were not looked for: %w", name, err)
	case err != nil:
		return "", UnreadSecret{name: name, err: err, tool: true}
	}
	return value, nil
}

func (f *Factory) ReadsAny(ctx context.Context, c Config, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		_, err := f.Read(ctx, name, c.Secrets[name])
		return err == nil
	})
}

func Veil(text string) string {
	for _, s := range secrets() {
		text = strings.ReplaceAll(text, s, Hidden)
	}
	return text
}

func VeiledTexts(texts []string) []string {
	texts = slices.Clone(texts)
	for i := range texts {
		texts[i] = Veil(texts[i])
	}
	return texts
}

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data[1 : len(data)-1])
}

func Veiled(err error) error {
	if err == nil || Veil(err.Error()) == err.Error() {
		return err
	}
	return errors.New(Veil(err.Error()))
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
	Concealed.Lock()
	for _, value := range Concealed.Values {
		add(value)
	}
	Concealed.Unlock()
	for _, e := range os.Environ() {
		name, value, _ := strings.Cut(e, "=")
		if len(value) >= secretLength && looksSecret(name) {
			add(value)
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return all
}
