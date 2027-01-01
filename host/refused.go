package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpRefused = "host.refused"
	atATime   = 20

	refusalsUnread = "a refusal that is kept here is not told: "
)

type refusedAct struct {
	ID       string `json:",omitempty"`
	By       string
	Kind     string `json:",omitempty"`
	Act      string
	Item     string `json:",omitempty"`
	Reason   string
	SignedIn string `json:",omitempty"`
}

func (f *Factory) May(ctx context.Context, by Caller, act string) error {
	err := MayAct(by, act)
	if err != nil && by.Inside != "" && slices.Contains([]string{"trial", "adopt", "move", "apply"}, act) {
		return f.Refused(ctx, by, act, err)
	}
	return err
}

func (f *Factory) UnknownKey(ctx context.Context, by Caller, act string, err error) error {
	var key engine.UnknownKey
	if !errors.As(err, &key) {
		return err
	}
	return f.Refused(ctx, by, act, err)
}

func (f *Factory) Refused(ctx context.Context, by Caller, act string, cause error) error {
	if _, err := f.source(); err != nil {
		return cause
	}
	r := refusedAct{newUUID(), by.Name, by.Kind, act, by.Item, short(cause.Error()), by.SignedIn}
	if by.SignedIn != "" {
		r.ID = by.Act
	}
	if f.MayChange(ctx, act) == nil {
		return errors.Join(cause, f.noteRefused(r, ""))
	}
	err := os.MkdirAll(f.runtime("refused"), 0o700)
	if err == nil {
		var data []byte
		if data, err = json.Marshal(r); err == nil {
			err = writeSynced(f.runtime("refused", r.ID+".json"), data)
		}
	}
	return errors.Join(cause, err)
}

func (f *Factory) noteRefused(r refusedAct, place string) error {
	if _, err := f.item(r.Item); err != nil {
		r.Item = ""
	}
	by := engine.Actor{Name: r.By, Kind: r.Kind, Act: r.ID, Place: place, SignedIn: r.SignedIn}
	if place != "" && r.Kind == ledger.KindPerson {
		by.Name, by.Kind = satelle.Name, satelle.Kind
	}
	err := f.Book.Note(OpRefused, r.Item, refusedAct{By: r.By, Act: r.Act, Reason: veil(r.Reason)}, by)
	if errors.Is(err, engine.ErrDone) {
		return nil
	}
	return err
}

func (f *Factory) refusals() ([]refusedAct, error) {
	return unnoted(f, "refused", func(refusedAct) bool { return true })
}

func unnoted[T any](f *Factory, kind string, stands func(T) bool) (found []T, unread error) {
	files, unread := filepath.Glob(f.runtime(kind, "*.json"))
	for _, file := range files {
		if f.Book.Did(strings.TrimSuffix(filepath.Base(file), ".json")) {
			os.Remove(file)
			continue
		}
		if len(found) == atATime {
			continue
		}
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var one T
		if err == nil {
			err = json.Unmarshal(data, &one)
		}
		if err != nil {
			unread = errors.Join(unread, fmt.Errorf("%s: %w", file, err))
			continue
		}
		if !stands(one) {
			os.Remove(file)
			continue
		}
		found = append(found, one)
	}
	return found, unread
}

func (f *Factory) noteRefusals(hosts []cloud.Host) error {
	for _, h := range hosts {
		var said struct {
			Refused []refusedAct `json:"refused"`
		}
		if json.Unmarshal(h.Offer, &said) != nil {
			continue
		}
		if h.This {
			var err error
			if said.Refused, err = f.refusals(); err != nil {
				f.tell(refusalsUnread + err.Error())
			}
		}
		for _, r := range said.Refused {
			if r.ID == "" || f.Book.Did(r.ID) {
				continue
			}
			var refused engine.Refusal
			if err := f.noteRefused(r, cloud.NameOf(hosts, h.ID)); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}
