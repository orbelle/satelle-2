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

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/work"
)

const refusedFor = time.Minute

type Service struct {
	tell    func(string)
	Mu      sync.Mutex
	said    map[string]string
	Works   map[string]*Working
	Handed  map[string]*Factory
	gone    bool
	later   map[string]time.Time
	Path    factory.Programs
	Watch   *factory.ProgramWatch
	number  string
	version string
	carries Carries
	places  factory.Places
	opener  *factory.Opener
}

type Working struct {
	id     string
	Ready  atomic.Bool
	Stop   context.CancelFunc
	Done   chan struct{}
	before *Factory
	left   *Factory
	Err    error
}

func (w *Working) Over() bool {
	select {
	case <-w.Done:
		return true
	default:
		return false
	}
}

func (s *Service) say(about, what string) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.said[about] != what {
		s.said[about] = what
		if what != "" {
			s.tell(what)
		}
	}
}

func NewService(number, version string, by *factory.Opener, tell func(string)) (*Service, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	w, err := Watching(program)
	s := &Service{tell: tell, said: map[string]string{}, Works: map[string]*Working{}, Handed: map[string]*Factory{}, later: map[string]time.Time{},
		Path: factory.Programs{First: os.Getenv("PATH")}, Watch: w, number: number, version: version, opener: by}
	s.places.Tell = func(what string) { s.say("the places of the machine", what) }
	return s, err
}

type Carries func(context.Context, *Factory, work.Carried) (cloud.Answer, error)

func (f *Factory) CarriesBy(carries Carries) {
	f.Carry = func(ctx context.Context, c work.Carried) (cloud.Answer, error) { return carries(ctx, f, c) }
}

func Work(ctx context.Context, number, version string, by *factory.Opener, carries Carries, tell func(string)) (handed []*Factory, err error) {
	s, err := NewService(number, version, by, tell)
	if err != nil {
		return nil, err
	}
	s.carries = carries
	for ctx.Err() == nil {
		if s.Round(ctx) {
			return slices.Collect(maps.Values(s.Handed)), lead.Replaced{Program: s.Watch.Program}
		}
		pause := factory.Again
		if len(s.Handed) != 0 {
			pause = factory.Every
		}
		factory.Wait(ctx, pause)
	}
	s.End()
	return nil, nil
}

func (s *Service) End() {
	for _, w := range s.Works {
		w.Stop()
	}
	for _, w := range s.Works {
		<-w.Done
	}
	s.Collect()
	s.abandon(nil)
}

func (s *Service) abandon(but []string) {
	for root, f := range s.Handed {
		if slices.Contains(but, root) {
			continue
		}
		delete(s.Handed, root)
		s.giveUp(root, f)
	}
}

func (s *Service) giveUp(root string, f *Factory) {
	if err := errors.Join(f.GiveUp(), f.Close(), s.places.Leaves(root, time.Now())); err != nil {
		s.say(root, fmt.Sprintf("%s: %v", root, err))
	}
}

func (s *Service) mayGo(ctx context.Context) bool {
	return len(s.Works) == 0 && (len(s.Handed) == 0 || lead.TakesOver(ctx, s.Watch.Program))
}

func (s *Service) Round(ctx context.Context) (over bool) {
	s.Collect()
	next, _, fault := s.Watch.Next(ctx)
	switch {
	case next != "":
		s.say("the program", "the service goes on as "+next+" when every factory is ready")
		if s.mayGo(ctx) {
			if roots, err := factory.Factories(); err == nil {
				s.abandon(roots)
			}
			return true
		}
		if len(s.Works) != 0 && (!s.gone || s.ready()) {
			return false
		}
	case fault != nil:
		s.say("the program", "the service stays as it is: "+fault.Error())
	default:
		s.say("the program", "")
	}
	if s.Path.Stale() {
		if err := s.Path.Learn(ctx); err != nil && ctx.Err() == nil {
			what := err.Error() + ", and the last PATH that it said stays"
			if s.Path.Until.IsZero() {
				what = err.Error() + ", and no factory is worked for until it does"
			}
			s.say("PATH", what)
		} else {
			s.say("PATH", "")
		}
	}
	if s.Path.Until.IsZero() || ctx.Err() != nil {
		return false
	}
	roots, err := factory.Factories()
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
	s.Serve(ctx, roots)
	s.abandon(nil)
	return false
}

func (s *Service) Collect() {
	for root, w := range s.Works {
		if !w.Over() {
			continue
		}
		s.Mu.Lock()
		delete(s.Works, root)
		s.Mu.Unlock()
		replaced := errors.As(w.Err, new(lead.Replaced))
		if w.left != nil && !replaced {
			s.tell(root + ": what it handed over is not taken over, and is ended: " + factory.Veil(w.Err.Error()))
			s.giveUp(root, w.left)
		}
		switch {
		case replaced:
			s.gone = true
			if w.left != nil {
				s.Handed[root] = w.left
			}
		case errors.Is(w.Err, lead.ErrServing):
			s.say(root, waitsForHand(root))
		case w.Err != nil:
			s.say(root, fmt.Sprintf("%s: %v", root, w.Err))
			s.later[root] = time.Now().Add(refusedFor)
		}
	}
}

func ServedByHand(root string) bool {
	return (&factory.Factory{Root: root}).Holder() == factory.ByHand
}

func waitsForHand(root string) string {
	return root + ": a serve started by hand works for this factory, and the service waits until it ends"
}

func (s *Service) Serve(ctx context.Context, roots []string) {
	listed, first := map[string]bool{}, map[string]string{}
	var begins []string
	ids := map[string]string{}
	for _, root := range roots {
		listed[root] = true
		w := s.Works[root]
		id, err := factory.Identity(root)
		if err != nil && w != nil {
			id, err = w.id, nil
		}
		var why string
		switch {
		case !factory.Exists(filepath.Join(root, factory.Folder, factory.ConfigFile)):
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
				w.Stop()
			}
		case w != nil || time.Now().Before(s.later[root]):
		case (&factory.Factory{Root: root}).Serving():
			s.say(root, waitsForHand(root))
		case s.worksFor(id) != "":
			s.say(root, root+": the service still ends its work for this factory in "+s.worksFor(id)+", and works here when that has ended")
		default:
			begins = append(begins, root)
			ids[root] = id
		}
	}
	if err := s.places.Joins(begins, time.Now()); err != nil {
		s.say("places", err.Error())
	}
	for _, root := range begins {
		s.begin(ctx, root, ids[root])
	}
	for root, w := range s.Works {
		if !listed[root] {
			w.Stop()
			s.say(root, root+": it was taken from the service")
		}
	}
}

func (s *Service) worksFor(id string) string {
	for root, w := range s.Works {
		if w.id == id {
			return root
		}
	}
	return ""
}

func (s *Service) begin(ctx context.Context, root, id string) {
	ctx, stop := context.WithCancel(ctx)
	w := &Working{id: id, Stop: stop, Done: make(chan struct{}), before: s.Handed[root]}
	delete(s.Handed, root)
	s.Mu.Lock()
	s.Works[root] = w
	s.Mu.Unlock()
	go func() {
		defer close(w.Done)
		defer stop()
		w.Err = s.carry(ctx, root, w)
		if w.left == nil {
			if err := s.places.Leaves(root, time.Now()); err != nil {
				s.say("places", err.Error())
			}
		}
	}()
}

func (s *Service) carry(ctx context.Context, root string, w *Working) error {
	f, err := ToServe(root, s.opener)
	if err != nil {
		w.left = w.before
		return err
	}
	defer func() {
		if w.left = w.before; w.before != nil && f.Took {
			w.before.Close()
			w.left = nil
		}
		if f.Share.Over() {
			w.left = f
		} else {
			f.Close()
		}
	}()
	f.Version, f.Lent = s.number, s.Lend(w)
	f.CarriesBy(s.carries)
	s.say(root, root+": the service works for this factory")
	looking, done := context.WithCancel(ctx)
	var beside sync.WaitGroup
	beside.Go(func() { s.judge(looking, f) })
	defer beside.Wait()
	defer done()
	return f.ServeAs(ctx, s.Watch.Program, s.version, func(what string) { s.tell(root + ": " + what) })
}

func (s *Service) Lend(w *Working) *factory.Lent {
	return &factory.Lent{Watch: s.Watch, Places: &s.places, Ready: func(ready bool) bool {
		w.Ready.Store(ready)
		return ready && s.ready()
	}}
}

func (s *Service) ready() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, w := range s.Works {
		if !w.Ready.Load() && !w.Over() {
			return false
		}
	}
	return true
}

func (s *Service) judge(ctx context.Context, f *Factory) {
	about := f.Root + " " + factory.Folder
	good, at, next := "", "", time.Time{}
	for ; ctx.Err() == nil; factory.Wait(ctx, factory.Again) {
		source, err := f.Source()
		if err == nil && (source == good || source == at && time.Now().Before(next)) {
			continue
		}
		if err == nil {
			_, _, err = f.Load(ctx, source)
		}
		at, next = source, time.Now().Add(refusedFor)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			s.say(about, fmt.Sprintf("%s: its applied %s is refused, and its work waits: %v", f.Root, factory.Folder, err))
			continue
		}
		good = source
		s.say(about, "")
	}
}
