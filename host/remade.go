package host

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) TellRemade(log, tell func(string)) {
	unless := func(err error) {
		if !errors.Is(err, os.ErrNotExist) {
			tell("why a command made the state again cannot be read: " + err.Error())
		}
	}
	dir := f.Runtime(factory.RemadeFolder)
	waiting, err := os.ReadDir(dir)
	if err != nil {
		unless(err)
		return
	}
	for _, file := range waiting {
		path := filepath.Join(dir, file.Name())
		if filepath.Ext(path) != factory.RemadeEnd {
			continue
		}
		line, err := os.ReadFile(path)
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			unless(err)
			continue
		}
		log(string(line))
	}
}
