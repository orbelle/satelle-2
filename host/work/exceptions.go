package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func keptOf(by engine.Actor) factory.KeptActor {
	return factory.KeptActor{Actor: by, SignedIn: by.SignedIn}
}

func (f *Factory) opens(ctx context.Context, repository, reason string, lasts time.Duration, machine string) (o engine.NewException, longest time.Duration, err error) {
	source, err := f.Source()
	if err != nil {
		return o, 0, err
	}
	dir, err := f.Substrate(ctx, source)
	if err != nil {
		return o, 0, err
	}
	owns, err := factory.OwnsIn(dir)
	if err != nil {
		return o, 0, err
	}
	if !slices.ContainsFunc(owns.Owns, func(e factory.Owned) bool { return slices.Contains(e.Repositories, repository) }) {
		return o, 0, engine.Refusal(fmt.Sprintf("%s of the applied factory names no command that repository %q owns, so there is nothing to except", factory.OwnsFile, repository))
	}
	o = engine.NewException{Repository: repository, Reason: strings.TrimSpace(factory.Veil(reason)), At: time.Now().UTC(), Machine: machine}
	o.Until = o.At.Add(lasts)
	if o.ID, err = f.NewID("exc"); err == nil {
		o.Request, err = f.NewID("sto")
	}
	return o, owns.LongestException(), err
}

func (f *Factory) isJoined() (bool, error) {
	j, err := f.Membership()
	return j != nil, err
}

func (f *Factory) BeginException(ctx context.Context, repository, reason string, lasts time.Duration, machine string, by engine.Actor) (o engine.NewException, err error) {
	applied, err := f.Book.Applied()
	if err == nil {
		err = applied.MayOpenException(by)
	}
	if err != nil {
		return o, err
	}
	o, longest, err := f.opens(ctx, repository, reason, lasts, machine)
	if err != nil {
		return o, err
	}
	if err := f.CarryExceptions(); err != nil {
		return o, err
	}
	if err := f.Book.BeginException(o, longest, by); err != nil {
		return o, err
	}
	f.keepsToo([]string{o.ID}, func(k *factory.KeptException) { k.Begun = &factory.KeptOpening{NewException: o, For: keptOf(by)} })
	return o, nil
}

func (f *Factory) keepsToo(ids []string, change func(k *factory.KeptException)) {
	joined, err := f.isJoined()
	for _, id := range ids {
		if joined && err == nil {
			err = f.KeepsException(id, change)
		}
	}
	if err != nil {
		f.Say("it is in the ledger, and is lost if another machine is prime before the server has it, because it cannot be kept beside: " + err.Error())
	}
}

func (f *Factory) keeper(by engine.Actor) (engine.Actor, error) {
	j, err := f.Membership()
	if err != nil || j == nil || j.Led() {
		return by, err
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return by, err
	}
	if s.Work {
		return by, engine.Refusal("this machine is signed in for work only, so no exception is opened or ended on it while the server does not answer")
	}
	by.SignedIn = s.Principal
	return by, nil
}

func (f *Factory) KeepException(ctx context.Context, repository, reason string, lasts time.Duration, machine string, by engine.Actor) (o engine.NewException, err error) {
	judged, err := f.keeper(by)
	if err != nil {
		return o, err
	}
	applied, err := f.Book.Applied()
	if err != nil {
		return o, err
	}
	if err := applied.MayOpenException(judged); err != nil {
		return o, err
	}
	o, longest, err := f.opens(ctx, repository, reason, lasts, machine)
	if err != nil {
		return o, err
	}
	if !applied.TakesRequests() {
		return o, engine.NoRequests
	}
	all, err := f.Exceptions()
	if err != nil {
		return o, err
	}
	if err := o.MayBegin(all, longest, time.Now()); err != nil {
		return o, err
	}
	return o, f.KeepsException(o.ID, func(k *factory.KeptException) { k.Begun = &factory.KeptOpening{NewException: o, For: keptOf(by)} })
}

func (f *Factory) ending(what string, by engine.Actor) engine.ExceptionEnded {
	return engine.ExceptionEnded{Mark: cmp.Or(by.Act, factory.NewUUID()), What: strings.TrimSpace(factory.Veil(what)), At: time.Now().UTC()}
}

func (f *Factory) EndException(what string, by engine.Actor) (ended []string, err error) {
	if err := f.CarryExceptions(); errors.As(err, new(engine.Crowded)) {
		if ended, err = f.KeepExceptionEnd(what, by); err != nil {
			return nil, err
		}
		if err := f.CarryExceptions(); err != nil && !errors.As(err, new(engine.Crowded)) {
			return ended, err
		}
		return ended, nil
	} else if err != nil {
		return nil, err
	}
	end := f.ending(what, by)
	if ended, err = f.Book.EndException(end, by); err != nil {
		return nil, err
	}
	f.keepsToo(ended, func(k *factory.KeptException) { k.Ended = &factory.KeptEnd{ExceptionEnded: end, For: keptOf(by)} })
	return ended, nil
}

func (f *Factory) KeepExceptionEnd(what string, by engine.Actor) (ended []string, err error) {
	judged, err := f.keeper(by)
	if err != nil {
		return nil, err
	}
	applied, err := f.Book.Applied()
	if err != nil {
		return nil, err
	}
	if err := applied.MayEndException(judged); err != nil {
		return nil, err
	}
	end := f.ending(what, by)
	if err := end.Fault(); err != nil {
		return nil, err
	}
	all, err := f.Exceptions()
	if err != nil {
		return nil, err
	}
	left := query.NotEnded(all)
	if len(left) == 0 {
		return nil, engine.NoException
	}
	for _, x := range left {
		if err := f.KeepsException(x.ID, func(k *factory.KeptException) { k.Ended = &factory.KeptEnd{ExceptionEnded: end, For: keptOf(by)} }); err != nil {
			return ended, err
		}
		ended = append(ended, x.ID)
	}
	return ended, nil
}

func (f *Factory) ExceptionsGiven() ([]byte, error) {
	left, err := f.ExceptionsLeft()
	if err != nil || len(left) == 0 {
		return nil, err
	}
	return json.Marshal(left)
}

func (f *Factory) TakeExceptions(from Carried) error {
	if len(from.Text) == 0 {
		return nil
	}
	var list []factory.KeptException
	if err := json.Unmarshal(from.Text, &list); err != nil {
		return engine.Refusal("what ran under an exception on the machine that asks cannot be read: " + err.Error())
	}
	return f.takeExceptions(list, from.Hosts, from.Head, from.Host, from.Account)
}

func (f *Factory) ExceptionsOf(hosts []cloud.Host, head cloud.Head) (faults error) {
	for _, h := range hosts {
		var said struct {
			Exceptions []factory.KeptException `json:"exceptions"`
		}
		if !h.This && json.Unmarshal(h.Offer, &said) == nil {
			faults = errors.Join(faults, f.takeExceptions(said.Exceptions, hosts, head, h.ID, h.Principal))
		}
	}
	return errors.Join(faults, f.CarryExceptions())
}

func (f *Factory) takeExceptions(list []factory.KeptException, hosts []cloud.Host, head cloud.Head, host int64, account string) (faults error) {
	who := func(act, mark string, k factory.KeptActor) (engine.Actor, error) {
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == host }); i >= 0 && hosts[i].ForWork {
			return engine.Actor{}, engine.Refusal("the machine that asks is signed in for work only")
		}
		if err := MayOrder(hosts, host, act, nil, f.Contributes); err != nil {
			return engine.Actor{}, err
		}
		by, err := f.CallerOf(Carried{cloud.Command{ID: mark, By: k.Name, Kind: k.Kind, Host: host, Account: account}, hosts, head})
		return by.Actor, err
	}
	for _, k := range list {
		faults = errors.Join(faults, f.carryException(k, who, cloud.NameOf(hosts, host)))
	}
	return faults
}

func (f *Factory) CarryExceptions() (faults error) {
	kept, err := f.KeptExceptions()
	if err != nil || len(kept) == 0 {
		return err
	}
	for _, k := range kept {
		faults = errors.Join(faults, f.carryException(k, func(_, mark string, k factory.KeptActor) (engine.Actor, error) {
			by := k.Actor
			by.SignedIn, by.Act = k.SignedIn, mark
			return by, nil
		}, ""))
	}
	_, err = f.ExceptionsLeft()
	return errors.Join(faults, err)
}

func (f *Factory) carryException(k factory.KeptException, who func(act, mark string, by factory.KeptActor) (engine.Actor, error), place string) error {
	all, err := f.RecordedExceptions(math.MaxInt64)
	if err != nil {
		return err
	}
	k = k.Without(all, func(mark string) bool { return f.Book.Did(factory.RefusedMark + mark) })
	if o := k.Begun; o != nil {
		by, err := who(factory.ExceptionBegin, k.ID, o.For)
		if err == nil {
			by.Place = place
			err = f.Book.CarryException(o.NewException, by)
		}
		if errors.As(err, new(engine.Crowded)) {
			return err
		}
		said := fmt.Sprintf("exception %s for repository %s, which %s opened at %s until %s with the reason %q", k.ID, o.Repository, o.For.Name, o.At.Format(time.RFC3339), o.Until.Format(time.RFC3339), o.Reason)
		if err := f.exceptionTaken(k.ID, k.ID, said, place, err); err != nil {
			return err
		}
	}
	for _, r := range k.Ran {
		by := factory.Satelle
		by.Place = place
		r.Command = factory.Veil(r.Command)
		err := f.Book.RanUnderException(k.ID, []engine.OwnedRun{r}, by)
		if err := f.exceptionTaken(k.ID, r.Mark, fmt.Sprintf("%s, which ran on %s at %s under exception %s", r.Command, r.Machine, r.At.Format(time.RFC3339), k.ID), place, err); err != nil {
			return err
		}
	}
	if e := k.Ended; e != nil {
		by, err := who(factory.ExceptionEnd, e.Mark, e.For)
		if err == nil {
			by.Place = place
			err = f.Book.CarryExceptionEnd(k.ID, e.ExceptionEnded, by)
		}
		return f.exceptionTaken(k.ID, e.Mark, fmt.Sprintf("the end of exception %s, which %s gave at %s with the words %q", k.ID, e.For.Name, e.At.Format(time.RFC3339), e.What), place, err)
	}
	return nil
}

func (f *Factory) exceptionTaken(id, mark, what, place string, err error) error {
	var refused engine.Refusal
	switch {
	case err == nil || errors.Is(err, engine.ErrDone):
		return nil
	case !errors.As(err, &refused):
		return err
	}
	about := ""
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if x := engine.ExceptionIn(state.Exceptions, id); x != nil {
			about = x.Request
		}
	})
	by := factory.Satelle
	by.Act = factory.RefusedMark + mark
	err = f.Book.Note(factory.OpNotTaken, about, NotTaken{Item: about, Host: cmp.Or(place, f.Role.Name(f.Role.This())), Event: mark, Reason: factory.Veil(what) + " was kept on a machine, and is refused: " + refused.Error()}, by)
	if errors.Is(err, engine.ErrDone) {
		return nil
	}
	return err
}
