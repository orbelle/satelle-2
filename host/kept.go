package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type Away struct{ Since time.Time }

func (a Away) Error() string {
	return "the server has not answered since " + a.Since.Local().Format(time.DateTime)
}

type keptStory struct {
	Act    string
	ID     string
	Story  engine.Created
	By     engine.Actor
	At     time.Time
	Worded uint64 `json:",omitempty"`
	Mark   string
}

func (k keptStory) what() string {
	if k.Act == cloud.ActNew {
		return "the new story"
	}
	return "the new words of the story"
}

func (f *Factory) keptFile(id string) string { return f.runtime("kept", filepath.Base(id)+".json") }

func (f *Factory) keeping(do func() error) error {
	if err := os.MkdirAll(f.runtime("kept"), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(f.runtime("kept", "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return do()
}

func (f *Factory) keptStories() (list []keptStory, err error) {
	files, err := filepath.Glob(f.runtime("kept", "*.json"))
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
	k.At, k.Mark = time.Now(), newUUID()
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return writeSynced(f.keptFile(k.ID), data)
}

func (f *Factory) KeepStory(ctx context.Context, file string, by engine.Actor) (id string, err error) {
	story, err := f.readStory(ctx, file)
	if err != nil {
		return "", err
	}
	err = f.keeping(func() error {
		if id, err = f.NewID("sto"); err != nil {
			return err
		}
		return f.keep(keptStory{Act: cloud.ActNew, ID: id, Story: story, By: by})
	})
	return id, err
}

func (f *Factory) KeepWords(ctx context.Context, id, file string, by engine.Actor) error {
	story, err := f.readStory(ctx, file)
	if err != nil {
		return err
	}
	return f.keeping(func() error {
		if err := f.Book.Follow(); err != nil {
			return err
		}
		it, unknown := f.item(id)
		if unknown == nil {
			return f.keep(keptStory{Act: cloud.ActChange, ID: id, Story: story, By: by, Worded: it.Worded})
		}
		list, err := f.keptStories()
		i := slices.IndexFunc(list, func(k keptStory) bool { return k.ID == id })
		if err != nil || i < 0 {
			return errors.Join(unknown, err)
		}
		return f.keep(keptStory{Act: cloud.ActNew, ID: id, Story: story, By: by})
	})
}

func (f *Factory) carryOutKept() error {
	if list, err := f.keptStories(); err != nil || len(list) == 0 {
		return err
	}
	return f.keeping(func() error {
		list, err := f.keptStories()
		if err != nil {
			return err
		}
		for _, k := range list {
			by := k.By
			by.Act = k.Mark
			if k.Act == cloud.ActNew {
				err = f.Book.Create(k.ID, k.Story, by)
			} else {
				err = f.Book.RewordSince(k.ID, k.Worded, k.Story, by)
			}
			var refused engine.Refusal
			if errors.As(err, &refused) {
				err = f.notKept(k, refused)
			}
			if err != nil && !errors.Is(err, engine.ErrDone) {
				return err
			}
			if err := os.Remove(f.keptFile(k.ID)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (f *Factory) notKept(k keptStory, refused engine.Refusal) error {
	about, step := "", ""
	if it, err := f.item(k.ID); err == nil {
		about, step = it.ID, it.Step
	}
	by := satelle
	by.Act = k.Mark
	return f.Book.Note(OpNotTaken, about, notTaken{Item: k.ID, Step: step, Host: f.role.name(f.role.this()), Event: k.Mark,
		Reason: fmt.Sprintf("%s was kept while the server was away, and is refused: %s", k.what(), refused)}, by)
}
