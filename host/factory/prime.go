package factory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpAside   = query.OpAside
	AsideFile = "ledger-aside-"
)

type role struct {
	Mu      sync.Mutex
	Started bool
	stands  bool
	others  bool
	absent  bool
	term    uint64
	Until   time.Time
	hosts   []cloud.Host
	drains  bool
	Led     time.Time
	follows time.Time
	Loops   atomic.Bool
}

func (r *role) Know(hosts []cloud.Host) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.hosts = hosts
}

func (r *role) Expects(others bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.absent = others
}

func (r *role) Known() []cloud.Host {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.hosts
}

func (r *role) Many() bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.Started || r.absent || len(r.hosts) > 1
}

func (r *role) This() int64 {
	for _, h := range r.Known() {
		if h.This {
			return h.ID
		}
	}
	return 0
}

func (r *role) Heard() (at time.Time) {
	for _, h := range r.Known() {
		if h.This {
			at = h.Seen
		}
	}
	return at
}

func (r *role) Name(id int64) string {
	for _, h := range r.Known() {
		if h.ID == id {
			return h.Name()
		}
	}
	return cloud.Host{ID: id}.Worker()
}

func (r *role) Set(stands, others bool, term uint64, until time.Time) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.stands, r.others, r.term, r.Until, r.drains = stands, others || r.Started, term, until, false
}

func (r *role) Good(term uint64, until time.Time) time.Time {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.term == term && r.Until.After(until) {
		return r.Until
	}
	return until
}

func (r *role) Renews(term uint64, until time.Time) (leads bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.term != term || r.drains || !IsBefore(r.Until) {
		return false
	}
	if until.After(r.Until) {
		r.Until = until
	}
	return !r.stands
}

func (r *role) Drain(term uint64, anew bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if anew || !r.drains {
		r.Led = time.Now()
	}
	r.stands, r.others, r.term, r.Until, r.drains = true, true, term, time.Time{}, true
}

func (r *role) Draining() bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.drains
}

func (r *role) Followed(at time.Time) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.follows = at
}

func (r *role) Current() bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return IsBefore(r.follows.Add(Silence))
}

func (r *role) Leaves() bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.drains && time.Since(r.Led) < Silence
}

func (r *role) May() (term uint64, may bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.term, !r.stands && (!r.others || IsBefore(r.Until))
}

func IsBefore(until time.Time) bool {
	now := time.Now()
	return now.Before(until) && now.Round(0).Before(until.Round(0))
}

func Says() cloud.Beat {
	return cloud.Beat{Acts: true, Clients: true, Members: true, Services: true, Readers: true, Questions: true, Mail: true, Letters: true, Duties: true, Slack: true, GitHub: true, Machines: true, Issues: true, Keys: true, Attachments: true, AnswerAttachments: true, Commands: true}
}

func (f *Factory) Branched(ctx context.Context, s client.SignIn, j *Membership, last uint64, head cloud.Head) (mine, theirs []ledger.Event, same int, err error) {
	from := max(min(j.Sent, last, head.Sequence), 1) - 1
	if mine, err = f.Store.Read(from); err != nil {
		return nil, nil, 0, err
	}
	if len(mine) == 0 {
		return nil, nil, 0, errors.New("this machine has joined and its ledger is gone")
	}
	if theirs, err = Fetched(ctx, s, j.Name, from, mine[0].Prev); err != nil {
		return nil, nil, 0, err
	}
	for same < min(len(mine), len(theirs)) && mine[same].Hash == theirs[same].Hash {
		same++
	}
	if same == 0 {
		return nil, nil, 0, fmt.Errorf("the hub holds another ledger as %s, and this one is left as it is", j.Name)
	}
	return mine, theirs, same, nil
}

func (f *Factory) Recorded(file string) (bool, error) {
	_, err := f.Pended()
	f.Pending.Mu.Lock()
	defer f.Pending.Mu.Unlock()
	return f.Pending.Sides.Files[file], err
}

func (f *Factory) AskHosts(whole context.Context, server, name string) ([]cloud.Host, error) {
	s, err := f.SignedIn(whole, server)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(whole, Answering)
	defer cancel()
	hosts, err := s.Hosts(ctx, name)
	return hosts, Answered(whole, err)
}

type Elsewhere struct{ Act, Prime string }

func (e Elsewhere) Error() string {
	return fmt.Sprintf("%s is refused here: %s is prime for this factory, so run it there", e.Act, e.Prime)
}

func (f *Factory) MayChange(ctx context.Context, act string) error {
	j, err := f.Membership()
	if j == nil || err != nil {
		return err
	}
	keeps := !f.Alone(j) && (act == ExceptionBegin || act == ExceptionEnd || (act == "story new" || act == "request" || act == "story revise") && j.Led())
	if keeps && !j.Away.IsZero() && f.Serving() {
		return Away{j.Away}
	}
	if IsBefore(j.Until) {
		return nil
	}
	asked := time.Now()
	hosts, err := f.AskHosts(ctx, j.Server, j.Name)
	prime := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	switch {
	case client.Removed(err):
		return fmt.Errorf("%s is refused here: %w", act, err)
	case keeps && Unanswered(err):
		if !j.Away.IsZero() {
			asked = j.Away
		}
		return Away{asked}
	case err != nil && !j.HasOthers() && j.leads():
		return nil
	case err == nil && !ThisOf(hosts).Leads() && prime < 0:
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, no machine is prime now, and this one cannot be: it does %s; nothing was changed", act, ThisOf(hosts).DoesNow())}
	case err != nil:
		who := "no machine was"
		if i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.Prime }); i >= 0 {
			who = cloud.NameOf(j.Hosts, j.Hosts[i].ID) + " was"
		}
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, %s prime when the hub last answered, and nothing was changed: %w", act, who, err)}
	case prime >= 0 && !hosts[prime].This:
		return notLeading{Elsewhere{act, cloud.NameOf(hosts, hosts[prime].ID)}}
	case prime >= 0 && j.HasOthers():
		return notLeading{fmt.Errorf("%s is refused here: this machine is prime and its serve has not taken the factory over yet, so run it again when satelle status says that serve runs", act)}
	case prime < 0 && slices.ContainsFunc(hosts, func(h cloud.Host) bool { return !h.This }):
		return notLeading{fmt.Errorf("%s is refused here: only the prime changes the factory, no machine is prime now, and nothing was changed: run satelle serve", act)}
	}
	return nil
}

func (f *Factory) HandBack(ctx context.Context) error {
	j, err := f.Membership()
	if err != nil {
		return err
	}
	if j == nil {
		return errors.New("this factory has not joined a server, so there is no role to hand back")
	}
	s, err := f.SignedIn(ctx, j.Server)
	if err != nil {
		return err
	}
	hosts, err := s.HandBack(ctx, j.Name)
	if err != nil {
		return err
	}
	return f.Amend(j, func(now *Membership) { now.Hosts = hosts })
}
