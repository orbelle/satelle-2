package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	PhaseStopping = "stopping"
	PhaseEnded    = "ended"
	factoryRoot   = "SATELLE_FACTORY"
	factoryFrom   = "SATELLE_FACTORY_URL"
	signInWith    = "SATELLE_AGENT_SIGNIN_KEY"
	healthAt      = "SATELLE_HEALTH_PORT"
	forFactories  = "FACTORY_"

	everyLook = time.Second
	toEnd     = 10 * time.Second
)

var (
	givenToOne = regexp.MustCompile(`^` + forFactories + `([1-9][0-9]{0,8})_(.+)$`)
	wouldLeak  = []string{factoryFrom, signInWith, factory.GitToken}
	notOf      = map[string]string{
		factory.ShutOut:       "the server refuses its sign-in",
		factory.StandingStill: fmt.Sprintf("satelle serve has not turned for %.0f minutes", factory.StillAfter.Minutes()),
	}
)

type FactoryState struct {
	Number int
	Name   string
	Phase  string
	Well   bool
	Fault  string `json:",omitempty"`
}

func (s FactoryState) title() string {
	title := fmt.Sprintf("factory %d", s.Number)
	if s.Name != "" {
		title += ", " + s.Name
	}
	return title
}

func (s FactoryState) String() string {
	if s.Well {
		return s.title() + ": well, " + s.Phase
	}
	return s.title() + ": not well, " + s.Phase + ": " + s.Fault
}

type Several struct {
	folder string
	shared map[string]string
	all    []*oneOf
	tell   func(string)
	out    io.Writer
	mu     sync.Mutex
}

type oneOf struct {
	given map[string]string
	home  string
	now   FactoryState
	mends bool
}

func GivenFactories(environment []string) (*Several, error) {
	s := &Several{shared: map[string]string{}}
	found, several := map[int]*oneOf{}, false
	for _, e := range environment {
		name, value, _ := strings.Cut(e, "=")
		of := givenToOne.FindStringSubmatch(name)
		if of == nil {
			if !strings.HasPrefix(name, forFactories) {
				s.shared[name] = value
			}
			continue
		}
		number, err := strconv.Atoi(of[1])
		if err != nil {
			return nil, err
		}
		if found[number] == nil {
			found[number] = &oneOf{given: map[string]string{}, now: FactoryState{Number: number, Phase: factory.SigningIn, Well: true}}
		}
		found[number].given[of[2]] = value
		several = several || strings.HasPrefix(of[2], "SATELLE_")
	}
	if !several {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		home, err = filepath.EvalSymlinks(home)
	}
	if err != nil {
		return nil, err
	}
	s.folder = filepath.Join(home, "factories")
	if at, err := filepath.EvalSymlinks(s.folder); err == nil {
		s.folder = at
	}
	for _, number := range slices.Sorted(maps.Keys(found)) {
		o := found[number]
		o.home = filepath.Join(s.folder, strconv.Itoa(number))
		o.now.Name = o.name()
		s.all = append(s.all, o)
	}
	return s, nil
}

func (o *oneOf) root() string { return filepath.Join(o.home, "work", "factory") }

func (o *oneOf) program() string { return filepath.Join(o.home, ".local", "bin", "satelle") }

func (o *oneOf) temporary() string { return filepath.Join(o.home, "tmp") }

func (o *oneOf) start() factory.Start { return factory.Start{Home: o.home, Root: o.root()} }

func (o *oneOf) name() string {
	if name, err := nameIn(o.root()); err == nil && name != "" {
		return name
	}
	from, _, _ := strings.Cut(o.given[factoryFrom], "?")
	from, _, _ = strings.Cut(from, "#")
	if from == "" {
		return ""
	}
	base := path.Base(from)
	return strings.TrimSuffix(base[strings.LastIndex(base, ":")+1:], ".git")
}

func (s *Several) environment(o *oneOf) (environment []string) {
	of := maps.Clone(s.shared)
	maps.Copy(of, o.given)
	maps.DeleteFunc(of, func(name, _ string) bool { return strings.HasPrefix(name, "XDG_") || name == healthAt })
	of["HOME"], of["TMPDIR"], of[factoryRoot], of[factory.IsApart] = o.home, o.temporary(), o.root(), "1"
	of["PATH"] = filepath.Dir(o.program()) + string(os.PathListSeparator) + of["PATH"]
	for _, name := range slices.Sorted(maps.Keys(of)) {
		environment = append(environment, name+"="+of[name])
	}
	return environment
}

func (s *Several) Prepare() error {
	for _, name := range wouldLeak {
		if s.shared[name] != "" {
			return fmt.Errorf("%s is given beside variables with %sN_, and every factory would get it: give it to one, as in %s1_%s", name, forFactories, forFactories, name)
		}
	}
	if err := errors.Join(factory.Closes(), factory.InDomain(s.folder, "", func() error { return nil })); err != nil {
		return fmt.Errorf("the factories that it is given cannot be kept apart here, because this is not allowed: %w", err)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	for _, o := range s.all {
		for _, dir := range []string{o.temporary(), filepath.Dir(o.program()), filepath.Dir(o.root())} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		if err := copies(program, o.program()); err != nil {
			return err
		}
	}
	return s.keep()
}

func copies(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	part := to + ".part"
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return os.Rename(part, to)
}

func (s *Several) stateFile() string { return filepath.Join(s.folder, "state.json") }

func (s *Several) keep() error {
	var all []FactoryState
	for _, o := range s.all {
		all = append(all, o.now)
	}
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return factory.WriteSynced(s.stateFile(), data)
}

func (s *Several) States() (all []FactoryState, err error) {
	data, err := os.ReadFile(s.stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("the worker for these factories has not started here")
	}
	if err == nil {
		err = json.Unmarshal(data, &all)
	}
	return all, err
}

func (s *Several) Phases() (phases []string, well bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.all {
		phases, well = append(phases, o.now.Phase), well || !o.mends
	}
	return phases, well
}

func (s *Several) marks(o *oneOf, phase, fault string, mends bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := o.now
	o.now.Name, o.now.Phase, o.now.Fault, o.now.Well, o.mends = o.name(), phase, strings.Join(strings.Fields(factory.Veil(fault)), " "), fault == "", mends
	if o.now == was {
		return
	}
	s.tell(o.now.String())
	if err := s.keep(); err != nil {
		s.tell("how the factories are cannot be written: " + err.Error())
	}
}

func (s *Several) Work(ctx context.Context, tell func(string), out io.Writer) {
	s.tell, s.out = tell, out
	var all sync.WaitGroup
	for _, o := range s.all {
		all.Go(func() {
			for ctx.Err() == nil {
				why := s.turn(ctx, o)
				if ctx.Err() != nil {
					return
				}
				s.marks(o, PhaseEnded, why, true)
				factory.Wait(ctx, factory.Pause)
			}
		})
	}
	all.Wait()
}

type titled struct {
	s *Several
	o *oneOf
}

func (n titled) Write(line []byte) (int, error) {
	n.s.mu.Lock()
	title := n.o.now.title()
	n.s.mu.Unlock()
	_, err := fmt.Fprintf(n.s.out, "%s: %s\n", title, strings.TrimSuffix(string(line), "\n"))
	return len(line), err
}

func (s *Several) turn(ctx context.Context, o *oneOf) (why string) {
	start := o.start()
	if err := start.Forget(); err != nil {
		return err.Error()
	}
	last := ""
	says := &factory.Lines{Mu: &sync.Mutex{}, Keep: titled{s, o}, Each: func(line []byte) { last = cmp.Or(strings.TrimSpace(string(line)), last) }}
	cmd := exec.Command(o.program(), "worker", "--start")
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = o.home, s.environment(o), says, says, factory.Drained
	if err := factory.InDomain(s.folder, o.home, cmd.Start); err != nil {
		return err.Error()
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		cmd.Wait()
		says.End()
	}()
	looks := time.NewTicker(everyLook)
	defer looks.Stop()
	for {
		select {
		case <-ctx.Done():
			cmd.Process.Signal(syscall.SIGTERM)
			<-over
			return ""
		case <-over:
			why = "it ended by itself: " + cmd.ProcessState.String()
			if last != "" {
				why += ": " + last
			}
			return why
		case <-looks.C:
		}
		phase, well := start.Well()
		why = notOf[phase]
		if now, is := start.Starting(); is {
			why = now.Fault
		}
		s.marks(o, phase, why, !well)
		if !well {
			cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-over:
			case <-time.After(toEnd):
				cmd.Process.Kill()
				<-over
			}
			return why
		}
	}
}

func (s *Several) In(ctx context.Context, number string, args []string) (*exec.Cmd, error) {
	i := slices.IndexFunc(s.all, func(o *oneOf) bool { return strconv.Itoa(o.now.Number) == number })
	if i < 0 {
		return nil, fmt.Errorf("no factory %s is given here", number)
	}
	if err := factory.Closes(); err != nil {
		return nil, err
	}
	o := s.all[i]
	cmd := exec.CommandContext(ctx, o.program(), args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.Env = slices.DeleteFunc(s.environment(o), func(e string) bool { return strings.HasPrefix(e, signInWith+"=") })
	if cmd.Dir = o.root(); !factory.Exists(cmd.Dir) {
		cmd.Dir = o.home
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd, factory.InDomain(s.folder, o.home, cmd.Start)
}
