package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	stopping = 90 * time.Second
	pending  = ".pending"
)

type system interface {
	define(ctx context.Context, program string) (path, text string, err error)
	program(text string) string
	weigh(text, was, way string) (string, error)
	reload(ctx context.Context) error
	state(ctx context.Context) (enabled, runs bool, err error)
	enable(ctx context.Context) error
	start(ctx context.Context, anew bool) error
	remove(ctx context.Context) error
	boot(ctx context.Context) (lacks error, fix string)
	within(command string) string
}

func systemOf(goos string) system {
	if goos == "darwin" {
		return launchd{}
	}
	return systemd{}
}

func ofSystem(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, stopping+answering)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out, fault bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &fault
	err := cmd.Run()
	if err != nil {
		err = fmt.Errorf("%s: %s", strings.Join(append([]string{name}, args...), " "), cmp.Or(strings.TrimSpace(fault.String()), err.Error()))
	}
	return strings.TrimSpace(out.String()), err
}

func environment() [][2]string {
	env := [][2]string{{"SHELL", loginShell()}}
	if set := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(set) {
		env = append(env, [2]string{"XDG_CONFIG_HOME", set})
	}
	return env
}

const unit = "satelle.service"

type systemd struct{}

func (s systemd) define(ctx context.Context, program string) (path, text string, err error) {
	home, err := os.UserHomeDir()
	units := filepath.Join(home, ".config", "systemd", "user")
	if set := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(set) {
		if set = filepath.Join(set, "systemd", "user"); err != nil || !s.onlyLooksIn(ctx, units, set) {
			units, err = set, nil
		}
	}
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)
	var env strings.Builder
	for _, e := range environment() {
		fmt.Fprintf(&env, "Environment=\"%s=%s\"\n", e[0], quote.Replace(e[1]))
	}
	return filepath.Join(units, unit), fmt.Sprintf(`[Unit]
Description=Satelle works for the factories of this machine
StartLimitIntervalSec=0

[Service]
%sExecStart="%s" service run
Restart=always
RestartSec=5
TimeoutStopSec=%d
KillMode=mixed
%s
[Install]
WantedBy=default.target
`, env.String(), quote.Replace(program), int(stopping.Seconds()), gives), err
}

func (systemd) program(text string) string {
	for line := range strings.Lines(text) {
		quoted, starts := strings.CutPrefix(strings.TrimSpace(line), `ExecStart="`)
		if quoted, whole := strings.CutSuffix(quoted, `" service run`); starts && whole {
			return strings.NewReplacer(`\\`, `\`, `\"`, `"`, `%%`, `%`).Replace(quoted)
		}
	}
	return ""
}

func (s systemd) onlyLooksIn(ctx context.Context, units, set string) bool {
	paths, err := s.run(ctx, "show", "--property=UnitPath", "--value")
	looks := func(dir string) bool { return strings.Contains(" "+paths+" ", " "+dir+" ") }
	return err == nil && looks(units) && !looks(set)
}

func (systemd) within(command string) string {
	return "systemd-run --user --pty --quiet " + launchd{}.within(command)
}

func (systemd) run(ctx context.Context, args ...string) (string, error) {
	return ofSystem(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

func (s systemd) reload(ctx context.Context) error {
	_, err := s.run(ctx, "daemon-reload")
	return err
}

func (s systemd) state(ctx context.Context) (enabled, runs bool, err error) {
	is, err := s.run(ctx, "is-enabled", unit)
	if is == "" && err != nil {
		return false, false, err
	}
	now, err := s.run(ctx, "is-active", unit)
	if now == "" && err != nil {
		return false, false, err
	}
	return is == "enabled", now == "active" || now == "reloading", nil
}

func (s systemd) enable(ctx context.Context) error {
	_, err := s.run(ctx, "enable", unit)
	return err
}

func (s systemd) start(ctx context.Context, anew bool) error {
	how := "start"
	if anew {
		how = "restart"
	}
	_, err := s.run(ctx, how, unit)
	return err
}

func (s systemd) remove(ctx context.Context) error {
	_, err := s.run(ctx, "disable", "--now", unit)
	return err
}

func (systemd) boot(ctx context.Context) (lacks error, fix string) {
	name, err := Username()
	if err != nil {
		return err, ""
	}
	fix = "sudo loginctl enable-linger " + name
	set, err := ofSystem(ctx, "loginctl", "show-user", name, "--property=Linger", "--value")
	if err == nil && set != "yes" {
		err = fmt.Errorf("the services of %s start only when %s signs in, until an administrator lets them linger", name, name)
	}
	return err, fix
}

const label = "dev.satelle"

type launchd struct{}

func (launchd) within(command string) string { return word(loginShell()) + " -lic " + word(command) }

func (launchd) domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (l launchd) target() string { return l.domain() + "/" + label }

func (launchd) define(ctx context.Context, program string) (path, text string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	quote := func(text string) string {
		var out bytes.Buffer
		xml.EscapeText(&out, []byte(text))
		return "<string>" + out.String() + "</string>"
	}
	var env strings.Builder
	for _, e := range environment() {
		fmt.Fprintf(&env, "\t\t<key>%s</key>\n\t\t%s\n", e[0], quote(e[1]))
	}
	log := quote(filepath.Join(home, "Library", "Logs", "satelle.log"))
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	%s
	<key>ProgramArguments</key>
	<array>
		%s
		<string>service</string>
		<string>run</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
%s	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ExitTimeOut</key>
	<integer>%d</integer>
	<key>StandardOutPath</key>
	%s
	<key>StandardErrorPath</key>
	%s
</dict>
</plist>
`, quote(label), quote(program), env.String(), int(stopping.Seconds()), log, log), nil
}

func (launchd) program(text string) string {
	plist, key := xml.NewDecoder(strings.NewReader(text)), ""
	for {
		token, err := plist.Token()
		if err != nil {
			return ""
		}
		start, _ := token.(xml.StartElement)
		if start.Name.Local != "key" && start.Name.Local != "string" {
			continue
		}
		var said string
		if err := plist.DecodeElement(&said, &start); err != nil {
			return ""
		}
		if start.Name.Local == "key" {
			key = said
		} else if key == "ProgramArguments" {
			return said
		}
	}
}

func (launchd) reload(context.Context) error { return nil }

func (l launchd) loaded(ctx context.Context) (string, bool) {
	out, err := ofSystem(ctx, "launchctl", "print", l.target())
	return out, err == nil
}

func (l launchd) state(ctx context.Context) (enabled, runs bool, err error) {
	off, err := ofSystem(ctx, "launchctl", "print-disabled", l.domain())
	if err != nil {
		return false, false, err
	}
	enabled = true
	for line := range strings.Lines(off) {
		if name, is, _ := strings.Cut(strings.TrimSpace(line), " => "); name == strconv.Quote(label) {
			enabled = is != "disabled" && is != "true"
		}
	}
	said, _ := l.loaded(ctx)
	return enabled, strings.Contains(said, "state = running"), nil
}

func (l launchd) enable(ctx context.Context) error {
	_, err := ofSystem(ctx, "launchctl", "enable", l.target())
	return err
}

func (l launchd) start(ctx context.Context, _ bool) error {
	if err := l.remove(ctx); err != nil {
		return err
	}
	path, _, err := l.define(ctx, "")
	if err == nil {
		_, err = ofSystem(ctx, "launchctl", "bootstrap", l.domain(), path)
	}
	return err
}

func (l launchd) remove(ctx context.Context) error {
	if _, there := l.loaded(ctx); !there {
		return nil
	}
	_, err := ofSystem(ctx, "launchctl", "bootout", l.target())
	for end := time.Now().Add(stopping + answering); time.Now().Before(end) && ctx.Err() == nil; wait(ctx, every) {
		if _, there := l.loaded(ctx); !there {
			return nil
		}
	}
	return errors.Join(err, ctx.Err(), fmt.Errorf("launchd still holds %s", label))
}

func (launchd) boot(ctx context.Context) (lacks error, fix string) {
	name, err := Username()
	if err != nil {
		return err, ""
	}
	fix = "sudo sysadminctl -autologin set -userName " + name + " -password -"
	if set, _ := ofSystem(ctx, "defaults", "read", "/Library/Preferences/com.apple.loginwindow", "autoLoginUser"); set != name {
		return fmt.Errorf("a service of %s starts when %s signs in, and this Mac does not sign %s in at boot; FileVault must be off for that", name, name, name), fix
	}
	return nil, fix
}

type Another struct{ Program, Own string }

func (a Another) Error() string {
	return fmt.Sprintf("the service runs %s, and this is %s: nothing is changed; satelle service install --replace makes the service run this one, and starts it again for every factory", a.Program, a.Own)
}

func Install(ctx context.Context, anew bool, way string) (did []string, err error) {
	return install(ctx, systemOf(runtime.GOOS), anew, way)
}

func install(ctx context.Context, s system, anew bool, way string) (did []string, err error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path, text, err := s.define(ctx, program)
	if err != nil {
		return nil, err
	}
	was, err := os.ReadFile(path)
	first := errors.Is(err, os.ErrNotExist)
	if err != nil && !first {
		return nil, err
	}
	if other := s.program(string(was)); other != "" && other != program && !anew {
		return nil, Another{other, program}
	}
	if text, err = s.weigh(text, string(was), way); err != nil {
		return nil, err
	}
	unanswered := func(err error) ([]string, error) {
		if first {
			return nil, errors.Join(err, os.RemoveAll(path), os.RemoveAll(path+pending))
		}
		return did, err
	}
	wrong := string(was) != text
	changed := wrong || exists(path+pending)
	if wrong {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), writeFile(path+pending, "")); err != nil {
			return nil, err
		}
		if err := replace(path, text); err != nil {
			return nil, err
		}
		did = append(did, "wrote "+path)
	}
	if changed {
		if err := s.reload(ctx); err != nil {
			return unanswered(err)
		}
	}
	enabled, runs, err := s.state(ctx)
	if err != nil {
		return unanswered(err)
	}
	if !enabled {
		if err := s.enable(ctx); err != nil {
			return did, err
		}
		did = append(did, "enabled the service")
	}
	if runs && !changed {
		return did, nil
	}
	if err := s.start(ctx, runs); err != nil {
		return did, err
	}
	if err := os.RemoveAll(path + pending); err != nil {
		return did, err
	}
	if runs {
		return append(did, "stopped the service and started it as it is defined now: work that was under way is taken up again from the record"), nil
	}
	return append(did, "started the service"), nil
}

func BootLacks(ctx context.Context) (lacks error, fix string) {
	return systemOf(runtime.GOOS).boot(ctx)
}

func Remove(ctx context.Context) (did []string, err error) {
	return remove(ctx, systemOf(runtime.GOOS))
}

func remove(ctx context.Context, s system) (did []string, err error) {
	path, _, err := s.define(ctx, "")
	if err != nil || !exists(path) {
		return nil, err
	}
	if err := s.remove(ctx); err != nil {
		return nil, err
	}
	if err := errors.Join(os.Remove(path), os.RemoveAll(path+pending), s.reload(ctx)); err != nil {
		return nil, err
	}
	return []string{"stopped the service", "removed " + path}, nil
}

type Service struct {
	Serves string `json:",omitempty"`
	Parts  []Finding
}

func LookAtService(ctx context.Context, root string, waits bool) Service {
	return lookAtService(ctx, systemOf(runtime.GOOS), root, waits)
}

func lookAtService(ctx context.Context, s system, root string, waits bool) (seen Service) {
	mend := "satelle service install"
	seen.Serves = (&Factory{Root: root}).holder()
	part := func(what string, err error, fix string) {
		n := Finding{What: what, Works: err == nil}
		if err != nil {
			n.Fault, n.Fix = veil(err.Error()), fix
		}
		seen.Parts = append(seen.Parts, n)
	}
	program, err := os.Executable()
	var path, text string
	if err == nil {
		path, text, err = s.define(ctx, program)
	}
	var there, runs, enabled error
	data, unread := os.ReadFile(path)
	if err == nil {
		text, err = s.weigh(text, string(data), "")
	}
	other, fix, note := s.program(string(data)), mend, ""
	switch {
	case err != nil:
		there = err
	case errors.Is(unread, os.ErrNotExist):
		there = errors.New("satelle is not a service of this user")
	case unread != nil:
		there = unread
	case other != "" && other != program:
		mend, fix, note, there = lookAtAnother(ctx, root, other, waits, exists(path+pending))
	case string(data) != text:
		there = fmt.Errorf("%s is not what this program would write", path)
	case exists(path + pending):
		there = fmt.Errorf("the service was not started since %s was written", path)
	}
	if err != nil || unread != nil {
		runs = errors.New("the service does not run: it is not there")
		enabled = errors.New("it is not there")
	} else if on, up, err := s.state(ctx); err != nil {
		runs, enabled = err, err
	} else {
		if !up {
			runs = errors.New("the service does not run")
		}
		if !on {
			enabled = errors.New("the service is not enabled")
		}
	}
	part("service", there, fix)
	seen.Parts[0].Note = veil(note)
	part("service runs", runs, mend)
	lacks, setting := s.boot(ctx)
	fixes := setting
	if enabled != nil {
		fixes = mend
		if lacks != nil {
			fixes += " && " + setting
		}
	}
	part("service starts at boot", joinFaults(enabled, lacks), fixes)
	given, fix := given(root)
	part("service works for this factory", given, fix)
	return seen
}

func lookAtAnother(ctx context.Context, root, program string, waits, unstarted bool) (mend, fix, note string, fault error) {
	const anew = "satelle service install --replace"
	version, err := versionOf(ctx, program)
	if err != nil {
		return anew, anew, "", fmt.Errorf("it runs %s, which does not say its version: %w", program, err)
	}
	mend = word(program) + " service install"
	runs := fmt.Sprintf("it runs %s, %s", program, version)
	if err := canWork(ctx, root, program, waits); err != nil {
		return mend, word(program) + " update, or " + anew, "", fmt.Errorf("%s, which cannot work for this factory: %w", runs, err)
	}
	if unstarted {
		return mend, mend, "", fmt.Errorf("%s, and was not started since its definition was written", runs)
	}
	return mend, "", runs, nil
}

func canWork(ctx context.Context, root, program string, waits bool) error {
	f := &Factory{Root: root}
	if !exists(f.runtime("ledger.db")) {
		return nil
	}
	if waits {
		done, err := f.takesTurn(ctx)
		if err != nil {
			return nil
		}
		defer done()
	} else {
		defer f.goesAhead()()
	}
	events, whole, applied, _, err := recorded(f.runtime("ledger.db"))
	if err != nil || !whole && f.lacksLedger() != nil {
		return nil
	}
	temp, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := copyLedger(events, (&Factory{Root: temp}).runtime()); err != nil {
		return err
	}
	ask := func(args ...string) error {
		ctx, cancel := context.WithTimeout(ctx, answering)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = temp, append(os.Environ(), "SATELLE_FACTORY="+temp, "XDG_CONFIG_HOME="+filepath.Join(temp, "config")), letsGo
		var fault bytes.Buffer
		cmd.Stderr = &fault
		if err := cmd.Run(); err != nil {
			said := strings.TrimSpace(fault.String())
			return errors.New(cmp.Or(said[strings.LastIndex(said, "\n")+1:], errors.Join(err, ctx.Err()).Error()))
		}
		return nil
	}
	if err := ask("story", "ls"); err != nil || applied.Current == "" {
		return err
	}
	at := filepath.Join(temp, "applied")
	if err := f.tree().export(ctx, applied.Sets[applied.Current].Source+":"+folder, filepath.Join(at, folder)); err != nil {
		return nil
	}
	return ask("check", at)
}

func copyLedger(events []ledger.Event, to string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	store, err := OpenStore(filepath.Join(to, "ledger.db"))
	if err != nil {
		return err
	}
	return errors.Join(store.Append(events), store.Close())
}

func joinFaults(faults ...error) error {
	var said []string
	for _, err := range faults {
		if err != nil {
			said = append(said, err.Error())
		}
	}
	if len(said) == 0 {
		return nil
	}
	return errors.New(strings.Join(said, ", and "))
}
