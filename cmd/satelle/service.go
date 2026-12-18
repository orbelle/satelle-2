package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
)

// satelle service (SPEC 22.1 decision 5, amended): each factory's serve runs
// as its own systemd user unit, satelle-serve-<name>.service, written by
// satelle service install in the factory's control checkout. The service
// manager restarts serve whenever it stops and starts it at boot (with
// lingering); serve reloads itself; the install station or an update
// installs the build. There is no host-wide supervisor, timer or sync pass:
// each factory is supervised on its own.

const (
	serviceUnitPrefix = "satelle-serve-"
	serviceUnitSuffix = ".service"
	// serviceNameChars are the characters a factory name may use to name
	// its unit: a systemd unit name fragment without the template "@", the
	// escape "\" and ":".
	serviceNameChars = "letters, digits, '-', '_' and '.'"
)

// serviceSpec is what install writes for one factory.
type serviceSpec struct {
	Name     string // satelle.toml name
	Checkout string // the control checkout: WorkingDirectory
	Bin      string // the executable: ExecStart's first word, followed by serve
	EnvFile  string // EnvironmentFile: PATH and the --env variables
	Guard    string
	Watchdog time.Duration
}

const defaultWatchdog = 5 * time.Minute

func guardBeside(bin string) string {
	p := filepath.Join(filepath.Dir(bin), driver.GuardName)
	if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
		return p
	}
	return ""
}

func (s serviceSpec) guardCommand(mode string) string {
	return "-/bin/sh " + execWord(s.Guard) + " " + mode + " " + execWord(driver.UpgradeFile(s.Checkout))
}

func (s serviceSpec) watchdog() time.Duration {
	if s.Watchdog > 0 {
		return s.Watchdog
	}
	return defaultWatchdog
}

func systemdSpan(d time.Duration) string {
	switch {
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "min"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}

func parseSystemdSpan(v string) (time.Duration, bool) {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	if v == "" {
		return 0, false
	}
	if _, err := strconv.ParseUint(v, 10, 63); err == nil {
		v += "s"
	}
	v = strings.NewReplacer("min", "m", "sec", "s", "msec", "ms", "usec", "us", "hr", "h").Replace(v)
	d, err := time.ParseDuration(v)
	return d, err == nil
}

func (s serviceSpec) unit() string { return serviceUnitPrefix + s.Name + serviceUnitSuffix }

// renderUnit is the unit text install writes. KillMode=process: on stop or
// restart systemd signals only serve, which hands its live sessions over;
// the sessions it launched share its cgroup and would otherwise be killed.
func renderUnit(s serviceSpec) string {
	kind := "Type=simple\n"
	pre, post := "", ""
	if s.Guard != "" {
		kind = "Type=notify\n" +
			"NotifyAccess=main\n" +
			"WatchdogSec=" + systemdSpan(s.watchdog()) + "\n"
		pre = "ExecStartPre=" + s.guardCommand("start") + "\n"
		post = "ExecStopPost=" + s.guardCommand("stopped") + "\n"
	}
	return "# Written by satelle service install for factory " + s.Name + "; satelle service uninstall removes it.\n" +
		"[Unit]\n" +
		"Description=satelle serve for factory " + unitSpecifiers(s.Name) + "\n" +
		"\n" +
		"[Service]\n" +
		kind +
		"WorkingDirectory=" + unitSpecifiers(s.Checkout) + "\n" +
		"EnvironmentFile=" + unitSpecifiers(s.EnvFile) + "\n" +
		pre +
		"ExecStart=" + execWord(s.Bin) + " serve\n" +
		post +
		"Restart=always\n" +
		"RestartSec=5\n" +
		"# serve hands its live sessions over on SIGTERM and exits 0; signal only serve, never the sessions in its cgroup.\n" +
		"KillMode=process\n" +
		"TimeoutStopSec=60\n" +
		"\n" +
		"[Install]\n" +
		"WantedBy=default.target\n"
}

// unitSpecifiers escapes systemd's specifier character.
func unitSpecifiers(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// execWord quotes one ExecStart word: specifiers and variable expansion
// escaped, double-quoted when it holds a space, quote or backslash.
func execWord(s string) string {
	s = strings.NewReplacer("%", "%%", "$", "$$").Replace(s)
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// installedUnit is what an existing unit file names.
type installedUnit struct {
	Path, Text       string
	Checkout, Bin    string
	EnvFile, ExecArg string
	Type             string
	NotifyAccess     string
	Watchdog         time.Duration
	GuardStart       []string
}

func (u installedUnit) guarded() bool {
	return u.Type == "notify" && u.NotifyAccess == "main" && u.Watchdog > 0 &&
		len(u.GuardStart) == 4 && filepath.Base(u.GuardStart[1]) == driver.GuardName && u.GuardStart[2] == "start"
}

func (u installedUnit) upgradeGuard() string {
	if u.guarded() {
		return fmt.Sprintf("upgrade guard and watchdog in the unit: ExecStartPre runs %s, Type=notify, WatchdogSec=%s", u.GuardStart[1], systemdSpan(u.Watchdog))
	}
	var missing []string
	if len(u.GuardStart) == 0 {
		missing = append(missing, "no ExecStartPre guard")
	}
	if u.Type != "notify" || u.NotifyAccess != "main" {
		missing = append(missing, "not Type=notify with NotifyAccess=main")
	}
	if u.Watchdog <= 0 {
		missing = append(missing, "no WatchdogSec")
	}
	if len(missing) == 0 {
		missing = append(missing, "its ExecStartPre is not "+driver.GuardName+" start")
	}
	return "no upgrade guard or watchdog in the unit (" + strings.Join(missing, ", ") + "): rollback of a bad build is best effort"
}

// parseUnit reads WorkingDirectory, EnvironmentFile and ExecStart back from
// a unit file install wrote (or one edited by hand in the same form).
func parseUnit(path, text string) installedUnit {
	u := installedUnit{Path: path, Text: text}
	unspec := strings.NewReplacer("%%", "%")
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		switch strings.TrimSpace(key) {
		case "WorkingDirectory":
			u.Checkout = unspec.Replace(value)
		case "EnvironmentFile":
			u.EnvFile = unspec.Replace(value)
		case "ExecStart":
			word, rest := firstExecWord(value)
			u.Bin = strings.NewReplacer("%%", "%", "$$", "$").Replace(word)
			u.ExecArg = strings.TrimSpace(rest)
		case "ExecStartPre":
			u.GuardStart = execWords(value)
		case "Type":
			u.Type = strings.TrimSpace(value)
		case "NotifyAccess":
			u.NotifyAccess = strings.TrimSpace(value)
		case "WatchdogSec":
			u.Watchdog, _ = parseSystemdSpan(value)
		}
	}
	return u
}

func execWords(v string) []string {
	v = strings.TrimLeft(strings.TrimSpace(v), "-@:+!")
	unescape := strings.NewReplacer("%%", "%", "$$", "$")
	var words []string
	for strings.TrimSpace(v) != "" {
		word, rest := firstExecWord(v)
		words = append(words, unescape.Replace(word))
		v = rest
	}
	return words
}

func firstExecWord(v string) (string, string) {
	v = strings.TrimLeft(v, " \t")
	var b strings.Builder
	quoted := strings.HasPrefix(v, `"`)
	i := 0
	if quoted {
		i = 1
	}
	for ; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '\\' && i+1 < len(v):
			i++
			b.WriteByte(v[i])
		case quoted && c == '"':
			return b.String(), v[i+1:]
		case !quoted && (c == ' ' || c == '\t'):
			return b.String(), v[i:]
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), ""
}

// renderEnv is the env file: PATH, then each --env variable, as systemd's
// EnvironmentFile reads them. Values are double-quoted when they need it.
func renderEnv(names []string, lookup func(string) (string, bool)) (string, error) {
	var b strings.Builder
	for _, name := range names {
		value, ok := lookup(name)
		if !ok {
			return "", refused(fmt.Errorf("--env %s: the variable is not set in this shell; set it or drop --env %s", name, name))
		}
		b.WriteString(name + "=" + envValue(value) + "\n")
	}
	return b.String(), nil
}

func envValue(v string) string {
	safe := v != ""
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/:._-,+=@", c)) {
			safe = false
			break
		}
	}
	if safe {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(v) + `"`
}

func validEnvName(n string) bool {
	if n == "" || n[0] >= '0' && n[0] <= '9' {
		return false
	}
	for _, c := range n {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// validServiceName says why a factory name cannot name a unit.
func validServiceName(name string) error {
	if name == "" {
		return refused(errors.New("satelle.toml has no name, so there is no unit name: set name (" + serviceNameChars + ")"))
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return refused(fmt.Errorf("factory name %q cannot name a systemd unit (%s%s%s): it may use only %s", name, serviceUnitPrefix, name, serviceUnitSuffix, serviceNameChars))
		}
	}
	if len(serviceUnitPrefix+name+serviceUnitSuffix) > 255 {
		return refused(fmt.Errorf("factory name %q is too long for a systemd unit name (255 bytes)", name))
	}
	return nil
}

func serviceUnitDir() (string, error) {
	cfg, err := os.UserConfigDir()
	return filepath.Join(cfg, "systemd", "user"), err
}

func serviceEnvPath(name string) (string, error) {
	cfg, err := os.UserConfigDir()
	return filepath.Join(cfg, "satelle", "service", name+".env"), err
}

// serviceTool runs systemctl or loginctl. Under go test it panics unless the
// command resolves to a fake under TMPDIR or GOTMPDIR (where t.TempDir puts
// it) and the user manager is unreachable (TestMain unsets XDG_RUNTIME_DIR and
// DBUS_SESSION_BUS_ADDRESS), so no test ever reaches the real one.
func serviceTool(name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	if testing.Testing() {
		if os.Getenv("XDG_RUNTIME_DIR") != "" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" || !underTestTemp(path) {
			panic(fmt.Sprintf("satelle: a test reached %s (%s) with no fake on PATH or the user manager reachable; put a fake %s on PATH (cmd/satelle TestMain unsets XDG_RUNTIME_DIR and DBUS_SESSION_BUS_ADDRESS); TMPDIR=%q GOTMPDIR=%q XDG_RUNTIME_DIR=%q DBUS_SESSION_BUS_ADDRESS=%q", name, path, name, os.TempDir(), os.Getenv("GOTMPDIR"), os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("DBUS_SESSION_BUS_ADDRESS")))
		}
	}
	out, err := exec.Command(path, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func underTestTemp(path string) bool {
	for _, root := range []string{os.TempDir(), os.Getenv("GOTMPDIR")} {
		if root == "" {
			continue
		}
		if rel, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(rel, "..") {
			return true
		}
	}
	return false
}

func systemctl(args ...string) (string, error) {
	return serviceTool("systemctl", append([]string{"--user"}, args...)...)
}

// unitState is the unit's ActiveState and MainPID.
func unitState(unit string) (state string, pid int, err error) {
	out, err := systemctl("show", "-p", "ActiveState", "-p", "MainPID", unit)
	if err != nil {
		return "", 0, fmt.Errorf("systemctl --user show %s: %v: %s", unit, err, out)
	}
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			state = v
		case "MainPID":
			pid, _ = strconv.Atoi(v)
		}
	}
	return state, pid, nil
}

func serviceCommand(args []string, g globals) error {
	const use = "usage: satelle service install [--bin PATH] [--env NAME]... [--watchdog DURATION] | satelle service restart | satelle service status | satelle service uninstall"
	if len(args) == 0 {
		return errors.New(use)
	}
	w := io.Writer(os.Stdout)
	switch args[0] {
	case "install":
		return serviceInstall(w, args[1:], g)
	case "restart", "uninstall":
		if len(args) != 1 {
			return errors.New(use)
		}
		if args[0] == "restart" {
			return serviceRestart(w, g)
		}
		return serviceUninstall(w, g)
	case "status":
		if len(args) != 1 {
			return errors.New(use)
		}
		return serviceStatus(w)
	}
	return errors.New(use)
}

// serviceFactory resolves the control checkout and its unit for what.
func serviceFactory(g globals, what, bin string) (serviceSpec, string, error) {
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return serviceSpec{}, "", refused(fmt.Errorf("%s is the owner's act on this host, not an agent's; SATELLE_ITEM=%s says this runs under an item's lease", what, item))
	}
	_, project, control, err := controlRepo(g, what)
	if err != nil {
		return serviceSpec{}, "", err
	}
	s, err := readSettings(project)
	if err != nil {
		return serviceSpec{}, "", err
	}
	if s == nil {
		return serviceSpec{}, "", fmt.Errorf("%s needs %s", what, filepath.Join(project, "satelle.toml"))
	}
	if err := validServiceName(s.Name); err != nil {
		return serviceSpec{}, "", err
	}
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return serviceSpec{}, "", err
		}
	}
	env, err := serviceEnvPath(s.Name)
	if err != nil {
		return serviceSpec{}, "", err
	}
	dir, err := serviceUnitDir()
	if err != nil {
		return serviceSpec{}, "", err
	}
	spec := serviceSpec{Name: s.Name, Checkout: control, Bin: bin, EnvFile: env, Guard: guardBeside(bin)}
	return spec, filepath.Join(dir, spec.unit()), nil
}

// readUnit returns nil when the unit file does not exist.
func readUnit(path string) (*installedUnit, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u := parseUnit(path, string(b))
	return &u, nil
}

// sameCheckout refuses a unit that another checkout of the same factory
// name installed.
func sameCheckout(u *installedUnit, spec serviceSpec) error {
	if u == nil || filepath.Clean(u.Checkout) == spec.Checkout {
		return nil
	}
	if real, err := filepath.EvalSymlinks(u.Checkout); err == nil && real == spec.Checkout {
		return nil
	}
	return refused(fmt.Errorf("%s belongs to another checkout: its WorkingDirectory is %s, this control checkout is %s; nothing changed (uninstall it from %s, or rename one factory)", u.Path, u.Checkout, spec.Checkout, u.Checkout))
}

// noUserManager is AC8: with no systemd user manager (or on another
// operating system) it prints what install would write and how to run serve
// by hand, changes nothing and fails.
func noUserManager(w io.Writer, spec serviceSpec, unitPath, what string, why error) error {
	fmt.Fprintf(w, "%s changed nothing: %v.\n", what, why)
	fmt.Fprintf(w, "The unit satelle service install would write to %s:\n\n%s\n", unitPath, renderUnit(spec))
	fmt.Fprintf(w, "Run serve by hand instead (it stops with its terminal):\n  cd %s && %s serve\n", spec.Checkout, spec.Bin)
	return fmt.Errorf("%s: no systemd user manager: %v", what, why)
}

type envFlags []string

func (e *envFlags) String() string { return strings.Join(*e, ",") }
func (e *envFlags) Set(s string) error {
	if !validEnvName(s) {
		return fmt.Errorf("--env %q is not a variable name", s)
	}
	*e = append(*e, s)
	return nil
}

func serviceInstall(w io.Writer, args []string, g globals) error {
	fs := flag.NewFlagSet("service install", flag.ContinueOnError)
	bin := fs.String("bin", "", "the satelle executable the unit runs (default: this one)")
	var envs envFlags
	fs.Var(&envs, "env", "also pass this variable's current value to serve (repeatable)")
	watchdog := fs.Duration("watchdog", defaultWatchdog, "WatchdogSec of a unit with the upgrade guard: how long serve may go without completing a sweep")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errors.New("usage: satelle service install [--bin PATH] [--env NAME]... [--watchdog DURATION]")
	}
	if *watchdog < time.Second {
		return refused(fmt.Errorf("--watchdog %s is below 1s: serve pings the watchdog once per completed sweep", *watchdog))
	}
	watchdogSet := false
	fs.Visit(func(f *flag.Flag) { watchdogSet = watchdogSet || f.Name == "watchdog" })
	if *bin != "" {
		abs, err := filepath.Abs(*bin)
		if err != nil {
			return err
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			return refused(fmt.Errorf("--bin %s is not an executable file", abs))
		}
		*bin = abs
	}
	spec, unitPath, err := serviceFactory(g, "satelle service install", *bin)
	if err != nil {
		return err
	}
	spec.Watchdog = *watchdog
	names := []string{"PATH"}
	for _, n := range envs {
		if !containsString(names, n) {
			names = append(names, n)
		}
	}
	envText, err := renderEnv(names, os.LookupEnv)
	if err != nil {
		return err
	}
	old, err := readUnit(unitPath)
	if err != nil {
		return err
	}
	if err := sameCheckout(old, spec); err != nil {
		return err
	}
	if why := userManager(); why != nil {
		return noUserManager(w, spec, unitPath, "satelle service install", why)
	}
	text := renderUnit(spec)
	oldEnv, _ := os.ReadFile(spec.EnvFile)
	envChanged := string(oldEnv) != envText
	if err := writePrivate(spec.EnvFile, envText); err != nil {
		return err
	}
	fmt.Fprintf(w, "wrote %s (mode 0600; EnvironmentFile of the unit): %s\n", spec.EnvFile, strings.Join(names, ", "))
	reason := ""
	switch {
	case old == nil:
		reason = "new"
	case old.Text == text && envChanged:
		reason = "environment changed"
	case old.Text != text && old.Bin != spec.Bin:
		reason = "was " + old.Bin
	case old.Text != text:
		reason = "changed"
	}
	if old != nil && old.Text == text {
		fmt.Fprintf(w, "kept %s: unchanged\n", unitPath)
	} else {
		if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(unitPath, text, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote %s (%s)\n", unitPath, reason)
	}
	fmt.Fprintln(w, installGuardLine(spec, watchdogSet))
	unit := spec.unit()
	steps := [][]string{{"daemon-reload"}, {"enable", unit}, {"start", unit}}
	if old != nil && reason != "" {
		steps[2] = []string{"restart", unit}
	}
	for _, step := range steps {
		if err := systemctlStep(w, step...); err != nil {
			return err
		}
	}
	if old != nil && reason == "" {
		fmt.Fprintf(w, "%s unchanged: the running serve was not restarted\n", unit)
	} else if old != nil {
		fmt.Fprintf(w, "%s restarted (%s)\n", unit, reason)
	}
	return reportState(w, unit)
}

func installGuardLine(spec serviceSpec, watchdogSet bool) string {
	if spec.Guard != "" {
		return fmt.Sprintf("upgrade guard: %s runs as ExecStartPre and ExecStopPost; Type=notify, NotifyAccess=main, WatchdogSec=%s: the service manager restores %s%s after a build that dies or stops sweeping in its health window",
			spec.Guard, systemdSpan(spec.watchdog()), filepath.Base(spec.Bin), driver.PrevSuffix)
	}
	line := fmt.Sprintf("rollback is best effort: no upgrade guard %s beside %s, so the unit stays Type=simple with no ExecStartPre guard or WatchdogSec; place the guard there (the install contract does) and install again",
		filepath.Join(filepath.Dir(spec.Bin), driver.GuardName), spec.Bin)
	if watchdogSet {
		line += "; --watchdog is not used without the guard"
	}
	return line
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func systemctlStep(w io.Writer, args ...string) error {
	fmt.Fprintf(w, "systemctl --user %s\n", strings.Join(args, " "))
	if out, err := systemctl(args...); err != nil {
		return fmt.Errorf("systemctl --user %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return nil
}

func reportState(w io.Writer, unit string) error {
	state, pid, err := unitState(unit)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s: %s, main PID %d\n", unit, state, pid)
	return nil
}

func writePrivate(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, text, 0o600)
}

func writeFileAtomic(path, text string, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// installedFor resolves the factory's unit for restart and uninstall: the
// user manager must be there, and the unit installed from this checkout.
func installedFor(w io.Writer, g globals, what string) (serviceSpec, *installedUnit, error) {
	spec, unitPath, err := serviceFactory(g, what, "")
	if err != nil {
		return spec, nil, err
	}
	if why := userManager(); why != nil {
		return spec, nil, noUserManager(w, spec, unitPath, what, why)
	}
	u, err := readUnit(unitPath)
	if err != nil {
		return spec, nil, err
	}
	if u == nil {
		return spec, nil, fmt.Errorf("%s: no %s for factory %s (no %s); run satelle service install in %s", what, spec.unit(), spec.Name, unitPath, spec.Checkout)
	}
	return spec, u, sameCheckout(u, spec)
}

func serviceRestart(w io.Writer, g globals) error {
	spec, _, err := installedFor(w, g, "satelle service restart")
	if err != nil {
		return err
	}
	if err := systemctlStep(w, "restart", spec.unit()); err != nil {
		return err
	}
	state, pid, err := unitState(spec.unit())
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s restarted: %s, new main PID %d\n", spec.unit(), state, pid)
	return nil
}

func serviceUninstall(w io.Writer, g globals) error {
	spec, u, err := installedFor(w, g, "satelle service uninstall")
	if err != nil {
		return err
	}
	if err := systemctlStep(w, "disable", "--now", spec.unit()); err != nil {
		return err
	}
	fmt.Fprintln(w, "serve got SIGTERM and handed its live sessions over (KillMode=process: none was killed)")
	if err := os.Remove(u.Path); err != nil {
		return err
	}
	fmt.Fprintf(w, "removed %s\n", u.Path)
	env := spec.EnvFile
	if u.EnvFile != "" {
		env = u.EnvFile
	}
	if err := os.Remove(env); err == nil {
		fmt.Fprintf(w, "removed %s\n", env)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := systemctlStep(w, "daemon-reload"); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s is uninstalled; %s and its runtime are untouched (run satelle serve there by hand, or install again)\n", spec.unit(), spec.Checkout)
	return nil
}

// serviceStatus is AC6: every satelle-serve-*.service unit of this user,
// from any directory, and whether lingering keeps them running.
func serviceStatus(w io.Writer) error {
	dir, err := serviceUnitDir()
	if err != nil {
		return err
	}
	paths, err := filepath.Glob(filepath.Join(dir, serviceUnitPrefix+"*"+serviceUnitSuffix))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	manager := userManager()
	if len(paths) == 0 {
		fmt.Fprintf(w, "no %s*%s units in %s; run satelle service install in a factory's control checkout\n", serviceUnitPrefix, serviceUnitSuffix, dir)
	}
	for _, path := range paths {
		u, err := readUnit(path)
		if err != nil {
			return err
		}
		unit := filepath.Base(path)
		name := strings.TrimSuffix(strings.TrimPrefix(unit, serviceUnitPrefix), serviceUnitSuffix)
		fmt.Fprintf(w, "%s\n  factory     %s\n  checkout    %s\n  executable  %s\n", unit, name, u.Checkout, u.Bin)
		fmt.Fprintf(w, "  upgrade     %s\n", u.upgradeGuard())
		if manager != nil {
			fmt.Fprintf(w, "  state       unknown: %v\n", manager)
			continue
		}
		state, pid, err := unitState(unit)
		if err != nil {
			fmt.Fprintf(w, "  state       unknown: %v\n", err)
			continue
		}
		fmt.Fprintf(w, "  state       %s, main PID %d\n", state, pid)
		fmt.Fprintf(w, "  running     %s\n", runningExecutable(pid, u.Bin))
	}
	lingerStatus(w)
	return nil
}

// runningExecutable compares the running process's executable with the
// file the unit names.
func runningExecutable(pid int, bin string) string {
	if pid <= 0 {
		return "no process"
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil {
		return fmt.Sprintf("unknown: %v", err)
	}
	if strings.HasSuffix(exe, " (deleted)") {
		return fmt.Sprintf("not the unit's file: /proc/%d/exe is %s (replaced since serve started; it reloads, or satelle service restart)", pid, exe)
	}
	want := bin
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		want = real
	}
	if exe == want {
		return "the unit's file (" + exe + ")"
	}
	return fmt.Sprintf("not the unit's file: /proc/%d/exe is %s", pid, exe)
}

func lingerStatus(w io.Writer) {
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	out, err := serviceTool("loginctl", "show-user", name, "-p", "Linger")
	switch {
	case err == nil && strings.TrimSpace(out) == "Linger=yes":
		fmt.Fprintf(w, "lingering: enabled for %s: the factories keep running after logout and start at boot\n", name)
		return
	case err == nil && strings.TrimSpace(out) == "Linger=no":
		fmt.Fprintf(w, "lingering: not enabled for %s: the factories stop at logout and do not start at boot\n", name)
	default:
		fmt.Fprintf(w, "lingering: unknown for %s (loginctl show-user: %v %s): without it the factories stop at logout and do not start at boot\n", name, err, out)
	}
	fmt.Fprintf(w, "  to keep them running, the owner runs (satelle does not): loginctl enable-linger %s\n", name)
}

// serviceDoctor is AC9: doctor's line for the factory's unit: active,
// inactive, stale (ExecStart, WorkingDirectory or settings differ from what
// install would write) or absent (an advisory).
func serviceDoctor(w io.Writer, control, name string, reloadsBinary bool) {
	if err := validServiceName(name); err != nil {
		fmt.Fprintf(w, "service: advisory: %s\n", strings.TrimPrefix(err.Error(), errRefused.Error()+": "))
		return
	}
	bin, err := os.Executable()
	if err != nil {
		fmt.Fprintf(w, "service: unknown: %v\n", err)
		return
	}
	dir, err := serviceUnitDir()
	if err != nil {
		fmt.Fprintf(w, "service: unknown: %v\n", err)
		return
	}
	env, _ := serviceEnvPath(name)
	spec := serviceSpec{Name: name, Checkout: control, Bin: bin, EnvFile: env, Guard: guardBeside(bin)}
	path := filepath.Join(dir, spec.unit())
	u, err := readUnit(path)
	if err != nil {
		fmt.Fprintf(w, "service: %s unknown: %v\n", spec.unit(), err)
		return
	}
	if u == nil {
		fmt.Fprintf(w, "service: %s absent (advisory: serve runs only while a terminal holds it; satelle service install keeps it running)\n", spec.unit())
		return
	}
	spec.Watchdog = u.Watchdog
	defer func() {
		fmt.Fprintf(w, "service: %s %s\n", spec.unit(), u.upgradeGuard())
		if reloadsBinary && !u.guarded() {
			fmt.Fprintf(w, "warning: [driver] reload lists binary but %s has no upgrade guard or watchdog: a build that dies or stops sweeping after an upgrade is not rolled back by the service manager; place %s beside %s and run satelle service install\n",
				spec.unit(), driver.GuardName, u.Bin)
		}
	}()
	if want := renderUnit(spec); u.Text != want {
		var why []string
		if u.Bin != spec.Bin || u.ExecArg != "serve" {
			why = append(why, fmt.Sprintf("ExecStart runs %s %s, install would write %s serve", u.Bin, u.ExecArg, spec.Bin))
		}
		if filepath.Clean(u.Checkout) != spec.Checkout {
			why = append(why, fmt.Sprintf("WorkingDirectory is %s, install would write %s", u.Checkout, spec.Checkout))
		}
		if spec.Guard != "" && !u.guarded() {
			why = append(why, "install would add the upgrade guard "+spec.Guard+" and the watchdog")
		}
		if len(why) == 0 {
			why = append(why, "its settings differ from what install would write")
		}
		fmt.Fprintf(w, "service: %s stale: %s; run satelle service install\n", spec.unit(), strings.Join(why, "; "))
		return
	}
	if why := userManager(); why != nil {
		fmt.Fprintf(w, "service: %s installed, state unknown: no systemd user manager: %v\n", spec.unit(), why)
		return
	}
	state, pid, err := unitState(spec.unit())
	if err != nil {
		fmt.Fprintf(w, "service: %s installed, state unknown: %v\n", spec.unit(), err)
		return
	}
	if state == "active" {
		fmt.Fprintf(w, "service: %s active, main PID %d\n", spec.unit(), pid)
		return
	}
	fmt.Fprintf(w, "service: %s inactive (ActiveState=%s); satelle service restart starts it\n", spec.unit(), state)
}
