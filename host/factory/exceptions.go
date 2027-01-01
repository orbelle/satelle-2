package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ExceptionBegin = "exception begin"
	ExceptionEnd   = "exception end"

	ExceptionsFolder = "exceptions"
	RefusedMark      = "refused "
)

type KeptActor struct {
	engine.Actor
	SignedIn string `json:",omitempty"`
}

type KeptOpening struct {
	engine.NewException
	For KeptActor
}

type KeptEnd struct {
	engine.ExceptionEnded
	For KeptActor
}

type KeptException struct {
	ID    string
	Begun *KeptOpening      `json:",omitempty"`
	Ran   []engine.OwnedRun `json:",omitempty"`
	Ended *KeptEnd          `json:",omitempty"`
}

func (k KeptException) empty() bool { return k.Begun == nil && len(k.Ran) == 0 && k.Ended == nil }

func (k KeptException) Without(all []engine.Exception, refused func(mark string) bool) KeptException {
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

func (f *Factory) ExceptionFile(id string) string {
	return f.Runtime(ExceptionsFolder, filepath.Base(id)+".json")
}

func (f *Factory) KeptExceptions() (list []KeptException, err error) {
	files, err := filepath.Glob(f.Runtime(ExceptionsFolder, "*.json"))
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

func (f *Factory) keptException(id string) (k KeptException, err error) {
	file := f.ExceptionFile(id)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return KeptException{ID: id}, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &k)
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", file, err)
	}
	return k, err
}

func (f *Factory) KeepsException(id string, change func(k *KeptException)) error {
	return f.Locked(ExceptionsFolder, func() error {
		k, err := f.keptException(id)
		if err != nil {
			return err
		}
		if change(&k); k.empty() {
			if err := os.Remove(f.ExceptionFile(id)); !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		data, err := json.Marshal(k)
		if err != nil {
			return err
		}
		return WriteSynced(f.ExceptionFile(id), data)
	})
}

func (f *Factory) RecordedExceptions(to uint64) ([]engine.Exception, error) {
	events, err := f.Store.exceptions(to)
	if err != nil {
		return nil, err
	}
	return engine.ExceptionsBy(events)
}

func (f *Factory) Exceptions() ([]engine.Exception, error) {
	all, err := f.RecordedExceptions(math.MaxInt64)
	if err != nil {
		return nil, err
	}
	kept, err := f.KeptExceptions()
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
		x.Ran = append(slices.Clone(x.Ran), k.Without([]engine.Exception{*x}, func(string) bool { return false }).Ran...)
		if x.Ended == nil && k.Ended != nil {
			end := k.Ended.ExceptionEnded
			end.By = k.Ended.For.Name
			x.Ended = &end
		}
	}
	return all, err
}

func (f *Factory) RanUnder(id, command string) error {
	machine, _ := os.Hostname()
	return f.KeepsException(id, func(k *KeptException) {
		k.Ran = append(k.Ran, engine.OwnedRun{Mark: NewUUID(), Command: command, At: time.Now().UTC(), Machine: machine})
	})
}

func (f *Factory) ExceptionsLeft() ([]KeptException, error) {
	kept, err := f.KeptExceptions()
	if err != nil || len(kept) == 0 {
		return nil, err
	}
	j, err := f.Membership()
	if err != nil {
		return nil, err
	}
	sent := uint64(math.MaxInt64)
	if j != nil {
		sent = j.Sent
	}
	all, err := f.RecordedExceptions(sent)
	if err != nil {
		return nil, err
	}
	refused := func(mark string) bool {
		_, at, made, err := f.Book.Made(RefusedMark + mark)
		return made && err == nil && at <= sent
	}
	var left []KeptException
	for _, k := range kept {
		now := k.Without(all, refused)
		if len(now.Ran) != len(k.Ran) || (now.Begun == nil) != (k.Begun == nil) || (now.Ended == nil) != (k.Ended == nil) {
			if err := f.KeepsException(k.ID, func(k *KeptException) { *k = k.Without(all, refused); now = *k }); err != nil {
				return nil, err
			}
		}
		if !now.empty() {
			left = append(left, now)
		}
	}
	return left, nil
}

func (f *Factory) offeredExceptions() (list []KeptException) {
	left, err := f.ExceptionsLeft()
	if err != nil {
		f.Say("what ran under an exception here is not told: " + err.Error())
	}
	for _, k := range left {
		if len(k.Ran) > atATime {
			k.Ran, k.Ended = k.Ran[:atATime], nil
		}
		list = append(list, k)
	}
	return list
}

func (s *Store) exceptions(to uint64) ([]ledger.Event, error) {
	return s.query("SELECT event FROM events WHERE json_extract(event, '$.Operation') >= 'exception.' AND json_extract(event, '$.Operation') < 'exception/' AND sequence <= ? ORDER BY sequence", int64(to))
}
