package lead

import (
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"

	"context"
	"encoding/json"
	"os"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) HearSession(at time.Time) error {
	lock, err := os.OpenFile(f.Runtime("session-heard.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	last, err := f.SessionHeard()
	if err != nil || !at.After(last) {
		return err
	}
	data, err := json.Marshal(at.UTC())
	if err != nil {
		return err
	}
	return factory.WriteSynced(f.Runtime(factory.SessionFile), data)
}

func (f *Factory) LastSession(hosts []cloud.Host) (time.Time, error) {
	last, err := f.SessionHeard()
	for _, h := range hosts {
		if o, _ := factory.Offered(h); o.Session != nil && o.Session.After(last) {
			last = *o.Session
		}
	}
	return last, err
}

func (f *Factory) BeginOn(what string, by engine.Actor) error {
	p, err := f.Presence()
	if err != nil {
		return err
	}
	return f.Book.BeginOn(what, by, p.Lacks...)
}

func (f *Factory) Leave(what string, by engine.Actor) error { return f.Book.Leave(what, by) }

func (f *Factory) Offers(by engine.Actor) ([]engine.Offered, error) {
	p, err := f.Presence()
	if err != nil {
		return nil, err
	}
	return f.Book.Offers(by, p)
}

func (f *Factory) hearOthers(hosts []cloud.Host) error {
	last, err := f.LastSession(hosts)
	if err != nil || last.IsZero() {
		return err
	}
	return f.HearSession(last)
}

func keepsSessions(ctx context.Context, root string) bool {
	f, _, applied, err := factory.WithoutState(root)
	if err != nil {
		return false
	}
	defer f.Close()
	if c, err := f.FilesOf(ctx, applied.Sets[applied.Current].Source); err != nil || c.Session.GoneAfter == nil {
		return false
	}
	inside, _, _, err := f.Inside()
	return err == nil && inside == ""
}

func HearSession(ctx context.Context, dir string, serves bool) (done func(), err error) {
	nothing := func() {}
	if factory.AgentAround() == "" {
		return nothing, nil
	}
	root, err := factory.Find(dir)
	if err != nil {
		return nothing, nil
	}
	f := &Factory{Factory: &share.Factory{Factory: &work.Factory{Factory: &factory.Factory{Root: root}}}}
	if now, err := f.Served(); serves && err == nil && now.Process == os.Getpid() {
		return nothing, nil
	}
	if !factory.Exists(f.Runtime("ledger.db")) || !keepsSessions(ctx, root) {
		return nothing, nil
	}
	if err := f.HearSession(time.Now()); err != nil || serves {
		return nothing, err
	}
	over, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-over:
				f.HearSession(time.Now())
				return
			case <-time.After(factory.Again):
				f.HearSession(time.Now())
			}
		}
	}()
	return func() { close(over); <-ended }, nil
}
