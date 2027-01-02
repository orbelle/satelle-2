package host

import (
	"cmp"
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
	again     = 5 * time.Second
	batch     = 500
	batchSize = 1 << 20
	answering = 10 * time.Second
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
	sent     uint64

	HeavyGates map[int64]int `json:",omitempty"`
}

type joined struct {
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

func (j *joined) others() bool {
	return j.Others || slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return !h.This })
}

func (j *joined) leads() bool { return thisOf(j.Hosts).Leads() }

func (f *Factory) alone(j *joined) bool { return !j.others() && !f.role.started && j.leads() }

func (j *joined) led() bool {
	return slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return h.This && h.Prime })
}

type noAnswer struct{ error }

func (n noAnswer) Unwrap() error { return n.error }

func answered(ctx context.Context, err error) error {
	if status := client.Status(err); err == nil || status != 0 && status < http.StatusInternalServerError || errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	return noAnswer{err}
}

func unanswered(err error) bool { return errors.As(err, new(noAnswer)) }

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

func (f *Factory) setJoined(change func(now *joined) *joined) error {
	lock, err := os.OpenFile(f.runtime("joined.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	j, err := f.joined()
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
	if err := writeFile(f.runtime("joined.part"), string(data)); err != nil {
		return err
	}
	if err := os.Rename(f.runtime("joined.part"), f.runtime("joined.json")); err != nil {
		return err
	}
	ring(bellOf(f.runtime("joined.json")))
	return nil
}

func (f *Factory) amend(j *joined, change func(now *joined)) error {
	return f.setJoined(func(now *joined) *joined {
		if now == nil || now.Server != j.Server || now.Name != j.Name {
			return nil
		}
		change(now)
		return now
	})
}

func (f *Factory) sent(j *joined, sequence uint64) error {
	return f.amend(j, func(now *joined) { now.Sent = sequence })
}

func (s *Store) last() (last uint64, err error) {
	err = s.db.QueryRow("SELECT coalesce(max(sequence), 0) FROM events").Scan(&last)
	return last, err
}

func (f *Factory) Tells(tell func(string)) { f.notices = once(tell) }

func (f *Factory) signedIn(ctx context.Context, server string) (client.SignIn, error) {
	var unmoved error
	if !f.Serving() {
		if _, asked := f.moved.LoadOrStore(server, true); !asked {
			_, unmoved = client.Moved(ctx, server)
		}
	}
	s, err := client.SignedIn(server)
	if err == nil && unmoved != nil && f.notices != nil {
		f.notices(notKept(server, unmoved))
	}
	return s, err
}

func notKept(server string, err error) string {
	return "the address that " + server + " gives is not kept: " + err.Error()
}

func (f *Factory) Join(ctx context.Context, server, does string) (*Joined, error) {
	s, err := client.Which(server)
	if err != nil {
		return nil, err
	}
	if s, err = f.signedIn(ctx, s.Server); err != nil {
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
	mine, err := f.store.Read(0)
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
		return nil, errNothingApplied
	}
	if _, _, err := engine.Fold(all); err != nil {
		return nil, err
	}
	if unsent := len(all) - int(head.Sequence); unsent > 0 && aside == 0 && does != "" && does != staff.Lead {
		hosts, err := s.Hosts(ctx, name)
		if err != nil && client.Status(err) != http.StatusNotFound {
			return nil, err
		}
		if !thisOf(hosts).Prime {
			return nil, fmt.Errorf("this machine holds %d events that the server has not got, and only the prime sends them: join as %s and run satelle serve first", unsent, staff.Lead)
		}
	}
	if _, err := s.Join(ctx, name, all[0], does); err != nil {
		return nil, err
	}
	if err := errors.Join(f.store.Append(more), f.Book.Follow()); err != nil {
		return nil, err
	}
	hosts, err := s.Hosts(ctx, name)
	if err != nil && client.Status(err) != http.StatusNotFound {
		return nil, err
	}
	if does != "" && does != staff.Lead && thisOf(hosts).Does == "" {
		return nil, errors.New("the server does not know what a machine does; it needs a newer release")
	}
	if err := f.setJoined(func(was *joined) *joined {
		if was != nil && was.Server == s.Server && was.Name == name {
			was.Sent, was.Hosts, was.Removed = sent, hosts, false
			return was
		}
		return &joined{Server: s.Server, Name: name, Sent: sent, Hosts: hosts}
	}); err != nil {
		return nil, err
	}
	source, _ := f.source()
	f.hold(ctx, source)
	j, err := f.Joined()
	if j != nil && aside != 0 {
		j.Unsent, j.Aside = 0, aside
	}
	return j, err
}

func (f *Factory) parted(ctx context.Context, s client.SignIn, name string, last uint64, head cloud.Head) (common uint64, aside int) {
	j, err := f.joined()
	if j == nil || err != nil || j.Server != s.Server || j.Name != name {
		return 0, 0
	}
	mine, theirs, same, err := f.branched(ctx, s, j, last, head)
	if err != nil || same == len(mine) || same == len(theirs) {
		return 0, 0
	}
	return mine[same-1].Sequence, len(mine) - same
}

func (f *Factory) name(ctx context.Context) (string, error) {
	source, err := f.source()
	if err != nil {
		if source = f.tree().commit(ctx, "HEAD"); source == "" {
			return "", err
		}
	}
	lacks := f.hold(ctx, source)
	c, err := f.configAt(ctx, source)
	if err != nil && lacks != nil {
		return "", lacks
	}
	return c.Name, err
}

func (f *Factory) continued(ctx context.Context, s client.SignIn, name string, mine []ledger.Event, head cloud.Head) ([]ledger.Event, error) {
	if uint64(len(mine)) >= head.Sequence {
		_, err := f.store.after(head)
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
	j := &Joined{Server: at.Server, Name: at.Name, Page: at.Server + cloud.PageOf(at.Name), Unsent: last - min(at.Sent, last), Hosts: at.Hosts, Others: at.Others, Started: f.role.started, Removed: at.Removed, sent: at.Sent}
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
	term, may := f.role.may()
	if !may {
		return nil
	}
	return f.sendAs(ctx, term)
}

func (f *Factory) sendAs(ctx context.Context, term uint64) error {
	f.syncing.Lock()
	defer f.syncing.Unlock()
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
		if err := f.sent(j, head.Sequence); err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		if head, err = s.Send(ctx, j.Name, term, next(events)); err != nil {
			return err
		}
		if head.Sequence < events[0].Sequence || head.Sequence > events[len(events)-1].Sequence {
			return errors.New("the hub says that it holds other events than it was sent")
		}
	}
}

func next(events []ledger.Event) []ledger.Event {
	size, whole, full := 0, 0, false
	for i, e := range events {
		if !ofResult(e) {
			if whole = i; full {
				return events[:i]
			}
		}
		text, _ := json.Marshal(e)
		if size += len(text); i >= batch || i != 0 && size > batchSize {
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
	inside, item, _, err := (&Factory{Root: root}).inside()
	if err != nil {
		return err
	}
	return MayAct(Caller{Inside: inside, Item: item}, act)
}

func (f *Factory) ActsHere(ctx context.Context, by Caller, act string) error {
	if err := f.MayChange(ctx, act); err != nil || !by.OnlyPrime {
		return f.marks(by, err)
	}
	j, err := f.joined()
	if err != nil {
		return err
	}
	if j == nil || !before(j.Until) {
		return fmt.Errorf("%s is refused here: this machine is signed in for work only, and acts as the orchestrator only while it is prime and its serve runs", act)
	}
	return nil
}

const (
	oneAnswer   = 3 * time.Second
	allAnswers  = 7 * time.Second
	asksAddress = time.Second
	asksAll     = "satelle services"
)

func (d *doctor) joined(ctx context.Context) {
	j, err := d.f.joined()
	if err != nil {
		path := word(d.f.runtime("joined.json"))
		d.found("joined", err, "mv "+path+" "+path+".old && satelle join --as DUTY")
	}
	if j == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, allAnswers)
	defer cancel()
	answers := d.service(ctx, cloud.ServerName, j.Server, "curl -sS "+word(j.Server+cloud.HealthPath))
	s, err := client.SignedIn(j.Server)
	if err != nil {
		d.found("sign-in", err, "satelle login "+j.Server)
		return
	}
	if answers {
		asked, cancel := context.WithTimeout(ctx, asksAddress)
		hub, err := client.HubOf(asked, j.Server)
		cancel()
		if err != nil {
			d.found("address", fmt.Errorf("%w; whoever runs the server mends it in its settings, as docs/HOSTING.md says", err), "curl -sS "+word(j.Server+cloud.AddressPath))
		}
		s.Hub = cmp.Or(hub, s.Hub)
	}
	if s.Hub != s.Server {
		answers = d.service(ctx, cloud.HubName, s.Hub, asksAll)
	}
	if !answers {
		d.missed("sign-in", "it needs an answer of "+s.Hub)
		return
	}
	_, err = s.HeadAsSignedIn(ctx, j.Name)
	fix := asksAll
	switch {
	case client.Status(err) == http.StatusUnauthorized:
		fix = "satelle login " + j.Server
	case client.Status(err) == http.StatusNotFound, client.Removed(err):
		fix = "satelle join " + j.Server
	case client.Away(err):
		err = fmt.Errorf("%s answers too slowly or not at all: %w", s.Hub, err)
	}
	d.found("sign-in", err, fix)
}

func (d *doctor) service(ctx context.Context, name, address, fix string) bool {
	ctx, cancel := context.WithTimeout(ctx, oneAnswer)
	defer cancel()
	err := client.Answers(ctx, name, address)
	switch {
	case ctx.Err() != nil && err != nil:
		err = fmt.Errorf("%s: it answers too slowly or not at all: %w", address, err)
	case err != nil:
		err = fmt.Errorf("%s: %w", address, err)
	}
	return d.found(name, err, fix)
}
