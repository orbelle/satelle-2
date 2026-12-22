package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	again     = 5 * time.Second
	batch     = 500
	batchSize = 1 << 20
	answering = 10 * time.Second
)

type Joined struct {
	Server   string
	Name     string
	SignedIn string `json:",omitempty"`
	Key      string `json:",omitempty"`
	Unsent   uint64
	Fault    string `json:",omitempty"`
}

type joined struct {
	Server string
	Name   string
	Sent   uint64
}

func (f *Factory) joined() (*joined, error) {
	path := f.runtime("joined.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j := &joined{}
	if err := json.Unmarshal(data, j); err != nil {
		return nil, fmt.Errorf("%s cannot be read: remove it, and run satelle join: %w", path, err)
	}
	return j, nil
}

func (f *Factory) setJoined(j joined, may func(now *joined) bool) error {
	lock, err := os.OpenFile(f.runtime("joined.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if may != nil {
		if now, err := f.joined(); err != nil || !may(now) {
			return err
		}
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := writeFile(f.runtime("joined.part"), string(data)); err != nil {
		return err
	}
	return os.Rename(f.runtime("joined.part"), f.runtime("joined.json"))
}

func (f *Factory) sent(j *joined, head cloud.Head) error {
	j.Sent = head.Sequence
	return f.setJoined(*j, func(now *joined) bool { return now != nil && now.Server == j.Server && now.Name == j.Name })
}

func (s *Store) last() (last uint64, err error) {
	err = s.db.QueryRow("SELECT coalesce(max(sequence), 0) FROM events").Scan(&last)
	return last, err
}

func (f *Factory) Join(ctx context.Context, server string) (*Joined, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return nil, err
	}
	s, err := client.Which(server)
	if err != nil {
		return nil, err
	}
	events, err := f.store.Read(0)
	if err != nil {
		return nil, err
	}
	head, err := s.Join(ctx, c.Name, events[0])
	if err != nil {
		return nil, err
	}
	if _, err := f.store.after(head); err != nil {
		return nil, err
	}
	if err := f.setJoined(joined{s.Server, c.Name, head.Sequence}, nil); err != nil {
		return nil, err
	}
	return f.Joined()
}

func (s *Store) after(head cloud.Head) ([]ledger.Event, error) {
	if head.Sequence == 0 {
		return s.Read(0)
	}
	events, err := s.Read(head.Sequence - 1)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 || events[0].Hash != head.Hash {
		return nil, fmt.Errorf("the server holds %d events under this name, and they are not the first of this ledger", head.Sequence)
	}
	return events[1:], nil
}

func (f *Factory) Joined() (*Joined, error) {
	at, err := f.joined()
	if at == nil || err != nil {
		return nil, err
	}
	last, err := f.store.last()
	if err != nil {
		return nil, err
	}
	j := &Joined{Server: at.Server, Name: at.Name, Unsent: last - min(at.Sent, last)}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		j.Fault = err.Error()
	}
	j.SignedIn, j.Key = s.Principal, s.Key
	return j, nil
}

func (f *Factory) deliver(ctx context.Context, tell func(string)) {
	for {
		wait := every
		if err := f.send(ctx); err != nil {
			wait = again
			if ctx.Err() == nil {
				tell("the ledger waits to be sent: " + err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (f *Factory) send(ctx context.Context) error {
	j, err := f.joined()
	if j == nil || err != nil {
		return err
	}
	if last, err := f.store.last(); err != nil || last <= j.Sent {
		return err
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	head, err := s.Head(ctx, j.Name)
	if err != nil {
		return err
	}
	events, err := f.store.after(head)
	if err != nil {
		return err
	}
	for ; ; events = events[head.Sequence+1-events[0].Sequence:] {
		if err := f.sent(j, head); err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		if head, err = s.Send(ctx, j.Name, next(events)); err != nil {
			return err
		}
		if head.Sequence < events[0].Sequence || head.Sequence > events[len(events)-1].Sequence {
			return errors.New("the hub says that it holds other events than it was sent")
		}
	}
}

func next(events []ledger.Event) []ledger.Event {
	size := 0
	for i, e := range events {
		text, _ := json.Marshal(e)
		if size += len(text); i == batch || i != 0 && size > batchSize {
			return events[:i]
		}
	}
	return events
}

func MachineMayAct(root, act string) error {
	inside, err := (&Factory{Root: root}).inside()
	if err != nil {
		return err
	}
	return MayAct(Caller{engine.Actor{}, inside}, act)
}

func (d *doctor) joined(ctx context.Context) {
	j, err := d.f.joined()
	if err != nil {
		d.found("joined", err, "satelle join")
	}
	if j == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	login := "satelle login " + j.Server
	d.service(ctx, cloud.ServerName, j.Server, login)
	s, err := client.SignedIn(j.Server)
	if err != nil {
		d.found("sign-in", err, login)
		return
	}
	if !d.service(ctx, cloud.HubName, s.Hub, login) {
		return
	}
	_, err = s.Head(ctx, j.Name)
	fix := login
	if client.Status(err) == http.StatusNotFound {
		fix = "satelle join " + j.Server
	}
	d.found("sign-in", err, fix)
}

func (d *doctor) service(ctx context.Context, name, address, login string) bool {
	err := client.Answers(ctx, name, address)
	fix := "on its machine, " + name + " serve; and if its address has changed, " + login
	if errors.Is(err, client.ErrDatabase) {
		fix = "on its machine, start its database; and if that runs, satelle-server serve, which sets it up"
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", address, err)
	}
	return d.found(name, err, fix)
}
