package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	OpReplaced = "host.replaced"

	tooLate = "late "
)

type replaced struct{ Item, Reason string }

type keptStory struct {
	Act    string
	ID     string
	Story  engine.Created
	By     engine.Actor
	At     time.Time
	Worded uint64 `json:",omitempty"`
	Mark   string

	Replaced []string `json:",omitempty"`
}

func (k keptStory) holds(order string) bool {
	return k.Mark == order || slices.Contains(k.Replaced, order)
}

func (k keptStory) What() string {
	switch k.Act {
	case cloud.ActNew:
		return "the new story"
	case cloud.ActRequest:
		return "the new request"
	}
	return "the new words of the story"
}

func (f *Factory) Keeping(do func() error) error { return f.Locked("kept", do) }

func (f *Factory) KeptStories() (list []keptStory, err error) {
	files, err := filepath.Glob(f.Runtime("kept", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var k keptStory
		if err == nil {
			err = json.Unmarshal(data, &k)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		list = append(list, k)
	}
	slices.SortStableFunc(list, func(a, b keptStory) int { return a.At.Compare(b.At) })
	return list, nil
}

func (f *Factory) keep(k keptStory) error {
	k.At, k.Mark = time.Now(), cmp.Or(k.Mark, factory.NewUUID())
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return factory.WriteSynced(f.KeptFile(k.ID), data)
}

func (f *Factory) KeepStory(ctx context.Context, file string, by engine.Actor) (id string, err error) {
	story, err := f.ReadStory(ctx, file)
	if err != nil {
		return "", err
	}
	err = f.Keeping(func() error {
		if id, err = f.NewID("sto"); err != nil {
			return err
		}
		return f.keep(keptStory{Act: cloud.ActNew, ID: id, Story: story, By: by})
	})
	return id, err
}

func (f *Factory) KeepRequest(ctx context.Context, s factory.Story, code *cloud.Code, process bool, by engine.Actor) (id string, waits bool, err error) {
	if _, err := f.Config(ctx); err != nil {
		return "", false, err
	}
	story, err := s.Request(code, process)
	if err != nil {
		return "", false, err
	}
	err = f.Keeping(func() error {
		id, waits, err = f.keepRequest(story, by, "")
		return err
	})
	return id, waits, err
}

func (f *Factory) keepRequest(story engine.Created, by engine.Actor, mark string) (id string, waits bool, err error) {
	first, _, err := f.Book.Requested(story)
	if first != "" || err != nil {
		return first, false, err
	}
	list, err := f.KeptStories()
	if err != nil {
		return "", false, err
	}
	if i := slices.IndexFunc(list, func(k keptStory) bool { return k.Act == cloud.ActRequest && k.Story.Origin.Same(story.Origin) }); i >= 0 {
		if first := list[i]; story.Code != nil && (first.Story.Code == nil || *first.Story.Code != *story.Code) {
			return "", false, engine.Refusal(fmt.Sprintf("%s was raised from this before and waits for the server: hand the commit in for it when the server answers, with satelle hand-in %s", first.ID, first.ID))
		}
		return list[i].ID, true, nil
	}
	if id, err = f.NewID("sto"); err != nil {
		return "", false, err
	}
	return id, true, f.keep(keptStory{Act: cloud.ActRequest, ID: id, Story: story, By: by, Mark: mark})
}

func (f *Factory) KeepWords(ctx context.Context, id, file string, by engine.Actor) error {
	story, err := f.ReadStory(ctx, file)
	if err != nil {
		return err
	}
	return f.Keeping(func() error {
		if err := f.Book.Follow(); err != nil {
			return err
		}
		return f.keepWords(id, story, by, "")
	})
}

func (f *Factory) keepWords(id string, story engine.Created, by engine.Actor, mark string) error {
	list, err := f.KeptStories()
	if err != nil {
		return err
	}
	var before keptStory
	i := slices.IndexFunc(list, func(k keptStory) bool { return k.ID == id })
	if i >= 0 {
		before = list[i]
	}
	story.Origin, story.Code = before.Story.Origin.With(story.Origin), before.Story.Code
	k := keptStory{Act: before.Act, ID: id, Story: story, By: by, Mark: before.Mark, Replaced: before.Replaced}
	it, unknown := f.Item(id)
	also := mark
	switch {
	case unknown == nil:
		k.Act, k.Worded, k.Mark, also = cloud.ActChange, it.Said(), mark, before.Mark
	case i < 0:
		return unknown
	}
	if strings.HasPrefix(also, OrderOf) {
		k.Replaced = append(k.Replaced, also)
	}
	return f.keep(k)
}

func (f *Factory) KeepOrder(ctx context.Context, o cloud.Order) (id string, waits bool, err error) {
	c, err := f.Config(ctx)
	if err != nil {
		return "", false, err
	}
	var story engine.Created
	if o.What == cloud.ActRequest {
		story, err = factory.Story(*o.Story).Request(o.Code, o.Process)
	} else {
		story, err = factory.Story(*o.Story).Judged(c)
	}
	if err != nil {
		return "", false, err
	}
	err = f.Keeping(func() error {
		made, _, done, err := f.Ordered(o)
		if done || err != nil {
			id = made
			return err
		}
		waits = true
		list, err := f.KeptStories()
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(list, func(k keptStory) bool { return k.holds(o.ID) }); i >= 0 {
			id = list[i].ID
			return nil
		}
		if o.What == cloud.ActChange {
			id = o.About
			return f.keepWords(id, story, factory.Satelle, o.ID)
		}
		if o.What == cloud.ActRequest {
			id, waits, err = f.keepRequest(story, factory.Satelle, o.ID)
			return err
		}
		if id, err = f.NewID("sto"); err != nil {
			return err
		}
		return f.keep(keptStory{Act: cloud.ActNew, ID: id, Story: story, By: factory.Satelle, Mark: o.ID})
	})
	return id, waits && err == nil, err
}

func (f *Factory) CarryOutKept() error {
	if list, err := f.KeptStories(); err != nil || len(list) == 0 {
		return err
	}
	return f.Keeping(f.CarryKept)
}

func (f *Factory) CarryKept() error {
	list, err := f.KeptStories()
	if err != nil {
		return err
	}
	for _, k := range list {
		by := k.By
		by.Act = k.Mark
		made := k.ID
		switch k.Act {
		case cloud.ActNew:
			err = f.Book.Create(k.ID, k.Story, by)
		case cloud.ActRequest:
			made, _, err = f.Book.Request(k.ID, k.Story, by)
		default:
			err = f.Book.RewordSince(k.ID, k.Worded, k.Story, by)
		}
		if errors.Is(err, engine.ErrDone) && k.Act != cloud.ActChange {
			var unread error
			if made, _, _, unread = f.Book.Made(k.Mark); unread != nil {
				return unread
			}
		}
		if (err == nil || errors.Is(err, engine.ErrDone)) && made != k.ID {
			err = engine.Refusal("it was raised as " + made + " before")
		}
		var refused engine.Refusal
		done, late := true, false
		if errors.As(err, &refused) {
			done = false
			late, err = f.notKept(k, refused)
		}
		if err != nil && !errors.Is(err, engine.ErrDone) {
			return err
		}
		if done || late {
			if err := f.noteReplaced(k, late); err != nil {
				return err
			}
		}
		if err := os.Remove(f.KeptFile(k.ID)); err != nil {
			return err
		}
	}
	return nil
}

func (f *Factory) notKept(k keptStory, refused engine.Refusal) (late bool, err error) {
	about, step := "", ""
	by := factory.Satelle
	by.Act = "refused " + k.Mark
	if it, err := f.Item(k.ID); err == nil {
		about, step = it.ID, it.Step
		if late = k.Act == cloud.ActChange && it.Said() != k.Worded; late {
			by.Act = tooLate + k.Mark
		}
	}
	return late, f.Book.Note(factory.OpNotTaken, about, NotTaken{Item: k.ID, Step: step, Host: f.Role.Name(f.Role.This()), Event: k.Mark,
		Reason: fmt.Sprintf("%s was kept while the server was away, and is refused: %s", k.What(), refused)}, by)
}

func (f *Factory) noteReplaced(k keptStory, late bool) error {
	for _, order := range k.Replaced {
		if _, _, done, err := f.Book.Made(order); err != nil {
			return err
		} else if done {
			continue
		}
		by := factory.Satelle
		by.Act = order
		if late {
			by.Act = tooLate + order
		}
		err := f.Book.Note(OpReplaced, k.ID, replaced{k.ID, "later words took the place of these while the server was away"}, by)
		if err != nil && !errors.Is(err, engine.ErrDone) {
			return err
		}
	}
	return nil
}
