package work

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const OpRefused = "host.refused"

func (f *Factory) May(ctx context.Context, by factory.Caller, act string) error {
	err := factory.MayAct(by, act)
	if err != nil && by.Inside != "" && slices.Contains([]string{"trial", "adopt", "move", "apply"}, act) {
		return f.Refused(ctx, by, act, err)
	}
	return err
}

func (f *Factory) UnknownKey(ctx context.Context, by factory.Caller, act string, err error) error {
	var key engine.UnknownKey
	if !errors.As(err, &key) {
		return err
	}
	return f.Refused(ctx, by, act, err)
}

func (f *Factory) Refused(ctx context.Context, by factory.Caller, act string, cause error) error {
	if _, err := f.Source(); err != nil {
		return cause
	}
	r := factory.RefusedAct{ID: factory.NewUUID(), By: by.Name, Kind: by.Kind, Act: act, Item: by.Item, Reason: factory.Short(cause.Error()), SignedIn: by.SignedIn}
	if by.SignedIn != "" {
		r.ID = by.Act
	}
	if f.MayChange(ctx, act) == nil {
		return errors.Join(cause, f.noteRefused(r, ""))
	}
	err := os.MkdirAll(f.Runtime("refused"), 0o700)
	if err == nil {
		var data []byte
		if data, err = json.Marshal(r); err == nil {
			err = factory.WriteSynced(f.Runtime("refused", r.ID+".json"), data)
		}
	}
	return errors.Join(cause, err)
}

func (f *Factory) noteRefused(r factory.RefusedAct, place string) error {
	if _, err := f.Item(r.Item); err != nil {
		r.Item = ""
	}
	by := engine.Actor{Name: r.By, Kind: r.Kind, Act: r.ID, Place: place, SignedIn: r.SignedIn}
	if place != "" && r.Kind == ledger.KindPerson {
		by.Name, by.Kind = factory.Satelle.Name, factory.Satelle.Kind
	}
	err := f.Book.Note(OpRefused, r.Item, factory.RefusedAct{By: r.By, Act: r.Act, Reason: factory.Veil(r.Reason)}, by)
	if errors.Is(err, engine.ErrDone) {
		return nil
	}
	return err
}

func (f *Factory) NoteRefusals(hosts []cloud.Host) error {
	for _, h := range hosts {
		var said struct {
			Refused []factory.RefusedAct `json:"refused"`
		}
		if json.Unmarshal(h.Offer, &said) != nil {
			continue
		}
		if h.This {
			var err error
			if said.Refused, err = f.Refusals(); err != nil {
				f.Say(factory.RefusalsUnread + err.Error())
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
