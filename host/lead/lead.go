package lead

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	LeadLock = "lead.lock"
	LeadNext = "lead-next.json"
	moving   = 5 * time.Second
)

var errNoTerm = errors.New("the serve here has not said under which number it is prime: run satelle update, or start serve again")

func (f *Factory) handsOver(tell func(string)) *os.File {
	held, err := f.Locks(LeadLock, cmp.Or(f.EntryWait, factory.Answering))
	if err != nil {
		tell("the log may lack who moved the role of prime, for satelle lead has not ended here: " + err.Error())
	}
	return held
}

type move struct {
	at    *factory.Membership
	hosts []cloud.Host
	id    int64
}

func (f *Factory) Lead(ctx context.Context, name string, within time.Duration, by engine.Actor) (called string, err error) {
	m, err := f.moves(ctx, name, by)
	if err != nil {
		return "", err
	}
	return cloud.NameOf(m.hosts, m.id), f.awaitsPrime(ctx, m, within)
}

func (f *Factory) MoveLead(ctx context.Context, name string, by engine.Actor) error {
	_, err := f.moves(ctx, name, by)
	return err
}

func (f *Factory) AwaitLead(ctx context.Context, name string, within time.Duration) (called string, err error) {
	m, err := f.moveTo(ctx, name)
	if err != nil {
		return "", err
	}
	return cloud.NameOf(m.hosts, m.id), f.awaitsPrime(ctx, m, within)
}

func (f *Factory) moves(ctx context.Context, name string, by engine.Actor) (m move, err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.MayMoveRole(by) })
	if err != nil {
		return m, err
	}
	if m, err = f.moveTo(ctx, name); err != nil {
		return m, err
	}
	if h, _ := HostIn(m.hosts, m.id); h.Making() && h.Leads() && !h.Prime && !h.HandedBack && !h.LastResort() && !h.Gone {
		return m, f.LeadsLater(m.id, by)
	}
	m.hosts, err = f.moveRole(ctx, m.at, m.hosts, m.id, by, "")
	return m, err
}

func (f *Factory) moveTo(ctx context.Context, name string) (m move, err error) {
	if m.at, err = f.Membership(); err != nil {
		return m, err
	}
	if m.at == nil {
		return m, errors.New("this factory has not joined a server, so there is no role to move")
	}
	c, err := f.Config(ctx)
	if err != nil {
		return m, err
	}
	if m.hosts, err = f.AskHosts(ctx, m.at.Server, m.at.Name); err != nil {
		return m, err
	}
	found := c.Called(m.hosts, name)
	if len(found) != 1 {
		return m, unclear(name, len(found), m.hosts)
	}
	m.id = found[0].ID
	return m, nil
}

func unclear(name string, fit int, hosts []cloud.Host) error {
	var able []string
	for _, h := range hosts {
		if h.Leads() && !h.HandedBack && h.Serves {
			able = append(able, cloud.NameOf(hosts, h.ID))
		}
	}
	can := "no machine can lead now"
	if len(able) != 0 {
		can = "those that can lead are " + strings.Join(able, ", ")
	}
	if fit == 0 {
		return engine.Refusal(fmt.Sprintf("this factory has no machine %s: %s", name, can))
	}
	return engine.Refusal(fmt.Sprintf("more than one machine is called %s: name it as machine NUMBER; %s", name, can))
}

func (f *Factory) moveRole(ctx context.Context, j *factory.Membership, hosts []cloud.Host, id int64, by engine.Actor, why string) ([]cloud.Host, error) {
	held, err := f.Locks(LeadLock, factory.Answering)
	if err != nil {
		return nil, fmt.Errorf("the role is being moved here already: %w", err)
	}
	defer held.Close()
	return f.moveHeld(ctx, j, hosts, id, by, why)
}

func (f *Factory) moveHeld(ctx context.Context, j *factory.Membership, hosts []cloud.Host, id int64, by engine.Actor, why string) ([]cloud.Host, error) {
	now, err := f.Membership()
	if err != nil {
		return nil, err
	}
	if now == nil || now.Term == 0 {
		return nil, errNoTerm
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return nil, err
	}
	limited, cancel := context.WithTimeout(ctx, moving)
	defer cancel()
	after, err := s.Lead(limited, j.Name, cloud.Lead{Host: id, Term: now.Term})
	status := client.Status(err)
	switch {
	case status == http.StatusNotFound && !client.Removed(err):
		return nil, errors.New("the server does not know how to move the role to a machine; it needs a newer release")
	case err != nil && (status == 0 || status >= http.StatusInternalServerError):
		return nil, fmt.Errorf("it is not known whether the server took the request, so run satelle lead again: %w", factory.NoAnswer{Cause: err})
	case err != nil:
		return nil, err
	}
	os.Remove(f.Runtime(LeadNext))
	if err := f.Book.Led(engine.Led{From: cloud.NameOf(hosts, factory.ThisOf(hosts).ID), To: cloud.NameOf(hosts, id), Reason: why}, by); err != nil {
		return nil, fmt.Errorf("the server has taken the request, and the log has no entry of it: %w", err)
	}
	return after, nil
}

type NextLead struct {
	Machine  int64
	Term     uint64
	By       engine.Actor
	Place    string           `json:",omitempty"`
	Act      string           `json:",omitempty"`
	For      string           `json:",omitempty"`
	Maker    string           `json:",omitempty"`
	Wish     uint64           `json:",omitempty"`
	SignedIn string           `json:",omitempty"`
	StandsIn *engine.StandsIn `json:",omitempty"`
}

func (n NextLead) by() engine.Actor {
	by := n.By
	by.Place, by.Act, by.For, by.Maker, by.Wish, by.SignedIn, by.StandsIn = n.Place, n.Act, n.For, n.Maker, n.Wish, n.SignedIn, n.StandsIn
	return by
}

func HostIn(hosts []cloud.Host, id int64) (h cloud.Host, found bool) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == id })
	if i < 0 {
		return h, false
	}
	return hosts[i], true
}

func (f *Factory) LeadsLater(id int64, by engine.Actor) error {
	held, err := f.Locks(LeadLock, factory.Answering)
	if err != nil {
		return fmt.Errorf("the role is being moved here already: %w", err)
	}
	defer held.Close()
	j, err := f.Membership()
	if err != nil {
		return err
	}
	if j == nil || j.Term == 0 {
		return errNoTerm
	}
	text, err := json.Marshal(NextLead{id, j.Term, by, by.Place, by.Act, by.For, by.Maker, by.Wish, by.SignedIn, by.StandsIn})
	if err != nil {
		return err
	}
	return factory.ReplaceFile(f.Runtime(LeadNext), string(text))
}

func (f *Factory) whileAsked(asked []byte, does func() error) error {
	held, err := f.Locks(LeadLock, factory.Answering)
	if err != nil {
		return fmt.Errorf("the role is being moved here already: %w", err)
	}
	defer held.Close()
	now, err := os.ReadFile(f.Runtime(LeadNext))
	if errors.Is(err, os.ErrNotExist) || err == nil && !bytes.Equal(now, asked) {
		return nil
	}
	if err != nil {
		return err
	}
	return does()
}

func (f *Factory) MovesLater(ctx context.Context, tell func(string)) error {
	data, err := os.ReadFile(f.Runtime(LeadNext))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	j, err := f.Membership()
	if err != nil {
		return err
	}
	var next NextLead
	hosts := f.Role.Known()
	drops := func(why string) error {
		tell(fmt.Sprintf("the lead is not moved to %s: %s", cloud.NameOf(hosts, next.Machine), why))
		return os.Remove(f.Runtime(LeadNext))
	}
	if err := json.Unmarshal(data, &next); err != nil {
		return f.whileAsked(data, func() error { return drops(err.Error()) })
	}
	if j == nil || j.Term != next.Term {
		return f.whileAsked(data, func() error { return drops("the lead has moved since that was asked") })
	}
	h, _ := HostIn(hosts, next.Machine)
	if _, may := f.Role.May(); !may || h.Making() {
		return nil
	}
	if hosts, err = f.AskHosts(ctx, j.Server, j.Name); err != nil {
		return err
	}
	if h, _ = HostIn(hosts, next.Machine); h.Making() || !h.Serves && !h.Gone && h.ID != 0 {
		return nil
	}
	return f.whileAsked(data, func() error {
		_, err := f.moveHeld(ctx, j, hosts, next.Machine, next.by(), "")
		if err != nil && !factory.Unanswered(err) {
			return drops(err.Error())
		}
		return err
	})
}

func (f *Factory) awaitsPrime(whole context.Context, m move, within time.Duration) error {
	hosts, id := m.hosts, m.id
	ctx, cancel := context.WithTimeout(whole, within)
	defer cancel()
	var fault error
	for {
		prime, named := cloud.PrimeOf(hosts)
		if named && prime.ID == id {
			return nil
		}
		factory.Wait(ctx, factory.Every)
		now, err := f.AskHosts(ctx, m.at.Server, m.at.Name)
		switch {
		case whole.Err() != nil:
			return whole.Err()
		case err == nil:
			hosts, fault = now, nil
		case ctx.Err() == nil:
			fault = err
		default:
			who := "no machine"
			if named {
				who = cloud.NameOf(hosts, prime.ID)
			}
			late := fmt.Sprintf("%s did not become prime in %s: ", cloud.NameOf(hosts, id), engine.Duration(within))
			if fault != nil {
				return fmt.Errorf("%s%s was prime when the server last answered, and now: %w", late, who, fault)
			}
			if h, _ := HostIn(hosts, id); h.Making() {
				who += " is prime, and that machine makes its state and leads as soon as it is in place"
				return errors.New(late + who)
			}
			return errors.New(late + who + " is prime")
		}
	}
}
