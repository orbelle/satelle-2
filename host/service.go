package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const refusedFor = time.Minute

type service struct {
	tell    func(string)
	mu      sync.Mutex
	said    map[string]string
	works   map[string]*work
	handed  map[string]*Factory
	gone    bool
	later   map[string]time.Time
	path    programs
	watch   *programWatch
	number  string
	version string
	carries Carries
	places  places
	opener  *Opener
}

type work struct {
	id     string
	ready  atomic.Bool
	kept   atomic.Bool
	stop   context.CancelFunc
	done   chan struct{}
	before *Factory
	left   *Factory
	err    error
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

func newService(number, version string, by *Opener, tell func(string)) (*service, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	w, err := watching(program)
	s := &service{tell: tell, said: map[string]string{}, works: map[string]*work{}, handed: map[string]*Factory{}, later: map[string]time.Time{},
		path: programs{first: os.Getenv("PATH")}, watch: w, number: number, version: version, opener: by}
	s.places.tell = func(what string) { s.say("the places of the machine", what) }
	return s, err
}

func Work(ctx context.Context, number, version string, by *Opener, carries Carries, tell func(string)) (handed []*Factory, err error) {
	s, err := newService(number, version, by, tell)
	if err != nil {
		return nil, err
	}
	s.carries = carries
	for ctx.Err() == nil {
		if s.round(ctx) {
			return slices.Collect(maps.Values(s.handed)), Replaced{s.watch.program}
		}
		pause := again
		if len(s.handed) != 0 {
			pause = every
		}
		wait(ctx, pause)
	}
	s.end()
	return nil, nil
}

func (s *service) end() {
	for _, w := range s.works {
		w.stop()
	}
	for _, w := range s.works {
		<-w.done
	}
	s.collect()
	s.abandon(nil)
}

func (s *service) abandon(but []string) {
	for root, f := range s.handed {
		if slices.Contains(but, root) {
			continue
		}
		delete(s.handed, root)
		s.giveUp(root, f)
	}
}

func (s *service) giveUp(root string, f *Factory) {
	if err := errors.Join(f.GiveUp(), f.Close(), s.places.leaves(root, time.Now())); err != nil {
		s.say(root, fmt.Sprintf("%s: %v", root, err))
	}
}

func (s *service) mayGo(ctx context.Context) bool {
	return len(s.works) == 0 && (len(s.handed) == 0 || takesOver(ctx, s.watch.program))
}

func (s *service) round(ctx context.Context) (over bool) {
	s.collect()
	next, _, fault := s.watch.next(ctx)
	switch {
	case next != "":
		s.say("the program", "the service goes on as "+next+" when every factory is ready")
		if s.mayGo(ctx) {
			if roots, err := Factories(); err == nil {
				s.abandon(roots)
			}
			return true
		}
		if len(s.works) != 0 && (s.gone && s.ready() || !s.gone && s.kept()) {
			return false
		}
	case fault != nil:
		s.say("the program", "the service stays as it is: "+fault.Error())
	default:
		s.say("the program", "")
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
	s.gone = false
	s.serve(ctx, roots)
	s.abandon(nil)
	return false
}

func (s *service) collect() {
	for root, w := range s.works {
		if !w.over() {
			continue
		}
		s.mu.Lock()
		delete(s.works, root)
		s.mu.Unlock()
		replaced := errors.As(w.err, new(Replaced))
		if w.left != nil && !replaced {
			s.tell(root + ": what it handed over is not taken over, and is ended: " + veil(w.err.Error()))
			s.giveUp(root, w.left)
		}
		switch {
		case replaced:
			s.gone = true
			if w.left != nil {
				s.handed[root] = w.left
			}
		case errors.Is(w.err, errServing):
			s.say(root, waitsForHand(root))
		case w.err != nil:
			s.say(root, fmt.Sprintf("%s: %v", root, w.err))
			s.later[root] = time.Now().Add(refusedFor)
		}
	}
}

func ServedByHand(root string) bool {
	return (&Factory{Root: root}).holder() == ByHand
}

func waitsForHand(root string) string {
	return root + ": a serve started by hand works for this factory, and the service waits until it ends"
}

func (s *service) serve(ctx context.Context, roots []string) {
	listed, first := map[string]bool{}, map[string]string{}
	var begins []string
	ids := map[string]string{}
	for _, root := range roots {
		listed[root] = true
		w := s.works[root]
		id, err := identity(root)
		if err != nil && w != nil {
			id, err = w.id, nil
		}
		var why string
		switch {
		case !exists(filepath.Join(root, folder, configFile)):
			why = "there is no factory here now, and the service looks again"
		case err != nil:
			why = err.Error()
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
		case s.worksFor(id) != "":
			s.say(root, root+": the service still ends its work for this factory in "+s.worksFor(id)+", and works here when that has ended")
		default:
			begins = append(begins, root)
			ids[root] = id
		}
	}
	if err := s.places.joins(begins, time.Now()); err != nil {
		s.say("places", err.Error())
	}
	for _, root := range begins {
		s.begin(ctx, root, ids[root])
	}
	for root, w := range s.works {
		if !listed[root] {
			w.stop()
			s.say(root, root+": it was taken from the service")
		}
	}
}

func (s *service) worksFor(id string) string {
	for root, w := range s.works {
		if w.id == id {
			return root
		}
	}
	return ""
}

func (s *service) begin(ctx context.Context, root, id string) {
	ctx, stop := context.WithCancel(ctx)
	w := &work{id: id, stop: stop, done: make(chan struct{}), before: s.handed[root]}
	delete(s.handed, root)
	s.mu.Lock()
	s.works[root] = w
	s.mu.Unlock()
	go func() {
		defer close(w.done)
		defer stop()
		w.err = s.carry(ctx, root, w)
		if w.left == nil {
			if err := s.places.leaves(root, time.Now()); err != nil {
				s.say("places", err.Error())
			}
		}
	}()
}

func (s *service) carry(ctx context.Context, root string, w *work) error {
	f, err := ToServe(root, s.opener)
	if err != nil {
		w.left = w.before
		return err
	}
	defer func() {
		if w.left = w.before; w.before != nil && f.took {
			w.before.Close()
			w.left = nil
		}
		if f.share.over() {
			w.left = f
		} else {
			f.Close()
		}
	}()
	f.Version, f.Carry, f.lent = s.number, s.carries, s.lend(w)
	s.say(root, root+": the service works for this factory")
	looking, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { s.judge(looking, f) })
	defer beside.Wait()
	defer done()
	return f.serveAs(ctx, s.watch.program, s.version, func(what string) { s.tell(root + ": " + what) })
}

func (s *service) lend(w *work) *lent {
	return &lent{s.watch, &s.places, func(ready bool) bool {
		w.ready.Store(ready)
		return ready && s.ready()
	}, func(kept bool) bool {
		w.kept.Store(kept)
		return kept && s.kept()
	}}
}

func (s *service) ready() bool { return s.every(func(w *work) bool { return w.ready.Load() }) }

func (s *service) kept() bool { return s.every(func(w *work) bool { return w.kept.Load() }) }

func (s *service) every(is func(*work) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.works {
		if !is(w) && !w.over() {
			return false
		}
	}
	return true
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
