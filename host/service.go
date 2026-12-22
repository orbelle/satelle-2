package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	refusedFor = time.Minute
	quietLooks = 2
	quietFleet = 4
)

type service struct {
	tell     func(string)
	mu       sync.Mutex
	said     map[string]string
	works    map[string]*work
	later    map[string]time.Time
	path     programs
	program  string
	was      os.FileInfo
	draining bool
}

type work struct {
	factory atomic.Pointer[Factory]
	stop    context.CancelFunc
	done    chan struct{}
	err     error
	quiet   int
}

func (w *work) over() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

func (s *service) say(about, what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.said[about] != what {
		s.said[about] = what
		if what != "" {
			s.tell(what)
		}
	}
}

func Work(ctx context.Context, tell func(string)) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	was, err := os.Stat(program)
	if err != nil {
		return err
	}
	s := &service{tell: tell, said: map[string]string{}, works: map[string]*work{}, later: map[string]time.Time{},
		path: programs{first: os.Getenv("PATH")}, program: program, was: was}
	defer s.end()
	for ctx.Err() == nil && !s.round(ctx) {
		wait(ctx, again)
	}
	return nil
}

func (s *service) end() {
	for _, w := range s.works {
		w.stop()
	}
	for _, w := range s.works {
		<-w.done
	}
}

func (s *service) round(ctx context.Context) (over bool) {
	s.collect()
	if s.draining || s.replaced(ctx) {
		s.draining = true
		s.say("the program", draining)
		return s.drained()
	}
	if s.path.stale() {
		if err := s.path.learn(ctx); err != nil && ctx.Err() == nil {
			what := err.Error() + ", and the last PATH that it said stays"
			if s.path.until.IsZero() {
				what = err.Error() + ", and no factory is worked for until it does"
			}
			s.say("PATH", what)
		} else {
			s.say("PATH", "")
		}
	}
	if s.path.until.IsZero() || ctx.Err() != nil {
		return false
	}
	roots, err := Factories()
	if err != nil {
		s.say("list", err.Error())
		return false
	}
	what := ""
	if len(roots) == 0 {
		what = "no factory is given to this service yet: satelle service add DIR"
	}
	s.say("list", what)
	s.serve(ctx, roots)
	return false
}

func (s *service) collect() {
	for root, w := range s.works {
		if !w.over() {
			continue
		}
		delete(s.works, root)
		switch {
		case errors.Is(w.err, errServing):
			s.say(root, waitsForHand(root))
		case w.err != nil:
			s.say(root, fmt.Sprintf("%s: %v", root, w.err))
			s.later[root] = time.Now().Add(refusedFor)
		}
	}
}

func ServedByHand(root string) bool {
	who, _ := (&Factory{Root: root}).holder()
	return who == ByHand
}

func waitsForHand(root string) string {
	return root + ": a serve started by hand works for this factory, and the service waits until it ends"
}

func (s *service) serve(ctx context.Context, roots []string) {
	listed, first := map[string]bool{}, map[string]string{}
	for _, root := range roots {
		listed[root] = true
		w := s.works[root]
		id, err := identity(root)
		var why string
		switch {
		case !exists(filepath.Join(root, folder, configFile)):
			why = "there is no factory here now, and the service looks again"
		case err != nil && w == nil:
			why = err.Error()
		case err != nil:
		case id == "":
			why = "nothing is applied yet, and the service works for it when something is"
		case first[id] != "":
			why = "the service works for this factory in " + first[id] + ", and not here: satelle service drop " + root
		default:
			first[id] = root
		}
		switch {
		case why != "":
			s.say(root, root+": "+why)
			if w != nil {
				w.stop()
			}
		case w != nil || time.Now().Before(s.later[root]):
		case (&Factory{Root: root}).Serving():
			s.say(root, waitsForHand(root))
		default:
			s.begin(ctx, root)
		}
	}
	for root, w := range s.works {
		if !listed[root] {
			w.stop()
			s.say(root, root+": it was taken from the service")
		}
	}
}

func (s *service) begin(ctx context.Context, root string) {
	ctx, stop := context.WithCancel(ctx)
	w := &work{stop: stop, done: make(chan struct{})}
	s.works[root] = w
	go func() {
		defer close(w.done)
		defer stop()
		w.err = s.carry(ctx, root, w)
	}()
}

func (s *service) carry(ctx context.Context, root string, w *work) error {
	f, err := Open(root)
	if err != nil {
		return err
	}
	defer f.Close()
	f.lent = true
	w.factory.Store(f)
	s.say(root, root+": the service works for this factory")
	looking, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { s.judge(looking, f) })
	defer beside.Wait()
	defer done()
	return f.Serve(ctx, func(what string) { s.tell(root + ": " + what) })
}

func (s *service) judge(ctx context.Context, f *Factory) {
	about := f.Root + " " + folder
	good, at, next := "", "", time.Time{}
	for ; ctx.Err() == nil; wait(ctx, again) {
		source, err := f.source()
		if err == nil && (source == good || source == at && time.Now().Before(next)) {
			continue
		}
		if err == nil {
			_, _, err = f.load(ctx, source)
		}
		at, next = source, time.Now().Add(refusedFor)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.say(about, fmt.Sprintf("%s: its applied %s is refused, and its work waits: %v", f.Root, folder, err))
			continue
		}
		good = source
		s.say(about, "")
	}
}

func (s *service) replaced(ctx context.Context) bool {
	now, err := os.Stat(s.program)
	if err != nil || os.SameFile(now, s.was) && now.Size() == s.was.Size() && now.ModTime().Equal(s.was.ModTime()) {
		return false
	}
	limited, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	cmd := exec.CommandContext(limited, s.program, "version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err == nil && !strings.HasPrefix(string(out), "satelle ") {
		err = errors.New("it does not say its version")
	}
	if err != nil {
		if ctx.Err() == nil {
			s.say("the program", fmt.Sprintf("%s has changed and does not run, so this one goes on: %v", s.program, err))
		}
		return false
	}
	return true
}

func (s *service) drained() bool {
	all := true
	for _, w := range s.works {
		f := w.factory.Load()
		if f == nil {
			all = false
			continue
		}
		f.Drain()
		if w.quiet++; !f.Idle() {
			w.quiet = 0
		}
		looks := quietLooks
		if f.role.many() {
			looks = quietFleet
		}
		all = all && w.quiet >= looks
	}
	return all
}
