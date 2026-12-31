package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ExceptionBegin = "exception begin"
	ExceptionEnd   = "exception end"

	exceptionsFolder = "exceptions"
	refusedMark      = "refused "
)

type keptActor struct {
	engine.Actor
	SignedIn string `json:",omitempty"`
}

func keptOf(by engine.Actor) keptActor { return keptActor{by, by.SignedIn} }

type keptOpening struct {
	engine.NewException
	For keptActor
}

type keptEnd struct {
	engine.ExceptionEnded
	For keptActor
}

type keptException struct {
	ID    string
	Begun *keptOpening      `json:",omitempty"`
	Ran   []engine.OwnedRun `json:",omitempty"`
	Ended *keptEnd          `json:",omitempty"`
}

func (k keptException) empty() bool { return k.Begun == nil && len(k.Ran) == 0 && k.Ended == nil }

func (k keptException) without(all []engine.Exception, refused func(mark string) bool) keptException {
	x := cmp.Or(engine.ExceptionIn(all, k.ID), &engine.Exception{})
	if x.ID != "" || refused(k.ID) {
		k.Begun = nil
	}
	k.Ran = slices.DeleteFunc(slices.Clone(k.Ran), func(r engine.OwnedRun) bool { return x.Has(r.Mark) || refused(r.Mark) })
	if k.Ended != nil && (x.Ended != nil && x.Ended.Mark == k.Ended.Mark || refused(k.Ended.Mark)) {
		k.Ended = nil
	}
	return k
}

func (f *Factory) exceptionFile(id string) string {
	return f.runtime(exceptionsFolder, filepath.Base(id)+".json")
}

func (f *Factory) keptExceptions() (list []keptException, err error) {
	files, err := filepath.Glob(f.runtime(exceptionsFolder, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		k, err := f.keptException(strings.TrimSuffix(filepath.Base(file), ".json"))
		if err != nil {
			return nil, err
		}
		if !k.empty() {
			list = append(list, k)
		}
	}
	return list, nil
}

func (f *Factory) keptException(id string) (k keptException, err error) {
	file := f.exceptionFile(id)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return keptException{ID: id}, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &k)
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", file, err)
	}
	return k, err
}

func (f *Factory) keepsException(id string, change func(k *keptException)) error {
	return f.locked(exceptionsFolder, func() error {
		k, err := f.keptException(id)
		if err != nil {
			return err
		}
		if change(&k); k.empty() {
			if err := os.Remove(f.exceptionFile(id)); !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		data, err := json.Marshal(k)
		if err != nil {
			return err
		}
		return writeSynced(f.exceptionFile(id), data)
	})
}

func (f *Factory) recordedExceptions(to uint64) ([]engine.Exception, error) {
	if f.pull != nil {
		if err := f.pullExceptions(); err != nil {
			return nil, err
		}
	}
	events, err := f.store.exceptions(to)
	if err != nil {
		return nil, err
	}
	return engine.ExceptionsBy(events)
}

func (f *Factory) exceptions() ([]engine.Exception, error) {
	all, err := f.recordedExceptions(math.MaxInt64)
	if err != nil {
		return nil, err
	}
	kept, err := f.keptExceptions()
	for _, k := range kept {
		x := engine.ExceptionIn(all, k.ID)
		if x == nil && k.Begun == nil {
			continue
		}
		if x == nil {
			o := k.Begun
			all = append(all, engine.Exception{ID: k.ID, Repository: o.Repository, Reason: o.Reason, Request: o.Request, By: o.For.Name, At: o.At, Until: o.Until, Machine: o.Machine})
			x = &all[len(all)-1]
		}
		x.Ran = append(slices.Clone(x.Ran), k.without([]engine.Exception{*x}, func(string) bool { return false }).Ran...)
		if x.Ended == nil && k.Ended != nil {
			end := k.Ended.ExceptionEnded
			end.By = k.Ended.For.Name
			x.Ended = &end
		}
	}
	return all, err
}

func (f *Factory) ranUnder(id, command string) error {
	machine, _ := os.Hostname()
	return f.keepsException(id, func(k *keptException) {
		k.Ran = append(k.Ran, engine.OwnedRun{Mark: newUUID(), Command: command, At: time.Now().UTC(), Machine: machine})
	})
}

func (f *Factory) opens(ctx context.Context, repository, reason string, lasts time.Duration, machine string) (o engine.NewException, longest time.Duration, err error) {
	source, err := f.source()
	if err != nil {
		return o, 0, err
	}
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return o, 0, err
	}
	owns, err := ownsIn(dir)
	if err != nil {
		return o, 0, err
	}
	if !slices.ContainsFunc(owns.Owns, func(e owned) bool { return slices.Contains(e.Repositories, repository) }) {
		return o, 0, engine.Refusal(fmt.Sprintf("%s of the applied factory names no command that repository %q owns, so there is nothing to except", ownsFile, repository))
	}
	o = engine.NewException{Repository: repository, Reason: strings.TrimSpace(veil(reason)), At: time.Now().UTC(), Machine: machine}
	o.Until = o.At.Add(lasts)
	if o.ID, err = f.NewID("exc"); err == nil {
		o.Request, err = f.NewID("sto")
	}
	return o, owns.longest(), err
}

func (f *Factory) isJoined() (bool, error) {
	j, err := f.joined()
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
	if err := f.carryExceptions(); err != nil {
		return o, err
	}
	if err := f.Book.BeginException(o, longest, by); err != nil {
		return o, err
	}
	f.keepsToo([]string{o.ID}, func(k *keptException) { k.Begun = &keptOpening{o, keptOf(by)} })
	return o, nil
}

func (f *Factory) keepsToo(ids []string, change func(k *keptException)) {
	joined, err := f.isJoined()
	for _, id := range ids {
		if joined && err == nil {
			err = f.keepsException(id, change)
		}
	}
	if err != nil {
		f.tell("it is in the ledger, and is lost if another machine is prime before the server has it, because it cannot be kept beside: " + err.Error())
	}
}

func (f *Factory) keeper(by engine.Actor) (engine.Actor, error) {
	j, err := f.joined()
	if err != nil || j == nil || j.led() {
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
	all, err := f.exceptions()
	if err != nil {
		return o, err
	}
	if err := o.MayBegin(all, longest, time.Now()); err != nil {
		return o, err
	}
	return o, f.keepsException(o.ID, func(k *keptException) { k.Begun = &keptOpening{o, keptOf(by)} })
}

func (f *Factory) ending(what string, by engine.Actor) engine.ExceptionEnded {
	return engine.ExceptionEnded{Mark: cmp.Or(by.Act, newUUID()), What: strings.TrimSpace(veil(what)), At: time.Now().UTC()}
}

func (f *Factory) EndException(what string, by engine.Actor) (ended []string, err error) {
	if err := f.carryExceptions(); errors.As(err, new(engine.Crowded)) {
		if ended, err = f.KeepExceptionEnd(what, by); err != nil {
			return nil, err
		}
		if err := f.carryExceptions(); err != nil && !errors.As(err, new(engine.Crowded)) {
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
	f.keepsToo(ended, func(k *keptException) { k.Ended = &keptEnd{end, keptOf(by)} })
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
	all, err := f.exceptions()
	if err != nil {
		return nil, err
	}
	left := query.NotEnded(all)
	if len(left) == 0 {
		return nil, engine.NoException
	}
	for _, x := range left {
		if err := f.keepsException(x.ID, func(k *keptException) { k.Ended = &keptEnd{end, keptOf(by)} }); err != nil {
			return ended, err
		}
		ended = append(ended, x.ID)
	}
	return ended, nil
}

func (f *Factory) exceptionsLeft() ([]keptException, error) {
	kept, err := f.keptExceptions()
	if err != nil || len(kept) == 0 {
		return nil, err
	}
	j, err := f.joined()
	if err != nil {
		return nil, err
	}
	sent := uint64(math.MaxInt64)
	if j != nil && f.pull == nil {
		sent = j.Sent
	}
	all, err := f.recordedExceptions(sent)
	if err != nil {
		return nil, err
	}
	refused := func(mark string) bool {
		_, at, made, err := f.Book.Made(refusedMark + mark)
		return made && err == nil && at <= sent
	}
	var left []keptException
	for _, k := range kept {
		now := k.without(all, refused)
		if f.pull == nil && (len(now.Ran) != len(k.Ran) || (now.Begun == nil) != (k.Begun == nil) || (now.Ended == nil) != (k.Ended == nil)) {
			if err := f.keepsException(k.ID, func(k *keptException) { *k = k.without(all, refused); now = *k }); err != nil {
				return nil, err
			}
		}
		if !now.empty() {
			left = append(left, now)
		}
	}
	return left, nil
}

func (f *Factory) offeredExceptions() (list []keptException) {
	left, err := f.exceptionsLeft()
	if err != nil {
		f.tell("what ran under an exception here is not told: " + err.Error())
	}
	for _, k := range left {
		if len(k.Ran) > atATime {
			k.Ran, k.Ended = k.Ran[:atATime], nil
		}
		list = append(list, k)
	}
	return list
}

func (f *Factory) ExceptionsGiven() ([]byte, error) {
	left, err := f.exceptionsLeft()
	if err != nil || len(left) == 0 {
		return nil, err
	}
	return json.Marshal(left)
}

func (f *Factory) TakeExceptions(from Carried) error {
	if len(from.Text) == 0 {
		return nil
	}
	var list []keptException
	if err := json.Unmarshal(from.Text, &list); err != nil {
		return engine.Refusal("what ran under an exception on the machine that asks cannot be read: " + err.Error())
	}
	return f.takeExceptions(list, from.Hosts, from.Head, from.Host, from.Account)
}

func (f *Factory) exceptionsOf(hosts []cloud.Host, head cloud.Head) (faults error) {
	for _, h := range hosts {
		var said struct {
			Exceptions []keptException `json:"exceptions"`
		}
		if !h.This && json.Unmarshal(h.Offer, &said) == nil {
			faults = errors.Join(faults, f.takeExceptions(said.Exceptions, hosts, head, h.ID, h.Principal))
		}
	}
	return errors.Join(faults, f.carryExceptions())
}

func (f *Factory) takeExceptions(list []keptException, hosts []cloud.Host, head cloud.Head, host int64, account string) (faults error) {
	who := func(act, mark string, k keptActor) (engine.Actor, error) {
		if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == host }); i >= 0 && hosts[i].ForWork {
			return engine.Actor{}, engine.Refusal("the machine that asks is signed in for work only")
		}
		if err := mayOrder(hosts, host, act, nil, f.contributes); err != nil {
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

func (f *Factory) carryExceptions() (faults error) {
	kept, err := f.keptExceptions()
	if err != nil || len(kept) == 0 {
		return err
	}
	for _, k := range kept {
		faults = errors.Join(faults, f.carryException(k, func(_, mark string, k keptActor) (engine.Actor, error) {
			by := k.Actor
			by.SignedIn, by.Act = k.SignedIn, mark
			return by, nil
		}, ""))
	}
	_, err = f.exceptionsLeft()
	return errors.Join(faults, err)
}

func (f *Factory) carryException(k keptException, who func(act, mark string, by keptActor) (engine.Actor, error), place string) error {
	all, err := f.recordedExceptions(math.MaxInt64)
	if err != nil {
		return err
	}
	k = k.without(all, func(mark string) bool { return f.Book.Did(refusedMark + mark) })
	if o := k.Begun; o != nil {
		by, err := who(ExceptionBegin, k.ID, o.For)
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
		by := satelle
		by.Place = place
		r.Command = veil(r.Command)
		err := f.Book.RanUnderException(k.ID, []engine.OwnedRun{r}, by)
		if err := f.exceptionTaken(k.ID, r.Mark, fmt.Sprintf("%s, which ran on %s at %s under exception %s", r.Command, r.Machine, r.At.Format(time.RFC3339), k.ID), place, err); err != nil {
			return err
		}
	}
	if e := k.Ended; e != nil {
		by, err := who(ExceptionEnd, e.Mark, e.For)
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
	by := satelle
	by.Act = refusedMark + mark
	err = f.Book.Note(OpNotTaken, about, notTaken{Item: about, Host: cmp.Or(place, f.role.name(f.role.this())), Event: mark, Reason: veil(what) + " was kept on a machine, and is refused: " + refused.Error()}, by)
	if errors.Is(err, engine.ErrDone) {
		return nil
	}
	return err
}

func (s *Store) exceptions(to uint64) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events WHERE json_extract(event, '$.Operation') >= 'exception.' AND json_extract(event, '$.Operation') < 'exception/' AND sequence <= ? ORDER BY sequence", int64(to))
}
