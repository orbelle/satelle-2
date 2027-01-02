package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Again     = 5 * time.Second
	Batch     = 500
	BatchSize = 1 << 20
	Answering = 10 * time.Second
)

type Joined struct {
	Server   string
	Name     string
	Page     string
	SignedIn string `json:",omitempty"`
	Key      string `json:",omitempty"`
	Unsent   uint64
	Aside    int                `json:"-"`
	Fault    string             `json:",omitempty"`
	Hosts    []cloud.Host       `json:",omitempty"`
	Others   bool               `json:",omitempty"`
	Shorts   map[int64]string   `json:",omitempty"`
	CanRun   map[int64]CanRun   `json:",omitempty"`
	Stories  map[int64]Stories  `json:",omitempty"`
	Types    map[int64]string   `json:",omitempty"`
	Tags     map[int64][]string `json:",omitempty"`
	Offers   map[int64][]string `json:",omitempty"`
	Away     *time.Time         `json:",omitempty"`
	Until    *time.Time         `json:",omitempty"`
	Started  bool               `json:",omitempty"`
	Removed  bool               `json:",omitempty"`
	Sent     uint64             `json:"-"`

	HeavyGates map[int64]int `json:",omitempty"`
}

type Membership struct {
	Server  string
	Name    string
	Sent    uint64
	Term    uint64       `json:",omitempty"`
	Until   time.Time    `json:",omitzero"`
	Hosts   []cloud.Host `json:",omitempty"`
	Others  bool         `json:",omitempty"`
	Away    time.Time    `json:",omitzero"`
	Unled   time.Time    `json:",omitzero"`
	Removed bool         `json:",omitempty"`
}

func (j *Membership) HasOthers() bool {
	return j.Others || slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return !h.This })
}

func (j *Membership) leads() bool { return ThisOf(j.Hosts).Leads() }

func (f *Factory) Alone(j *Membership) bool { return !j.HasOthers() && !f.Role.Started && j.leads() }

func (j *Membership) Led() bool {
	return slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return h.This && h.Prime })
}

type NoAnswer struct{ Cause error }

func (n NoAnswer) Error() string { return n.Cause.Error() }

func (n NoAnswer) Unwrap() error { return n.Cause }

func Answered(ctx context.Context, err error) error {
	if status := client.Status(err); err == nil || status != 0 && status < http.StatusInternalServerError || errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	return NoAnswer{err}
}

func Unanswered(err error) bool { return errors.As(err, new(NoAnswer)) }

func (f *Factory) Membership() (*Membership, error) {
	path := f.Runtime("joined.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j := &Membership{}
	if err := json.Unmarshal(data, j); err != nil {
		return nil, fmt.Errorf("%s cannot be read: remove it, and run satelle join: %w", path, err)
	}
	return j, nil
}

func (f *Factory) SetJoined(change func(now *Membership) *Membership) error {
	lock, err := os.OpenFile(f.Runtime("joined.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	j, err := f.Membership()
	if err != nil {
		return err
	}
	if j = change(j); j == nil {
		return nil
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := WriteFile(f.Runtime("joined.part"), string(data)); err != nil {
		return err
	}
	if err := os.Rename(f.Runtime("joined.part"), f.Runtime("joined.json")); err != nil {
		return err
	}
	ring(bellOf(f.Runtime("joined.json")))
	return nil
}

func (f *Factory) Amend(j *Membership, change func(now *Membership)) error {
	return f.SetJoined(func(now *Membership) *Membership {
		if now == nil || now.Server != j.Server || now.Name != j.Name {
			return nil
		}
		change(now)
		return now
	})
}

func (f *Factory) Sent(j *Membership, sequence uint64) error {
	return f.Amend(j, func(now *Membership) { now.Sent = sequence })
}

func (s *Store) Last() (last uint64, err error) {
	err = s.DB.QueryRow("SELECT coalesce(max(sequence), 0) FROM events").Scan(&last)
	return last, err
}

func (f *Factory) Tells(tell func(string)) { f.notices = Once(tell) }

func (f *Factory) SignedIn(ctx context.Context, server string) (client.SignIn, error) {
	var unmoved error
	if !f.Serving() {
		if _, asked := f.moved.LoadOrStore(server, true); !asked {
			_, unmoved = client.Moved(ctx, server)
		}
	}
	s, err := client.SignedIn(server)
	if err == nil && unmoved != nil && f.notices != nil {
		f.notices(NotKept(server, unmoved))
	}
	return s, err
}

func NotKept(server string, err error) string {
	return "the address that " + server + " gives is not kept: " + err.Error()
}

func (f *Factory) Join(ctx context.Context, server, does string) (*Joined, error) {
	s, err := client.Which(server)
	if err != nil {
		return nil, err
	}
	if s, err = f.SignedIn(ctx, s.Server); err != nil {
		return nil, err
	}
	name, err := f.name(ctx)
	if err != nil {
		return nil, err
	}
	head, err := s.Head(ctx, name)
	if err != nil && client.Status(err) != http.StatusNotFound {
		return nil, err
	}
	mine, err := f.Store.Read(0)
	if err != nil {
		return nil, err
	}
	var more []ledger.Event
	sent, aside := max(head.Sequence, 1), 0
	if head.Sequence != 0 {
		if more, err = f.continued(ctx, s, name, mine, head); err != nil {
			sent, aside = f.parted(ctx, s, name, uint64(len(mine)), head)
		}
		if err != nil && aside == 0 {
			return nil, fmt.Errorf("another factory has joined as %s, and its ledger is not this one, so nothing here is changed: %w", name, err)
		}
	}
	all := slices.Concat(mine, more)
	if len(all) == 0 {
		return nil, ErrNothingApplied
	}
	if _, _, err := engine.Fold(all); err != nil {
		return nil, err
	}
	if unsent := len(all) - int(head.Sequence); unsent > 0 && aside == 0 && does != "" && does != staff.Lead {
		hosts, err := s.Hosts(ctx, name)
		if err != nil && client.Status(err) != http.StatusNotFound {
			return nil, err
		}
		if !ThisOf(hosts).Prime {
			return nil, fmt.Errorf("this machine holds %d events that the server has not got, and only the prime sends them: join as %s and run satelle serve first", unsent, staff.Lead)
		}
	}
	if _, err := s.Join(ctx, name, all[0], does); err != nil {
		return nil, err
	}
	if err := errors.Join(f.Store.Append(more), f.Book.Follow()); err != nil {
		return nil, err
	}
	hosts, err := s.Hosts(ctx, name)
	if err != nil && client.Status(err) != http.StatusNotFound {
		return nil, err
	}
	if does != "" && does != staff.Lead && ThisOf(hosts).Does == "" {
		return nil, errors.New("the server does not know what a machine does; it needs a newer release")
	}
	if err := f.SetJoined(func(was *Membership) *Membership {
		if was != nil && was.Server == s.Server && was.Name == name {
			was.Sent, was.Hosts, was.Removed = sent, hosts, false
			return was
		}
		return &Membership{Server: s.Server, Name: name, Sent: sent, Hosts: hosts}
	}); err != nil {
		return nil, err
	}
	source, _ := f.Source()
	f.HoldCommit(ctx, source)
	j, err := f.Joined()
	if j != nil && aside != 0 {
		j.Unsent, j.Aside = 0, aside
	}
	return j, err
}

func (f *Factory) parted(ctx context.Context, s client.SignIn, name string, last uint64, head cloud.Head) (common uint64, aside int) {
	j, err := f.Membership()
	if j == nil || err != nil || j.Server != s.Server || j.Name != name {
		return 0, 0
	}
	mine, theirs, same, err := f.Branched(ctx, s, j, last, head)
	if err != nil || same == len(mine) || same == len(theirs) {
		return 0, 0
	}
	return mine[same-1].Sequence, len(mine) - same
}

func (f *Factory) name(ctx context.Context) (string, error) {
	source, err := f.Source()
	if err != nil {
		if source = f.Tree().Commit(ctx, "HEAD"); source == "" {
			return "", err
		}
	}
	lacks := f.HoldCommit(ctx, source)
	c, err := f.ConfigAt(ctx, source)
	if err != nil && lacks != nil {
		return "", lacks
	}
	return c.Name, err
}

func (f *Factory) continued(ctx context.Context, s client.SignIn, name string, mine []ledger.Event, head cloud.Head) ([]ledger.Event, error) {
	if uint64(len(mine)) >= head.Sequence {
		_, err := f.Store.After(head)
		return nil, err
	}
	last, hash := ledger.Head(mine)
	return Fetched(ctx, s, name, last, hash)
}

func Fetched(ctx context.Context, s client.SignIn, name string, last uint64, hash string) (events []ledger.Event, err error) {
	for {
		more, err := s.Events(ctx, name, last)
		if err != nil || len(more) == 0 {
			return events, err
		}
		if err := ledger.Continue(last, hash, more); err != nil {
			return nil, err
		}
		events = append(events, more...)
		last, hash = ledger.Head(more)
	}
}

func (s *Store) After(head cloud.Head) ([]ledger.Event, error) {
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
	at, err := f.Membership()
	if at == nil || err != nil {
		return nil, err
	}
	last, err := f.Store.Last()
	if err != nil {
		return nil, err
	}
	j := &Joined{Server: at.Server, Name: at.Name, Page: at.Server + cloud.PageOf(at.Name), Unsent: last - min(at.Sent, last), Hosts: at.Hosts, Others: at.Others, Started: f.Role.Started, Removed: at.Removed, Sent: at.Sent}
	if !at.Away.IsZero() {
		j.Away = &at.Away
	}
	if !at.Until.IsZero() {
		j.Until = &at.Until
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		j.Fault = err.Error()
	}
	j.SignedIn, j.Key = s.Principal, s.Key
	return j, nil
}

func (f *Factory) Deliver(ctx context.Context, tell func(string)) {
	for {
		wait := Every
		if err := f.Send(ctx); err != nil {
			wait = Again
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

func (f *Factory) Send(ctx context.Context) error {
	term, may := f.Role.May()
	if !may {
		return nil
	}
	return f.SendAs(ctx, term)
}

func (f *Factory) SendAs(ctx context.Context, term uint64) error {
	f.Syncing.Lock()
	defer f.Syncing.Unlock()
	j, err := f.Membership()
	if j == nil || err != nil {
		return err
	}
	if last, err := f.Store.Last(); err != nil || last <= j.Sent {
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
	events, err := f.Store.After(head)
	if err != nil {
		return err
	}
	for ; ; events = events[head.Sequence+1-events[0].Sequence:] {
		if err := f.Sent(j, head.Sequence); err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		if head, err = s.Send(ctx, j.Name, term, Next(events)); err != nil {
			return err
		}
		if head.Sequence < events[0].Sequence || head.Sequence > events[len(events)-1].Sequence {
			return errors.New("the hub says that it holds other events than it was sent")
		}
	}
}

func Next(events []ledger.Event) []ledger.Event {
	size, whole, full := 0, 0, false
	for i, e := range events {
		if !ofResult(e) {
			if whole = i; full {
				return events[:i]
			}
		}
		text, _ := json.Marshal(e)
		if size += len(text); i >= Batch || i != 0 && size > BatchSize {
			if whole != 0 {
				return events[:whole]
			}
			full = true
		}
	}
	return events
}

func ofResult(e ledger.Event) bool {
	var c struct{ From, Cause string }
	return (e.Operation == engine.OpCreated || e.Operation == engine.OpMoved) && json.Unmarshal([]byte(e.Evidence), &c) == nil &&
		(e.Operation == engine.OpCreated && c.From != "" || c.Cause == engine.CauseMessage)
}

func MachineMayAct(root, act string) error {
	inside, item, _, err := (&Factory{Root: root}).Inside()
	if err != nil {
		return err
	}
	return MayAct(Caller{Inside: inside, Item: item}, act)
}

func (f *Factory) ActsHere(ctx context.Context, by Caller, act string) error {
	if err := f.MayChange(ctx, act); err != nil || !by.OnlyPrime {
		return f.marks(by, err)
	}
	j, err := f.Membership()
	if err != nil {
		return err
	}
	if j == nil || !IsBefore(j.Until) {
		return fmt.Errorf("%s is refused here: this machine is signed in for work only, and acts as the orchestrator only while it is prime and its serve runs", act)
	}
	return nil
}

func (d *Examination) Joined(ctx context.Context) {
	j, err := d.F.Membership()
	if err != nil {
		d.Found("joined", err, "satelle join")
	}
	if j == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, Answering)
	defer cancel()
	login := "satelle login " + j.Server
	answers := d.service(ctx, cloud.ServerName, j.Server, login)
	d.F.Tells(func(fault string) {
		d.Found("address", errors.New(fault), "mend the address of the hub in the settings of the server, as docs/HOSTING.md says")
	})
	s, err := d.F.SignedIn(ctx, j.Server)
	if err != nil {
		d.Found("sign-in", err, login)
		return
	}
	if s.Hub != s.Server {
		answers = d.service(ctx, cloud.HubName, s.Hub, login)
	}
	if !answers {
		return
	}
	_, err = s.Head(ctx, j.Name)
	fix := login
	if client.Status(err) == http.StatusNotFound {
		fix = "satelle join " + j.Server
	}
	d.Found("sign-in", err, fix)
}

func (d *Examination) service(ctx context.Context, name, address, login string) bool {
	err := client.Answers(ctx, name, address)
	fix := "on its machine, " + name + " serve; and if its address has changed, " + login
	if errors.Is(err, client.ErrDatabase) {
		fix = "on its machine, start its database; and if that runs, satelle-server serve, which sets it up"
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", address, err)
	}
	return d.Found(name, err, fix)
}
