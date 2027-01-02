package host

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	toLook    = time.Minute
	toAnswer  = 4 * time.Minute
	toShow    = time.Minute
	foundMark = "satelle-program-of-the-machine"
	cutOff    = 255
)

const findPath = `path=$(printf '%s\n' "$said" | sed -n '/^` + marked + `$/{n;p;q;}')
PATH=${path:-$PATH}
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) PATH=$PATH:$HOME/.local/bin ;; esac
export PATH
`

const findProgram = `look() {
	at=$(command -v "$1") || return 0
	said=$("$at" version < /dev/null 2> /dev/null | head -n 1)
	printf '\n%s %s\n%s\n' ` + foundMark + ` "$at" "$said"
}
look satelle-2
look satelle
`

var bare = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func word(text string) string {
	if bare.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

type Step struct {
	What  string
	Did   bool
	Asks  bool
	Said  string
	Fault string
	Fix   string
}

type steps struct {
	say   func(Step)
	wrong int
}

func (s *steps) ok(what, said string)  { s.say(Step{What: what, Said: veil(said)}) }
func (s *steps) did(what, said string) { s.say(Step{What: what, Did: true, Said: veil(said)}) }

func (s *steps) asks(what, said string) { s.say(Step{What: what, Asks: true, Said: veil(said)}) }

func (s *steps) fault(what string, err error, fix string) {
	s.wrong++
	s.say(Step{What: what, Fault: veil(err.Error()), Fix: fix})
}

type Remote struct {
	Machine  string
	Trust    bool
	Tools    bool
	Version  string
	Line     string
	Released bool
	In       io.Reader
	Out      io.Writer
	Say      func(Step)
}

type handedTo struct {
	Machine      string
	Name         string
	Root         string
	Address      string
	Branch       string
	Applied      string
	Push         string
	Server       string
	Repositories map[string]string
	Trust        bool
	Tools        bool
}

func (to Remote) unfinished() error {
	return fmt.Errorf("%s is not a whole worker yet: mend what is named above, and run satelle worker %s again; what it has now stays", to.Machine, to.Machine)
}

func (f *Factory) MakeWorker(ctx context.Context, to Remote) error {
	if to.Machine == "" || strings.HasPrefix(to.Machine, "-") || len(strings.Fields(to.Machine)) != 1 || strings.TrimSpace(to.Machine) != to.Machine {
		return fmt.Errorf("%q is not the ssh name of a machine", to.Machine)
	}
	s := &steps{say: to.Say}
	h := f.handsTo(ctx, to, s)
	if s.wrong != 0 {
		return to.unfinished()
	}
	s.ok("this machine", fmt.Sprintf("the factory %s of %s, and %s", h.Name, h.Server, to.Line))
	program := to.program(ctx, s)
	if s.wrong != 0 {
		return to.unfinished()
	}
	order, err := json.Marshal(h)
	if err != nil {
		return err
	}
	cmd := to.ssh(ctx, word(program)+" worker --here")
	cmd.Stdout = to.Out
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	go func() {
		defer in.Close()
		if _, err := in.Write(append(order, '\n')); err == nil {
			io.Copy(in, to.In)
		}
	}()
	err = through(cmd)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return errors.New(cmp.Or(strings.TrimPrefix(lastLine(exit.Stderr), "satelle: "), exit.Error()))
	}
	if err != nil {
		s.fault("ssh", err, "satelle worker "+to.Machine+", which goes on from there")
		return to.unfinished()
	}
	return nil
}

func (f *Factory) handsTo(ctx context.Context, to Remote, s *steps) handedTo {
	const what = "this machine"
	h := handedTo{Machine: to.Machine, Trust: to.Trust, Tools: to.Tools, Repositories: map[string]string{}}
	if !to.Released {
		s.fault(what, errors.New("this program is no release, and the other machine is given the same one"), "satelle update")
	}
	if err := plain("SATELLE_RELEASE_BASE", releaseBase()); err != nil {
		s.fault(what, err, "SATELLE_RELEASE_BASE=ADDRESS satelle worker "+to.Machine)
	}
	switch j, err := f.Joined(); {
	case err != nil:
		s.fault(what, err, "satelle join")
	case j == nil:
		s.fault(what, errors.New("this factory has not joined a server"), "satelle login URL && satelle join")
	case j.Fault != "":
		s.fault(what, errors.New(j.Fault), "satelle login "+j.Server)
	default:
		h.Server, h.Name = j.Server, j.Name
		if err := f.isSent(ctx); err != nil {
			s.fault(what, err, "satelle service install, and satelle status, which says when it is sent")
		}
	}
	var err error
	if h.Applied, err = f.source(); err != nil {
		s.fault(what, err, "satelle apply")
		return h
	}
	c, err := f.configAt(ctx, h.Applied)
	if err != nil {
		s.fault(what, err, "satelle check")
		return h
	}
	address := func(of string, r Repository) (remote, url string) {
		remote, err := r.remote(ctx)
		if err != nil {
			s.fault(what, err, "git -C "+word(r.Path)+" remote add origin ADDRESS")
			return "", ""
		}
		if url, err = r.tree().line(ctx, "remote", "get-url", remote); err == nil {
			err = plain(of, url)
		}
		if err != nil {
			s.fault(what, err, "git -C "+word(r.Path)+" remote set-url "+remote+" ADDRESS")
		}
		return remote, url
	}
	h.Branch, _ = f.tree().line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	remote := ""
	remote, h.Address = address("the factory", Repository{Path: f.Root, Branch: h.Branch})
	h.Push = strings.Join([]string{"git -C", word(f.Root), "push", remote, word(cmp.Or(h.Branch, "HEAD:BRANCH"))}, " ")
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		_, h.Repositories[name] = address("repository "+name, c.Repositories[name])
	}
	h.Root = f.Root
	if home, err := realHome(); err == nil && within(home, f.Root) {
		h.Root, _ = filepath.Rel(home, f.Root)
	}
	return h
}

func (f *Factory) isSent(ctx context.Context) error {
	last, err := f.store.last()
	for end := time.Now().Add(answering); err == nil; wait(ctx, every) {
		j, err := f.joined()
		if err != nil || j.Sent >= last {
			return err
		}
		if !f.Serving() || ctx.Err() != nil || time.Now().After(end) {
			return fmt.Errorf("the server does not have %d events of the ledger yet, and the other machine would work without them", last-j.Sent)
		}
	}
	return err
}

func realHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(home)
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func (to Remote) ssh(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "ssh", "-T", "-a", "-x", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "--", to.Machine, command)
	cmd.WaitDelay = time.Second
	return cmd
}

var errNoWay = errors.New("ssh does not come to that machine")

func through(cmd *exec.Cmd) error {
	var fault bytes.Buffer
	cmd.Stderr = &fault
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		return nil
	case !errors.As(err, &exit):
		return err
	case exit.ExitCode() == cutOff:
		return fmt.Errorf("%w: %s", errNoWay, cmp.Or(lastLine(fault.Bytes()), err.Error()))
	}
	exit.Stderr = fault.Bytes()
	return fmt.Errorf("%w: %s", exit, lastLine(exit.Stderr))
}

func lastLine(text []byte) string {
	said := strings.TrimSpace(string(text))
	return strings.TrimSpace(said[strings.LastIndex(said, "\n")+1:])
}

func (to Remote) script(ctx context.Context, text string) (string, error) {
	cmd := to.ssh(ctx, "/bin/sh -s")
	cmd.Stdin = strings.NewReader("said=$(\"${SHELL:-/bin/sh}\" -l -i -c " + word(sayPath) + " < /dev/null 2> /dev/null)\n" + findPath + text)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := through(cmd)
	return out.String(), err
}

type programThere struct{ path, line string }

func (to Remote) programs(ctx context.Context) (found []programThere, err error) {
	ctx, cancel := context.WithTimeout(ctx, toLook)
	defer cancel()
	out, err := to.script(ctx, findProgram)
	if ctx.Err() != nil {
		err = fmt.Errorf("it did not answer in %s", toLook)
	}
	for _, part := range strings.Split(out, "\n"+foundMark+" ")[1:] {
		path, rest, _ := strings.Cut(part, "\n")
		line, _, _ := strings.Cut(rest, "\n")
		found = append(found, programThere{path, line})
	}
	return found, err
}

func (to Remote) program(ctx context.Context, s *steps) string {
	const what = "program"
	is := func(p programThere) bool { return p.line == to.Line }
	found, err := to.programs(ctx)
	if errors.Is(err, errNoWay) {
		s.fault("ssh", err, "ssh "+word(to.Machine)+" once, to accept the machine, or ssh-copy-id "+word(to.Machine)+", so that it asks for no password")
		return ""
	}
	if err != nil {
		s.fault("ssh", err, "ssh "+word(to.Machine)+" /bin/sh -c true")
		return ""
	}
	if i := slices.IndexFunc(found, is); i >= 0 {
		s.ok(what, found[i].path+" is "+to.Line)
		return found[i].path
	}
	for _, p := range found {
		if v := strings.Fields(p.line); len(v) > 1 && newerThan(v[1], to.Version) {
			s.fault(what, fmt.Errorf("%s there is %s, which is newer than this %s", p.path, p.line, to.Version), "satelle update")
			return ""
		}
	}
	var installer strings.Builder
	if err := download(ctx, releaseBase()+"/download/v"+to.Version+"/install.sh", &installer); err != nil {
		s.fault(what, err, "satelle update, when this release is no longer there")
		return ""
	}
	if _, err := to.script(ctx, "SATELLE_VERSION="+word(to.Version)+"\nSATELLE_RELEASE_BASE="+word(releaseBase())+"\nexport SATELLE_VERSION SATELLE_RELEASE_BASE\n"+installer.String()); err != nil {
		s.fault(what, err, "satelle worker "+to.Machine+", once that is mended there")
		return ""
	}
	if found, err = to.programs(ctx); err == nil {
		if i := slices.IndexFunc(found, is); i >= 0 {
			s.did(what, "installed "+found[i].path+", "+to.Line)
			return found[i].path
		}
		err = fmt.Errorf("%s was installed, and is not found there", to.Line)
	}
	s.fault(what, err, "ssh "+word(to.Machine)+", and look for satelle on the PATH of the login shell")
	return ""
}

var errStops = errors.New("this step failed")

type newWorker struct {
	handedTo
	steps
	in      *bufio.Reader
	program string
	home    string
	root    string
	f       *Factory
	lacks   error
	allows  string
	missing []string
}

func BecomeWorker(ctx context.Context, in io.Reader, say func(Step)) error {
	w := &newWorker{steps: steps{say: say}, in: bufio.NewReader(in)}
	line, err := w.in.ReadString('\n')
	if err != nil || json.Unmarshal([]byte(line), &w.handedTo) != nil || w.Machine == "" || w.Root == "" {
		return errors.New("satelle worker --here is run over ssh by satelle worker MACHINE, on another machine")
	}
	if w.program, err = os.Executable(); err != nil {
		return err
	}
	defer func() {
		if w.f != nil {
			w.f.Close()
		}
	}()
	for _, do := range []func(context.Context) error{w.environment, w.factory, w.repositories, w.signIn, w.join, w.tools, w.trusts, w.service, w.agents, w.seen} {
		if err := do(ctx); err != nil {
			break
		}
	}
	if w.lacks != nil {
		w.fault("start at boot", w.lacks, w.over(true, w.allows))
	}
	if w.wrong != 0 {
		return Remote{Machine: w.Machine}.unfinished()
	}
	return nil
}

func (w *newWorker) stops(what string, err error, fix string) error {
	w.fault(what, err, fix)
	return errStops
}

func (w *newWorker) over(asks bool, command string) string {
	way := "ssh "
	if asks {
		way = "ssh -t "
	}
	return way + word(w.Machine) + " " + word(command)
}

func (w *newWorker) again() string { return "satelle worker " + w.Machine }

func (w *newWorker) environment(ctx context.Context) error {
	const what = "login shell"
	path, config, err := loginEnvironment(ctx, os.Getenv("PATH"))
	if err == nil {
		err = os.Setenv("PATH", path)
	}
	if err == nil && config != "" {
		err = os.Setenv("XDG_CONFIG_HOME", config)
	} else if err == nil {
		err = os.Unsetenv("XDG_CONFIG_HOME")
	}
	if err == nil {
		w.home, err = realHome()
	}
	if err != nil {
		return w.stops(what, err, "ssh -t "+word(w.Machine)+", and mend what its login shell runs")
	}
	w.ok(what, loginShell()+" says where the programs are")
	return nil
}

func vacant(dir string) (bool, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return err == nil && len(files) == 0, err
}

func (w *newWorker) clone(ctx context.Context, what, address, to string, more ...string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return w.stops(what, err, "make "+word(filepath.Dir(to))+" there, or make the path relative in "+configFile+" and apply it")
	}
	if _, err := (tree{dir: w.home}).git(ctx, slices.Concat([]string{"clone", "--quiet"}, more, []string{"--", address, to})...); err != nil {
		return w.stops(what, err, "give "+w.Machine+" access to "+address+", and run "+w.again())
	}
	return nil
}

func nameIn(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, folder, configFile))
	if err != nil {
		return "", err
	}
	var c struct{ Name string }
	return c.Name, toml.Unmarshal(data, &c)
}

func (w *newWorker) factory(ctx context.Context) error {
	const what = "factory"
	root := w.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(w.home, root)
	}
	away := w.over(false, "mv "+word(root)+" "+word(root+".old"))
	empty, err := vacant(root)
	if err != nil {
		return w.stops(what, err, away)
	}
	if empty {
		var branch []string
		if w.Branch != "" {
			branch = []string{"--branch", w.Branch}
		}
		if err := w.clone(ctx, what, w.Address, root, branch...); err != nil {
			return err
		}
	}
	name, err := nameIn(root)
	inGit := tree{dir: root, ceiling: filepath.Dir(root)}
	_, noGit := inGit.line(ctx, "rev-parse", "--git-dir")
	switch {
	case errors.Is(err, os.ErrNotExist) && noGit == nil:
		return w.stops(what, fmt.Errorf("%s is a repository there with no factory, and it is left as it is", root), away)
	case errors.Is(err, os.ErrNotExist):
		return w.stops(what, fmt.Errorf("%s is a folder with files there and no factory, and it is left as it is", root), away)
	case err != nil:
		return w.stops(what, err, away)
	case name != w.Name:
		return w.stops(what, fmt.Errorf("%s is the factory %s there and not %s, and it is left as it is", root, name, w.Name), away)
	case noGit != nil:
		return w.stops(what, noGit, away)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return w.stops(what, err, away)
	}
	w.root = root
	push := fmt.Errorf("the applied commit %s is not at %s", w.Applied, w.Address)
	if inGit.commit(ctx, w.Applied) == "" {
		if _, err := inGit.git(ctx, "fetch", "--quiet", "--all"); err != nil {
			push = fmt.Errorf("%w: %w", push, err)
		}
		if inGit.commit(ctx, w.Applied) == "" {
			return w.stops(what, push, w.Push)
		}
	}
	if w.f, err = OpenToJoin(root); err != nil {
		return w.stops(what, err, w.again())
	}
	w.f.Tells(func(said string) { w.ok("address", said) })
	if empty {
		w.did(what, "cloned "+w.Address+" to "+root)
		return nil
	}
	changed, err := inGit.git(ctx, "status", "--porcelain", "-z", "--no-renames")
	if err != nil {
		return w.stops(what, err, away)
	}
	said := root + " is there"
	if n := len(names(changed)); n != 0 {
		said += fmt.Sprintf(", and what is not committed in it is left as it is: %d", n)
	}
	w.ok(what, said)
	return nil
}

func (w *newWorker) repositories(ctx context.Context) error {
	c, err := w.f.configAt(ctx, w.Applied)
	if err != nil {
		return w.stops("repositories", err, "satelle check")
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if err := w.repository(ctx, name, c.Repositories[name]); err != nil {
			return err
		}
	}
	return nil
}

func (w *newWorker) repository(ctx context.Context, name string, r Repository) error {
	what, address := "repository "+name, w.Repositories[name]
	away := w.over(false, "mv "+word(r.Path)+" "+word(r.Path+".old"))
	empty, err := vacant(r.Path)
	if err != nil {
		return w.stops(what, err, away)
	}
	var did []string
	if empty {
		if err := w.clone(ctx, what, address, r.Path); err != nil {
			return err
		}
		did = append(did, "cloned "+address+" to "+r.Path)
	} else if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err != nil {
		return w.stops(what, fmt.Errorf("%s is a folder with files there and no repository, and it is left as it is", r.Path), away)
	}
	left := ""
	remote, err := r.remote(ctx)
	if err != nil {
		return w.stops(what, err, w.over(false, "git -C "+word(r.Path)+" remote add origin "+word(address)))
	}
	if at, err := r.tree().line(ctx, "remote", "get-url", remote); err == nil && at != address {
		left = ", and its address is not " + address + ", which is left as it is"
	}
	if r.tree().commit(ctx, "refs/heads/"+r.Branch) == "" {
		_, err := r.tree().git(ctx, "fetch", "--quiet", remote)
		if err == nil {
			_, err = r.tree().git(ctx, "branch", "--quiet", "--track", r.Branch, remote+"/"+r.Branch)
		}
		if err != nil {
			return w.stops(what, err, "push the branch "+r.Branch+" to "+address+", and run "+w.again())
		}
		did = append(did, "made the branch "+r.Branch)
	}
	if len(did) != 0 {
		w.did(what, strings.Join(did, ", and ")+left)
	} else {
		w.ok(what, r.Path+" is there"+left)
	}
	return nil
}

func (w *newWorker) head(ctx context.Context, s client.SignIn) error {
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	_, err := s.Head(ctx, w.Name)
	return err
}

func (w *newWorker) signIn(ctx context.Context) error {
	const what = "sign-in"
	all, err := client.SignIns()
	if err != nil {
		return w.stops(what, err, w.again())
	}
	var s client.SignIn
	i := slices.IndexFunc(all, func(s client.SignIn) bool { return s.Server == w.Server })
	if i >= 0 {
		if s, err = w.f.signedIn(ctx, w.Server); err == nil {
			err = w.head(ctx, s)
		}
	}
	made := i < 0 || client.Status(err) == http.StatusUnauthorized
	if made {
		s, err = client.Login(ctx, w.Server, true, func(format string, args ...any) { w.asks(what, fmt.Sprintf(format, args...)) })
		if err != nil {
			return w.stops(what, err, w.again())
		}
		err = w.head(ctx, s)
	}
	switch {
	case client.Status(err) == http.StatusNotFound:
		return w.stops(what, fmt.Errorf("%s has no factory %s for %s, who is signed in there", w.Server, w.Name, s.Principal),
			w.over(false, word(w.program)+" logout "+w.Server)+", then "+w.again()+", and confirm it as one who has the factory")
	case err != nil:
		return w.stops(what, err, w.again()+", once "+w.Server+" answers")
	case made:
		w.did(what, "signed in to "+w.Server+" as a device of "+s.Principal)
	default:
		w.ok(what, "signed in to "+w.Server+" as "+s.Principal)
	}
	return nil
}

func (w *newWorker) join(ctx context.Context) error {
	const what = "join"
	was, err := w.f.joined()
	if err != nil {
		return w.stops(what, err, w.again())
	}
	if was != nil && (was.Server != w.Server || was.Name != w.Name) {
		return w.stops(what, fmt.Errorf("it has joined %s as %s, and that is left as it is", was.Server, was.Name),
			w.over(false, "cd "+word(w.root)+" && "+word(w.program)+" join "+w.Server))
	}
	if was == nil {
		if _, err := w.f.Join(ctx, w.Server, ""); err != nil {
			return w.stops(what, err, w.again())
		}
	}
	source, err := w.f.source()
	if err == nil {
		err = w.f.hold(ctx, source)
	}
	if err != nil {
		return w.stops(what, err, w.Push)
	}
	said := "joined to " + w.Server + " as " + w.Name
	hosts, err := w.f.askHosts(ctx, w.Server, w.Name)
	if err != nil {
		return w.stops(what, err, w.again())
	}
	if slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.This && h.Signed != cloud.ByDevice }) {
		said += ", signed in as a person, which is left as it is; as a device it only works: " + w.over(false, word(w.program)+" login --device "+w.Server)
	}
	if was == nil {
		w.did(what, said)
	} else {
		w.ok(what, said)
	}
	return nil
}

func (w *newWorker) named(ctx context.Context) (map[string]Agent, error) {
	source, err := w.f.source()
	if err != nil {
		return nil, err
	}
	return w.f.agentsHere(ctx, source)
}

func (w *newWorker) says(what, question string) (yes bool) {
	w.asks(what, question+"? yes or no")
	said, _ := w.in.ReadString('\n')
	return slices.Contains([]string{"yes", "y"}, strings.ToLower(strings.TrimSpace(said)))
}

func (w *newWorker) tools(ctx context.Context) error {
	source, err := w.f.source()
	var tools map[string]Tool
	if err == nil {
		tools, err = w.f.toolsAt(ctx, source)
	}
	var agents map[string]Agent
	if err == nil {
		agents, err = w.f.agentsAt(ctx, source)
	}
	var c Config
	if err == nil {
		c, err = w.f.configAt(ctx, source)
	}
	if err != nil {
		return w.stops("tools", err, "satelle check")
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if len(t.Secrets) != 0 && !w.f.readsAny(ctx, c, t.Secrets) {
			w.ok(toolOf(name, t.Version), "not needed: this machine reads none of its secrets")
			continue
		}
		narrow := func(err error) bool { return t.gone(name, err.Error()) && len(usersOf(t.program(name), agents)) != 0 }
		if err := w.tool(ctx, name, t); err != nil && t.everywhere() && !narrow(err) {
			w.missing = append(w.missing, name)
		}
	}
	return nil
}

func (w *newWorker) tool(ctx context.Context, name string, t Tool) error {
	what := toolOf(name, t.Version)
	at, err := w.f.toolFault(ctx, name, t)
	if err == nil {
		w.ok(what, at)
		return nil
	}
	if w.Tools || w.says(what, fmt.Sprintf("%v; may Satelle install %s %s from %s on %s, for its own use", err, name, t.Version, t.URL, w.Machine)) {
		failed := t.install(ctx, name, w.f.toolsDir())
		if failed == nil {
			w.did(what, "installed for the use of Satelle alone: "+filepath.Join(w.f.toolsDir(), "bin", t.program(name)))
			return nil
		}
		w.fault(what, failed, w.again()+" --tools")
		return err
	}
	w.fault(what, err, w.again()+" --tools")
	return err
}

func (w *newWorker) without() error {
	return errors.New("it gets no work until it has " + strings.Join(w.missing, ", ") + " as the list has it")
}

func (w *newWorker) trusts(ctx context.Context) error {
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops("trust", err, "satelle check")
	}
	asks := map[string]*trust{}
	for _, a := range agents {
		if _, err := w.f.finds(a.Program); err == nil && adapters[a.Program].trust != nil {
			asks[a.Program] = adapters[a.Program].trust
		}
	}
	for _, program := range slices.Sorted(maps.Keys(asks)) {
		w.trusted(program, asks[program])
	}
	return nil
}

func (w *newWorker) trusting(program string, t *trust) (is bool, fix string, err error) {
	is, err = t.holds(w.home, w.root)
	switch {
	case err != nil:
		return false, w.over(true, "cd "+word(w.root)+" && "+program), err
	case !is && within(w.root, w.home):
		return false, "move the factory to a folder of its own", fmt.Errorf("the factory is the home folder %s, and no program is told to trust that", w.root)
	}
	return is, w.again() + " --trust", nil
}

func (w *newWorker) trusted(program string, t *trust) {
	what := "trust of " + program
	is, fix, err := w.trusting(program, t)
	switch {
	case err != nil:
		w.fault(what, err, fix)
		return
	case is:
		w.ok(what, program+" trusts "+w.root)
		return
	}
	if !w.Trust {
		if !w.says(what, fmt.Sprintf("may %s on %s trust the folder %s, and no other", program, w.Machine, w.root)) {
			w.ok(what, "it is not set; "+w.again()+" --trust sets it")
			return
		}
	}
	if err := t.add(w.home, w.root); err != nil {
		w.fault(what, err, w.over(true, "cd "+word(w.root)+" && "+program))
		return
	}
	w.did(what, program+" trusts "+w.root+" now")
}

func (w *newWorker) service(ctx context.Context) error {
	const what = "service"
	did, err := Install(ctx, false, "")
	if errors.As(err, new(Another)) {
		for _, part := range LookAtService(ctx, w.root, false).Parts[:2] {
			if !part.Works {
				return w.stops(what, errors.New(part.What+": "+part.Fault+": "+part.Fix), w.over(false, "cd "+word(w.root)+" && "+word(w.program)+" status"))
			}
		}
		err = nil
	}
	if err != nil {
		return w.stops(what, err, w.over(false, word(w.program)+" service install"))
	}
	said, err := Give(w.root)
	if err != nil {
		return w.stops(what, err, w.over(false, "cd "+word(w.root)+" && "+word(w.program)+" status"))
	}
	if said != "" {
		did = append(did, said)
	}
	if len(did) != 0 {
		w.did(what, strings.Join(did, ", "))
	} else {
		w.ok(what, "it runs, and works for "+w.root)
	}
	if ServedByHand(w.root) {
		w.ok(what, waitsForHand(w.root))
	}
	w.lacks, w.allows = BootLacks(ctx)
	return nil
}

func (f *Factory) askAgents() (time.Time, error) {
	now := time.Now()
	return now, replace(f.runtime(askedFile), now.Format(time.RFC3339Nano))
}

func answers(name string, a Agent, kept cloud.Agent, asked, now time.Time) bool {
	n := stateOf(name, a, kept, engine.Limit{}, now)
	return n.State == cloud.AtLimit || n.Checked.After(asked)
}

func (w *newWorker) agents(ctx context.Context) error {
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops("agents", err, "satelle check")
	}
	left := slices.Sorted(maps.Keys(agents))
	var gone []string
	for name, a := range agents {
		if _, err := w.f.finds(a.Program); err != nil {
			gone = append(gone, name)
		}
	}
	asked, err := w.f.askAgents()
	if err != nil {
		return w.stops("agents", err, w.again())
	}
	for end := time.Now().Add(toAnswer); ; wait(ctx, every) {
		kept, err := w.f.checked()
		if err != nil {
			return w.stops("agents", err, w.again())
		}
		over, now := ctx.Err() != nil || time.Now().After(end), time.Now()
		for _, name := range gone {
			a := agents[name]
			kept[name] = resultOf(name, a, engine.Report{Verdict: engine.Cannot, Reason: cloud.NotInstalled(a.Program)}, now)
		}
		var states []cloud.Agent
		for name, a := range agents {
			states = append(states, stateOf(name, a, kept[name], engine.Limit{}, now))
		}
		waits := func(name string) bool {
			return slices.Contains(left, name) && !answers(name, agents[name], kept[name], asked, now)
		}
		left = slices.DeleteFunc(slices.Clone(left), func(name string) bool {
			a, n := agents[name], kept[name]
			answered := !waits(name)
			done := answered && !(n.State == cloud.Failing && waits(a.Fallback))
			if done || over {
				w.judge(name, a, n, answered, cloud.StandIn(states, name))
			}
			return done
		})
		if len(left) == 0 || over {
			return nil
		}
	}
}

func (w *newWorker) judge(name string, a Agent, kept cloud.Agent, now bool, standIn string) {
	what, use := "agent "+name, adapters[a.Program]
	if !a.counts(kept) || kept.Checked.IsZero() {
		w.fault(what, errors.New("it is not checked yet: the service did not ask it in "+toAnswer.String()), w.again())
		return
	}
	then := ""
	if !now {
		then = ", when it was last asked at " + kept.Checked.Local().Format(time.DateTime)
	}
	trusts, fix, untold := true, "", error(nil)
	if use.trust != nil {
		trusts, fix, untold = w.trusting(a.Program, use.trust)
	}
	switch {
	case kept.State == cloud.AtLimit && kept.Until.After(time.Now()):
		w.ok(what, "works, and is at its limit until "+kept.Until.Local().Format(time.DateTime))
	case kept.State == cloud.AtLimit:
		w.fault(what, fmt.Errorf("it is not checked yet: it was at its limit until %s, and has not worked since", kept.Until.Local().Format(time.DateTime)), w.again())
	case kept.State != cloud.Failing:
		w.ok(what, "works"+then)
	case standIn != "":
		w.ok(what, a.Program+" is "+cloud.Away(kept.Reason)+then+", and its fallback "+standIn+" does its work here")
	case cloud.Absent(kept.Reason):
		w.fault(what, fmt.Errorf("%s is not installed%s", a.Program, then), w.over(true, use.install))
	case cloud.SignedOut(kept.Reason):
		w.fault(what, fmt.Errorf("%s is not signed in%s: %s", a.Program, then, kept.Reason), w.over(true, systemOf(runtime.GOOS).within(use.signIn)))
	case untold != nil:
		w.fault(what, fmt.Errorf("%s does not work%s: %s; %w", a.Program, then, kept.Reason, untold), fix)
	case !trusts:
		w.fault(what, fmt.Errorf("%s does not trust the folder %s%s: %s", a.Program, w.root, then, kept.Reason), fix)
	default:
		w.fault(what, fmt.Errorf("%s does not work%s: %s", a.Program, then, kept.Reason), w.over(true, "cd "+word(w.root)+" && "+word(w.program)+" doctor"))
	}
}

func (w *newWorker) seen(ctx context.Context) error {
	const what = "worker"
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops(what, err, "satelle check")
	}
	for end := time.Now().Add(toShow); ; wait(ctx, every) {
		hosts, err := w.f.askHosts(ctx, w.Server, w.Name)
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This && h.Serves && len(h.Agents) == len(agents) }); i >= 0 {
			name, page := cloud.NameOf(hosts, hosts[i].ID), w.Server+cloud.PageOf(w.Name)
			if len(w.missing) != 0 {
				w.fault(what, fmt.Errorf("%s has joined %s, and lacks tools: %w: %s", name, w.Name, w.without(), page), w.again()+" --tools")
				return nil
			}
			w.ok(what, name+" works for "+w.Name+": "+page)
			return nil
		}
		if ctx.Err() != nil || time.Now().After(end) {
			if err == nil {
				err = fmt.Errorf("%s does not show it at work in %s", w.Server, toShow)
			}
			return w.stops(what, err, w.over(false, "cd "+word(w.root)+" && "+word(w.program)+" status"))
		}
	}
}
