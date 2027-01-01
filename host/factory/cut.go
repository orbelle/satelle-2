package factory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	CutFolder = "cut"
	OfNote    = ".json"
)

type notLeading struct{ error }

func (n notLeading) Unwrap() error { return n.error }

type Cut struct {
	Item   string `json:"item"`
	Event  uint64 `json:"event"`
	Reason string `json:"reason"`
}

func (c Cut) Of(a engine.Action) bool { return a.Prime && a.Item == c.Item && a.Event() == c.Event }

func (f *Factory) MarkOf(run string) string { return f.Runtime(CutFolder, filepath.Base(run)) }

func (f *Factory) marks(by Caller, refused error) error {
	if by.run == "" || !errors.As(refused, new(notLeading)) && (by.Wish == 0 || !errors.As(refused, new(Away))) {
		return refused
	}
	err := os.MkdirAll(f.Runtime(CutFolder), 0o700)
	if err == nil {
		err = WriteSynced(f.MarkOf(by.run), []byte(Short(refused.Error())))
	}
	return errors.Join(refused, err)
}

func (f *Factory) Cuts() (list []Cut) {
	files, _ := filepath.Glob(f.Runtime(CutFolder, "*"+OfNote))
	for _, file := range files {
		var c Cut
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &c) == nil {
			list = append(list, c)
		}
	}
	return list
}
