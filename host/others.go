package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const startFolder = "start"

const (
	gathers    = time.Second
	fetchWait  = 15 * time.Second
	layoutWait = 9 * time.Second
	othersHere = "repositories"
)

type fetch struct {
	done   chan struct{}
	commit string
	err    error
}

type gathering struct {
	mu   sync.Mutex
	open map[[2]string]*fetch
	ctx  context.Context
	stop context.CancelFunc
	all  sync.WaitGroup
}

func (s *gathering) of(r Repository) *fetch {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := [2]string{r.Path, r.Branch}
	if o := s.open[key]; o != nil {
		return o
	}
	if s.open == nil {
		s.open = map[[2]string]*fetch{}
		s.ctx, s.stop = context.WithCancel(context.Background())
	}
	o := &fetch{done: make(chan struct{})}
	s.open[key] = o
	s.all.Go(func() {
		defer close(o.done)
		remote, _ := r.remote(s.ctx)
		if remote != "" {
			wait(s.ctx, gathers)
		}
		s.mu.Lock()
		delete(s.open, key)
		s.mu.Unlock()
		o.commit, o.err = r.newestCommit(s.ctx, remote, "refs/satelle/read/"+newUUID())
	})
	return o
}

func (s *gathering) end() {
	s.mu.Lock()
	if s.stop != nil {
		s.stop()
	}
	s.mu.Unlock()
	s.all.Wait()
}

type wanted struct {
	Repository
	name string
	*fetch
}

type sought struct {
	until time.Time
	all   []wanted
}

type askedOthers struct{}

func (f *Factory) asks(ctx context.Context, a engine.Action) (*sought, error) {
	if o, _ := ctx.Value(askedOthers{}).(*sought); o != nil {
		return o, nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return nil, err
	}
	p, err := f.placeOf(a.Item)
	if err != nil {
		return nil, err
	}
	o := &sought{until: time.Now().Add(fetchWait)}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if r := c.Repositories[name]; name != p.name || a.Kind == engine.KindCold {
			o.all = append(o.all, wanted{r, name, f.gathering.of(r)})
		}
	}
	return o, nil
}

func (f *Factory) asksOthers(ctx context.Context, a engine.Action) context.Context {
	o, err := f.asks(ctx, a)
	if err != nil {
		return ctx
	}
	return context.WithValue(ctx, askedOthers{}, o)
}

func (o *sought) waits(ctx context.Context) error {
	late := time.NewTimer(time.Until(o.until))
	defer late.Stop()
	for _, w := range o.all {
		select {
		case <-w.done:
		case <-late.C:
			return ctx.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

type other struct{ Name, Folder, Commit, Fault string }

func (o *sought) laidOut(ctx context.Context, in string) ([]other, error) {
	if err := os.MkdirAll(in, 0o700); err != nil {
		return nil, err
	}
	within, cancel := context.WithTimeout(ctx, layoutWait)
	defer cancel()
	found := make([]other, len(o.all))
	var all sync.WaitGroup
	for i, w := range o.all {
		all.Go(func() { found[i] = w.laidOut(within, filepath.Join(in, w.name)) })
	}
	all.Wait()
	return found, ctx.Err()
}

func (w wanted) found() (string, error) {
	select {
	case <-w.done:
		return w.commit, w.err
	default:
		return "", fmt.Errorf("there was no answer within %s", fetchWait)
	}
}

func (w wanted) laidOut(ctx context.Context, to string) other {
	o := other{Name: w.name}
	stale := ""
	var err error
	if o.Commit, err = w.found(); err != nil {
		o.Fault = "it could not be fetched: " + indented(err.Error())
		if o.Commit = w.lastHeld(ctx); o.Commit == "" {
			o.Fault = "this machine holds no commit of branch " + w.Branch + ": " + o.Fault
			return o
		}
		stale = ", the last one that this machine holds: " + o.Fault
	}
	if err := w.tree().export(ctx, o.Commit, to); err != nil {
		os.RemoveAll(to)
		o.Fault = o.Commit + " could not be laid out: " + indented(err.Error()) + stale
		return o
	}
	o.Folder = to
	return o
}

func (o other) told() fact {
	said := o.Folder + " at " + o.Commit
	switch {
	case o.Folder == "":
		said = "no files, because " + o.Fault
	case o.Fault != "":
		said += ", the last one that this machine holds: " + o.Fault
	}
	return fact{repositoryOf(o.Name), said}
}

func (f *Factory) tellsOthers(ctx context.Context, a engine.Action, made *session, facts []fact) ([]fact, error) {
	o, err := f.asks(ctx, a)
	if err == nil {
		err = o.waits(ctx)
	}
	if err != nil || len(o.all) == 0 {
		return facts, err
	}
	made.repositories = filepath.Join(f.sessionDir(made.id), othersHere)
	found, err := o.laidOut(ctx, made.repositories)
	for _, one := range found {
		facts = append(facts, one.told())
	}
	return facts, err
}

func (o *sought) listed(ctx context.Context, scratch string) (file string, err error) {
	if len(o.all) == 0 {
		return "", nil
	}
	found, err := o.laidOut(ctx, filepath.Join(scratch, othersHere))
	if err != nil {
		return "", err
	}
	for i := range found {
		found[i].Fault = veil(found[i].Fault)
	}
	list, err := json.MarshalIndent(found, "", "  ")
	file = filepath.Join(scratch, othersHere+".json")
	return file, errors.Join(err, os.WriteFile(file, list, 0o400))
}

func (r Repository) lastHeld(ctx context.Context) string {
	held := ""
	if remote, alone := r.remote(ctx); alone == nil && changedAt(ctx, r.Path) == nil {
		held = r.tree().commit(ctx, "refs/remotes/"+remote+"/"+r.Branch)
	}
	return cmp.Or(held, r.tree().commit(ctx, "refs/heads/"+r.Branch))
}

func (f *Factory) dropRead(id string) {
	for _, made := range []string{"checkout", othersHere, startFolder} {
		os.RemoveAll(filepath.Join(f.sessionDir(id), made))
	}
}
