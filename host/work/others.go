package work

import (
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
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) dropRead(id string) {
	for _, made := range []string{"checkout", othersHere, factory.StartFolder} {
		os.RemoveAll(filepath.Join(f.SessionDir(id), made))
	}
}

const fetchWait = 15 * time.Second

const layoutWait = 9 * time.Second

const othersHere = "repositories"

type wanted struct {
	factory.Repository
	name string
	*factory.Fetch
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
	p, err := f.PlaceOf(a.Item)
	if err != nil {
		return nil, err
	}
	o := &sought{until: time.Now().Add(fetchWait)}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if r := c.Repositories[name]; name != p.Name || a.Kind == engine.KindCold {
			o.all = append(o.all, wanted{r, name, f.Gathering.Of(r)})
		}
	}
	return o, nil
}

func (f *Factory) AsksOthers(ctx context.Context, a engine.Action) context.Context {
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
		case <-w.Done:
		case <-late.C:
			return ctx.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

type Other struct{ Name, Folder, Commit, Fault string }

func (o *sought) laidOut(ctx context.Context, in string) ([]Other, error) {
	if err := os.MkdirAll(in, 0o700); err != nil {
		return nil, err
	}
	within, cancel := context.WithTimeout(ctx, layoutWait)
	defer cancel()
	found := make([]Other, len(o.all))
	var all sync.WaitGroup
	for i, w := range o.all {
		all.Go(func() { found[i] = w.laidOut(within, filepath.Join(in, w.name)) })
	}
	all.Wait()
	return found, ctx.Err()
}

func (w wanted) found() (string, error) {
	select {
	case <-w.Done:
		return w.Commit, w.Err
	default:
		return "", fmt.Errorf("there was no answer within %s", fetchWait)
	}
}

func (w wanted) laidOut(ctx context.Context, to string) Other {
	o := Other{Name: w.name}
	stale := ""
	var err error
	if o.Commit, err = w.found(); err != nil {
		o.Fault = "it could not be fetched: " + factory.Indented(err.Error())
		if o.Commit = w.LastHeld(ctx); o.Commit == "" {
			o.Fault = "this machine holds no commit of branch " + w.Branch + ": " + o.Fault
			return o
		}
		stale = ", the last one that this machine holds: " + o.Fault
	}
	if err := w.Tree().Export(ctx, o.Commit, to); err != nil {
		os.RemoveAll(to)
		o.Fault = o.Commit + " could not be laid out: " + factory.Indented(err.Error()) + stale
		return o
	}
	o.Folder = to
	return o
}

func (o Other) told() factory.Fact {
	said := o.Folder + " at " + o.Commit
	switch {
	case o.Folder == "":
		said = "no files, because " + o.Fault
	case o.Fault != "":
		said += ", the last one that this machine holds: " + o.Fault
	}
	return factory.Fact{Name: factory.RepositoryOf(o.Name), Value: said}
}

func (f *Factory) tellsOthers(ctx context.Context, a engine.Action, made *factory.AgentSession, facts []factory.Fact) ([]factory.Fact, error) {
	o, err := f.asks(ctx, a)
	if err == nil {
		err = o.waits(ctx)
	}
	if err != nil || len(o.all) == 0 {
		return facts, err
	}
	made.Repositories = filepath.Join(f.SessionDir(made.ID), othersHere)
	found, err := o.laidOut(ctx, made.Repositories)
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
		found[i].Fault = factory.Veil(found[i].Fault)
	}
	list, err := json.MarshalIndent(found, "", "  ")
	file = filepath.Join(scratch, othersHere+".json")
	return file, errors.Join(err, os.WriteFile(file, list, 0o400))
}
