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
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
)

const (
	toLook    = time.Minute
	toAnswer  = 4 * time.Minute
	toShow    = time.Minute
	foundMark = "satelle-program-of-the-machine"
	cutOff    = 255
)

const findPath = `path=$(printf '%s\n' "$said" | sed -n '/^` + factory.Marked + `$/{n;p;q;}')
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

type Step struct {
	What  string
	Did   bool
	Asks  bool
	Said  string
	Fault string
	Fix   string
}

type Steps struct {
	Say   func(Step)
	Wrong int
}

func (s *Steps) ok(what, said string)  { s.Say(Step{What: what, Said: factory.Veil(said)}) }
func (s *Steps) did(what, said string) { s.Say(Step{What: what, Did: true, Said: factory.Veil(said)}) }

func (s *Steps) asks(what, said string) {
	s.Say(Step{What: what, Asks: true, Said: factory.Veil(said)})
}

func (s *Steps) fault(what string, err error, fix string) {
	s.Wrong++
	s.Say(Step{What: what, Fault: factory.Veil(err.Error()), Fix: fix})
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

type HandedTo struct {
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
	s := &Steps{Say: to.Say}
	h := f.handsTo(ctx, to, s)
	if s.Wrong != 0 {
		return to.unfinished()
	}
	s.ok("this machine", fmt.Sprintf("the factory %s of %s, and %s", h.Name, h.Server, to.Line))
	program := to.program(ctx, s)
	if s.Wrong != 0 {
		return to.unfinished()
	}
	order, err := json.Marshal(h)
	if err != nil {
		return err
	}
	cmd := to.ssh(ctx, factory.Word(program)+" worker --here")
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

func (f *Factory) handsTo(ctx context.Context, to Remote, s *Steps) HandedTo {
	const what = "this machine"
	h := HandedTo{Machine: to.Machine, Trust: to.Trust, Tools: to.Tools, Repositories: map[string]string{}}
	if !to.Released {
		s.fault(what, errors.New("this program is no release, and the other machine is given the same one"), "satelle update")
	}
	if err := factory.Plain("SATELLE_RELEASE_BASE", factory.ReleaseBase()); err != nil {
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
	if h.Applied, err = f.Source(); err != nil {
		s.fault(what, err, "satelle apply")
		return h
	}
	c, err := f.ConfigAt(ctx, h.Applied)
	if err != nil {
		s.fault(what, err, "satelle check")
		return h
	}
	address := func(of string, r factory.Repository) (remote, url string) {
		remote, err := r.Remote(ctx)
		if err != nil {
			s.fault(what, err, "git -C "+factory.Word(r.Path)+" remote add origin ADDRESS")
			return "", ""
		}
		if url, err = r.Tree().Line(ctx, "remote", "get-url", remote); err == nil {
			err = factory.Plain(of, url)
		}
		if err != nil {
			s.fault(what, err, "git -C "+factory.Word(r.Path)+" remote set-url "+remote+" ADDRESS")
		}
		return remote, url
	}
	h.Branch, _ = f.Tree().Line(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	remote := ""
	remote, h.Address = address("the factory", factory.Repository{Path: f.Root, Branch: h.Branch})
	h.Push = strings.Join([]string{"git -C", factory.Word(f.Root), "push", remote, factory.Word(cmp.Or(h.Branch, "HEAD:BRANCH"))}, " ")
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
	last, err := f.Store.Last()
	for end := time.Now().Add(factory.Answering); err == nil; factory.Wait(ctx, factory.Every) {
		j, err := f.Membership()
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
	cmd.Stdin = strings.NewReader("said=$(\"${SHELL:-/bin/sh}\" -l -i -c " + factory.Word(factory.SayPath) + " < /dev/null 2> /dev/null)\n" + findPath + text)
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

func (to Remote) program(ctx context.Context, s *Steps) string {
	const what = "program"
	is := func(p programThere) bool { return p.line == to.Line }
	found, err := to.programs(ctx)
	if errors.Is(err, errNoWay) {
		s.fault("ssh", err, "ssh "+factory.Word(to.Machine)+" once, to accept the machine, or ssh-copy-id "+factory.Word(to.Machine)+", so that it asks for no password")
		return ""
	}
	if err != nil {
		s.fault("ssh", err, "ssh "+factory.Word(to.Machine)+" /bin/sh -c true")
		return ""
	}
	if i := slices.IndexFunc(found, is); i >= 0 {
		s.ok(what, found[i].path+" is "+to.Line)
		return found[i].path
	}
	for _, p := range found {
		if v := strings.Fields(p.line); len(v) > 1 && factory.NewerThan(v[1], to.Version) {
			s.fault(what, fmt.Errorf("%s there is %s, which is newer than this %s", p.path, p.line, to.Version), "satelle update")
			return ""
		}
	}
	var installer strings.Builder
	if err := factory.Download(ctx, factory.ReleaseBase()+"/download/v"+to.Version+"/install.sh", &installer); err != nil {
		s.fault(what, err, "satelle update, when this release is no longer there")
		return ""
	}
	if _, err := to.script(ctx, "SATELLE_VERSION="+factory.Word(to.Version)+"\nSATELLE_RELEASE_BASE="+factory.Word(factory.ReleaseBase())+"\nexport SATELLE_VERSION SATELLE_RELEASE_BASE\n"+installer.String()); err != nil {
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
	s.fault(what, err, "ssh "+factory.Word(to.Machine)+", and look for satelle on the PATH of the login shell")
	return ""
}

var errStops = errors.New("this step failed")

type NewWorker struct {
	HandedTo
	Steps
	In      *bufio.Reader
	program string
	Home    string
	AtRoot  string
	F       *Factory
	lacks   error
	allows  string
	missing []string
}

func BecomeWorker(ctx context.Context, in io.Reader, say func(Step)) error {
	w := &NewWorker{Steps: Steps{Say: say}, In: bufio.NewReader(in)}
	line, err := w.In.ReadString('\n')
	if err != nil || json.Unmarshal([]byte(line), &w.HandedTo) != nil || w.Machine == "" || w.Root == "" {
		return errors.New("satelle worker --here is run over ssh by satelle worker MACHINE, on another machine")
	}
	if w.program, err = os.Executable(); err != nil {
		return err
	}
	defer func() {
		if w.F != nil {
			w.F.Close()
		}
	}()
	for _, do := range []func(context.Context) error{w.environment, w.factory, w.repositories, w.signIn, w.join, w.tools, w.Trusts, w.service, w.Agents, w.seen} {
		if err := do(ctx); err != nil {
			break
		}
	}
	if w.lacks != nil {
		w.fault("start at boot", w.lacks, w.over(true, w.allows))
	}
	if w.Wrong != 0 {
		return Remote{Machine: w.Machine}.unfinished()
	}
	return nil
}

func (w *NewWorker) stops(what string, err error, fix string) error {
	w.fault(what, err, fix)
	return errStops
}

func (w *NewWorker) over(asks bool, command string) string {
	way := "ssh "
	if asks {
		way = "ssh -t "
	}
	return way + factory.Word(w.Machine) + " " + factory.Word(command)
}

func (w *NewWorker) again() string { return "satelle worker " + w.Machine }

func (w *NewWorker) environment(ctx context.Context) error {
	const what = "login shell"
	path, config, err := factory.LoginEnvironment(ctx, os.Getenv("PATH"))
	if err == nil {
		err = os.Setenv("PATH", path)
	}
	if err == nil && config != "" {
		err = os.Setenv("XDG_CONFIG_HOME", config)
	} else if err == nil {
		err = os.Unsetenv("XDG_CONFIG_HOME")
	}
	if err == nil {
		w.Home, err = realHome()
	}
	if err != nil {
		return w.stops(what, err, "ssh -t "+factory.Word(w.Machine)+", and mend what its login shell runs")
	}
	w.ok(what, factory.LoginShell()+" says where the programs are")
	return nil
}

func vacant(dir string) (bool, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return err == nil && len(files) == 0, err
}

func (w *NewWorker) clone(ctx context.Context, what, address, to string, more ...string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return w.stops(what, err, "make "+factory.Word(filepath.Dir(to))+" there, or make the path relative in "+factory.ConfigFile+" and apply it")
	}
	if _, err := (factory.Tree{Dir: w.Home}).Git(ctx, slices.Concat([]string{"clone", "--quiet"}, more, []string{"--", address, to})...); err != nil {
		return w.stops(what, err, "give "+w.Machine+" access to "+address+", and run "+w.again())
	}
	return nil
}

func nameIn(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, factory.Folder, factory.ConfigFile))
	if err != nil {
		return "", err
	}
	var c struct{ Name string }
	return c.Name, toml.Unmarshal(data, &c)
}

func (w *NewWorker) factory(ctx context.Context) error {
	const what = "factory"
	root := w.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(w.Home, root)
	}
	away := w.over(false, "mv "+factory.Word(root)+" "+factory.Word(root+".old"))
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
	inGit := factory.Tree{Dir: root, Ceiling: filepath.Dir(root)}
	_, noGit := inGit.Line(ctx, "rev-parse", "--git-dir")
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
	w.AtRoot = root
	push := fmt.Errorf("the applied commit %s is not at %s", w.Applied, w.Address)
	if inGit.Commit(ctx, w.Applied) == "" {
		if _, err := inGit.Git(ctx, "fetch", "--quiet", "--all"); err != nil {
			push = fmt.Errorf("%w: %w", push, err)
		}
		if inGit.Commit(ctx, w.Applied) == "" {
			return w.stops(what, push, w.Push)
		}
	}
	if w.F, err = Open(root); err != nil {
		return w.stops(what, err, w.again())
	}
	w.F.Tells(func(said string) { w.ok("address", said) })
	if empty {
		w.did(what, "cloned "+w.Address+" to "+root)
		return nil
	}
	changed, err := inGit.Git(ctx, "status", "--porcelain", "-z", "--no-renames")
	if err != nil {
		return w.stops(what, err, away)
	}
	said := root + " is there"
	if n := len(factory.Names(changed)); n != 0 {
		said += fmt.Sprintf(", and what is not committed in it is left as it is: %d", n)
	}
	w.ok(what, said)
	return nil
}

func (w *NewWorker) repositories(ctx context.Context) error {
	c, err := w.F.ConfigAt(ctx, w.Applied)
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

func (w *NewWorker) repository(ctx context.Context, name string, r factory.Repository) error {
	what, address := "repository "+name, w.Repositories[name]
	away := w.over(false, "mv "+factory.Word(r.Path)+" "+factory.Word(r.Path+".old"))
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
	} else if _, err := r.Tree().Line(ctx, "rev-parse", "--git-dir"); err != nil {
		return w.stops(what, fmt.Errorf("%s is a folder with files there and no repository, and it is left as it is", r.Path), away)
	}
	left := ""
	remote, err := r.Remote(ctx)
	if err != nil {
		return w.stops(what, err, w.over(false, "git -C "+factory.Word(r.Path)+" remote add origin "+factory.Word(address)))
	}
	if at, err := r.Tree().Line(ctx, "remote", "get-url", remote); err == nil && at != address {
		left = ", and its address is not " + address + ", which is left as it is"
	}
	if r.Tree().Commit(ctx, "refs/heads/"+r.Branch) == "" {
		_, err := r.Tree().Git(ctx, "fetch", "--quiet", remote)
		if err == nil {
			_, err = r.Tree().Git(ctx, "branch", "--quiet", "--track", r.Branch, remote+"/"+r.Branch)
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

func (w *NewWorker) head(ctx context.Context, s client.SignIn) error {
	ctx, cancel := context.WithTimeout(ctx, factory.Answering)
	defer cancel()
	_, err := s.Head(ctx, w.Name)
	return err
}

func (w *NewWorker) signIn(ctx context.Context) error {
	const what = "sign-in"
	all, err := client.SignIns()
	if err != nil {
		return w.stops(what, err, w.again())
	}
	var s client.SignIn
	i := slices.IndexFunc(all, func(s client.SignIn) bool { return s.Server == w.Server })
	if i >= 0 {
		if s, err = w.F.SignedIn(ctx, w.Server); err == nil {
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
			w.over(false, factory.Word(w.program)+" logout "+w.Server)+", then "+w.again()+", and confirm it as one who has the factory")
	case err != nil:
		return w.stops(what, err, w.again()+", once "+w.Server+" answers")
	case made:
		w.did(what, "signed in to "+w.Server+" as a device of "+s.Principal)
	default:
		w.ok(what, "signed in to "+w.Server+" as "+s.Principal)
	}
	return nil
}

func (w *NewWorker) join(ctx context.Context) error {
	const what = "join"
	was, err := w.F.Membership()
	if err != nil {
		return w.stops(what, err, w.again())
	}
	if was != nil && (was.Server != w.Server || was.Name != w.Name) {
		return w.stops(what, fmt.Errorf("it has joined %s as %s, and that is left as it is", was.Server, was.Name),
			w.over(false, "cd "+factory.Word(w.AtRoot)+" && "+factory.Word(w.program)+" join "+w.Server))
	}
	if was == nil {
		if _, err := w.F.Join(ctx, w.Server, ""); err != nil {
			return w.stops(what, err, w.again())
		}
	}
	source, err := w.F.Source()
	if err == nil {
		err = w.F.HoldCommit(ctx, source)
	}
	if err != nil {
		return w.stops(what, err, w.Push)
	}
	said := "joined to " + w.Server + " as " + w.Name
	hosts, err := w.F.AskHosts(ctx, w.Server, w.Name)
	if err != nil {
		return w.stops(what, err, w.again())
	}
	if slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.This && h.Signed != cloud.ByDevice }) {
		said += ", signed in as a person, which is left as it is; as a device it only works: " + w.over(false, factory.Word(w.program)+" login --device "+w.Server)
	}
	if was == nil {
		w.did(what, said)
	} else {
		w.ok(what, said)
	}
	return nil
}

func (w *NewWorker) named(ctx context.Context) (map[string]factory.Agent, error) {
	source, err := w.F.Source()
	if err != nil {
		return nil, err
	}
	return w.F.AgentsHere(ctx, source)
}

func (w *NewWorker) says(what, question string) (yes bool) {
	w.asks(what, question+"? yes or no")
	said, _ := w.In.ReadString('\n')
	return slices.Contains([]string{"yes", "y"}, strings.ToLower(strings.TrimSpace(said)))
}

func (w *NewWorker) tools(ctx context.Context) error {
	source, err := w.F.Source()
	var tools map[string]factory.Tool
	if err == nil {
		tools, err = w.F.ToolsAt(ctx, source)
	}
	var agents map[string]factory.Agent
	if err == nil {
		agents, err = w.F.AgentsAt(ctx, source)
	}
	var c factory.Config
	if err == nil {
		c, err = w.F.ConfigAt(ctx, source)
	}
	if err != nil {
		return w.stops("tools", err, "satelle check")
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if len(t.Secrets) != 0 && !w.F.ReadsAny(ctx, c, t.Secrets) {
			w.ok(factory.ToolOf(name, t.Version), "not needed: this machine reads none of its secrets")
			continue
		}
		narrow := func(err error) bool {
			return t.Gone(name, err.Error()) && len(factory.UsersOf(t.Program(name), agents)) != 0
		}
		if err := w.tool(ctx, name, t); err != nil && t.Everywhere() && !narrow(err) {
			w.missing = append(w.missing, name)
		}
	}
	return nil
}

func (w *NewWorker) tool(ctx context.Context, name string, t factory.Tool) error {
	what := factory.ToolOf(name, t.Version)
	at, err := w.F.ToolFault(ctx, name, t)
	if err == nil {
		w.ok(what, at)
		return nil
	}
	if w.Tools || w.says(what, fmt.Sprintf("%v; may Satelle install %s %s from %s on %s, for its own use", err, name, t.Version, t.URL, w.Machine)) {
		failed := t.Install(ctx, name, w.F.ToolsDir())
		if failed == nil {
			w.did(what, "installed for the use of Satelle alone: "+filepath.Join(w.F.ToolsDir(), "bin", t.Program(name)))
			return nil
		}
		w.fault(what, failed, w.again()+" --tools")
		return err
	}
	w.fault(what, err, w.again()+" --tools")
	return err
}

func (w *NewWorker) without() error {
	return errors.New("it gets no work until it has " + strings.Join(w.missing, ", ") + " as the list has it")
}

func (w *NewWorker) Trusts(ctx context.Context) error {
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops("trust", err, "satelle check")
	}
	asks := map[string]*factory.Trust{}
	for _, a := range agents {
		if _, err := w.F.Finds(a.Program); err == nil && factory.Adapters[a.Program].Trust != nil {
			asks[a.Program] = factory.Adapters[a.Program].Trust
		}
	}
	for _, program := range slices.Sorted(maps.Keys(asks)) {
		w.Trusted(program, asks[program])
	}
	return nil
}

func (w *NewWorker) trusting(program string, t *factory.Trust) (is bool, fix string, err error) {
	is, err = t.Holds(w.Home, w.AtRoot)
	switch {
	case err != nil:
		return false, w.over(true, "cd "+factory.Word(w.AtRoot)+" && "+program), err
	case !is && within(w.AtRoot, w.Home):
		return false, "move the factory to a folder of its own", fmt.Errorf("the factory is the home folder %s, and no program is told to trust that", w.AtRoot)
	}
	return is, w.again() + " --trust", nil
}

func (w *NewWorker) Trusted(program string, t *factory.Trust) {
	what := "trust of " + program
	is, fix, err := w.trusting(program, t)
	switch {
	case err != nil:
		w.fault(what, err, fix)
		return
	case is:
		w.ok(what, program+" trusts "+w.AtRoot)
		return
	}
	if !w.Trust {
		if !w.says(what, fmt.Sprintf("may %s on %s trust the folder %s, and no other", program, w.Machine, w.AtRoot)) {
			w.ok(what, "it is not set; "+w.again()+" --trust sets it")
			return
		}
	}
	if err := t.Add(w.Home, w.AtRoot); err != nil {
		w.fault(what, err, w.over(true, "cd "+factory.Word(w.AtRoot)+" && "+program))
		return
	}
	w.did(what, program+" trusts "+w.AtRoot+" now")
}

func (w *NewWorker) service(ctx context.Context) error {
	const what = "service"
	did, err := factory.Install(ctx, false, "")
	if errors.As(err, new(factory.Another)) {
		for _, part := range factory.LookAtService(ctx, w.AtRoot, false).Parts[:2] {
			if !part.Works {
				return w.stops(what, errors.New(part.What+": "+part.Fault+": "+part.Fix), w.over(false, "cd "+factory.Word(w.AtRoot)+" && "+factory.Word(w.program)+" status"))
			}
		}
		err = nil
	}
	if err != nil {
		return w.stops(what, err, w.over(false, factory.Word(w.program)+" service install"))
	}
	said, err := factory.Give(w.AtRoot)
	if err != nil {
		return w.stops(what, err, w.over(false, "cd "+factory.Word(w.AtRoot)+" && "+factory.Word(w.program)+" status"))
	}
	if said != "" {
		did = append(did, said)
	}
	if len(did) != 0 {
		w.did(what, strings.Join(did, ", "))
	} else {
		w.ok(what, "it runs, and works for "+w.AtRoot)
	}
	if ServedByHand(w.AtRoot) {
		w.ok(what, waitsForHand(w.AtRoot))
	}
	w.lacks, w.allows = factory.BootLacks(ctx)
	return nil
}

func (f *Factory) AskAgents() (time.Time, error) {
	now := time.Now()
	return now, factory.Replace(f.Runtime(work.AskedFile), now.Format(time.RFC3339Nano))
}

func Answers(name string, a factory.Agent, kept cloud.Agent, asked, now time.Time) bool {
	n := factory.StateOf(name, a, kept, engine.Limit{}, now)
	return n.State == cloud.AtLimit || n.Checked.After(asked)
}

func (w *NewWorker) Agents(ctx context.Context) error {
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops("agents", err, "satelle check")
	}
	left := slices.Sorted(maps.Keys(agents))
	var gone []string
	for name, a := range agents {
		if _, err := w.F.Finds(a.Program); err != nil {
			gone = append(gone, name)
		}
	}
	asked, err := w.F.AskAgents()
	if err != nil {
		return w.stops("agents", err, w.again())
	}
	for end := time.Now().Add(toAnswer); ; factory.Wait(ctx, factory.Every) {
		kept, err := w.F.Checked()
		if err != nil {
			return w.stops("agents", err, w.again())
		}
		over, now := ctx.Err() != nil || time.Now().After(end), time.Now()
		for _, name := range gone {
			a := agents[name]
			kept[name] = factory.ResultOf(name, a, engine.Report{Verdict: engine.Cannot, Reason: cloud.NotInstalled(a.Program)}, now)
		}
		var states []cloud.Agent
		for name, a := range agents {
			states = append(states, factory.StateOf(name, a, kept[name], engine.Limit{}, now))
		}
		waits := func(name string) bool {
			return slices.Contains(left, name) && !Answers(name, agents[name], kept[name], asked, now)
		}
		left = slices.DeleteFunc(slices.Clone(left), func(name string) bool {
			a, n := agents[name], kept[name]
			answered := !waits(name)
			done := answered && !(n.State == cloud.Failing && waits(a.Fallback))
			if done || over {
				w.Judge(name, a, n, answered, cloud.StandIn(states, name))
			}
			return done
		})
		if len(left) == 0 || over {
			return nil
		}
	}
}

func (w *NewWorker) Judge(name string, a factory.Agent, kept cloud.Agent, now bool, standIn string) {
	what, use := "agent "+name, factory.Adapters[a.Program]
	if !a.Counts(kept) || kept.Checked.IsZero() {
		w.fault(what, errors.New("it is not checked yet: the service did not ask it in "+toAnswer.String()), w.again())
		return
	}
	then := ""
	if !now {
		then = ", when it was last asked at " + kept.Checked.Local().Format(time.DateTime)
	}
	trusts, fix, untold := true, "", error(nil)
	if use.Trust != nil {
		trusts, fix, untold = w.trusting(a.Program, use.Trust)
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
		w.fault(what, fmt.Errorf("%s is not installed%s", a.Program, then), w.over(true, use.Install))
	case cloud.SignedOut(kept.Reason):
		w.fault(what, fmt.Errorf("%s is not signed in%s: %s", a.Program, then, kept.Reason), w.over(true, factory.SystemOf(runtime.GOOS).Within(use.SignIn)))
	case untold != nil:
		w.fault(what, fmt.Errorf("%s does not work%s: %s; %w", a.Program, then, kept.Reason, untold), fix)
	case !trusts:
		w.fault(what, fmt.Errorf("%s does not trust the folder %s%s: %s", a.Program, w.AtRoot, then, kept.Reason), fix)
	default:
		w.fault(what, fmt.Errorf("%s does not work%s: %s", a.Program, then, kept.Reason), w.over(true, "cd "+factory.Word(w.AtRoot)+" && "+factory.Word(w.program)+" doctor"))
	}
}

func (w *NewWorker) seen(ctx context.Context) error {
	const what = "worker"
	agents, err := w.named(ctx)
	if err != nil {
		return w.stops(what, err, "satelle check")
	}
	for end := time.Now().Add(toShow); ; factory.Wait(ctx, factory.Every) {
		hosts, err := w.F.AskHosts(ctx, w.Server, w.Name)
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
			return w.stops(what, err, w.over(false, "cd "+factory.Word(w.AtRoot)+" && "+factory.Word(w.program)+" status"))
		}
	}
}
