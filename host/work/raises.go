package work

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	raiseFolder = "raise"
	joinFile    = "join"
)

func (f *Factory) writtenStories(scratch string) (*engine.Given, error) {
	files, err := os.ReadDir(filepath.Join(scratch, raiseFolder))
	if err != nil {
		return nil, err
	}
	var stories []factory.Story
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".toml") {
			continue
		}
		var s factory.Story
		if err := factory.Decode(filepath.Join(scratch, raiseFolder, file.Name()), &s); err != nil {
			return nil, err
		}
		stories = append(stories, s)
	}
	open, err := os.ReadFile(filepath.Join(scratch, joinFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return f.Raising(stories, strings.Fields(string(open)))
}

func (f *Factory) StoriesOf(it engine.Item) (all []engine.Linked) {
	f.Book.View(func(_ engine.Applied, state engine.State) { all = state.Linked(it.Stories) })
	return all
}
