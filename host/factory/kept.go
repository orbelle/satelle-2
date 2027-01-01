package factory

import (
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

type KeptStory struct {
	Act    string
	ID     string
	Story  engine.Created
	By     engine.Actor
	At     time.Time
	Worded uint64 `json:",omitempty"`
	Mark   string

	Replaced []string `json:",omitempty"`
}

func (k KeptStory) Holds(order string) bool {
	return k.Mark == order || slices.Contains(k.Replaced, order)
}

func (k KeptStory) What() string {
	switch k.Act {
	case cloud.ActNew:
		return "the new story"
	case cloud.ActRequest:
		return "the new request"
	}
	return "the new words of the story"
}

func (f *Factory) KeptFile(id string) string { return f.Runtime("kept", filepath.Base(id)+".json") }

func (f *Factory) Locked(dir string, do func() error) error {
	if err := os.MkdirAll(f.Runtime(dir), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(f.Runtime(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return do()
}

func (f *Factory) KeptStories() (list []KeptStory, err error) {
	files, err := filepath.Glob(f.Runtime("kept", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var k KeptStory
		if err == nil {
			err = json.Unmarshal(data, &k)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		list = append(list, k)
	}
	slices.SortStableFunc(list, func(a, b KeptStory) int { return a.At.Compare(b.At) })
	return list, nil
}
