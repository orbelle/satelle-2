package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./replica/testdata/genledger OUT.json.gz")
		os.Exit(2)
	}
	if err := generate(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(out string) error {
	f, err := factory.InitOwnedIn(factory.NewCachedLedger(storetest.NewMemStore()), "sized", factory.Owner{Name: "bob"})
	if err != nil {
		return err
	}
	f.Dir, err = os.MkdirTemp("", "genledger-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(f.Dir)
	busy, err := f.NewStory("bob", factory.StoryFile{Title: "busy", Body: "## Intent\nmoves often"})
	if err != nil {
		return err
	}
	why := strings.Repeat("the story waits on its gate; ", 18)
	for range 3110 {
		if err := f.Park("bob", busy.ID, why); err != nil {
			return err
		}
		if err := f.Unpark("bob", busy.ID, why); err != nil {
			return err
		}
	}
	body := strings.Repeat("A story body as long as this factory's. ", 70)
	for i := range 176 {
		if _, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("story %d", i), Body: "## Intent\n" + body}); err != nil {
			return err
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	events, err := json.Marshal(s.Events)
	if err != nil {
		return err
	}
	fold := *s
	fold.Events = nil
	sealed, err := json.Marshal(fold)
	if err != nil {
		return err
	}
	dir := filepath.Join(f.Dir, "file")
	if err := factory.NewFileStore(dir).Commit(factory.Head{}, s.Events, &fold); err != nil {
		return err
	}
	state, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return err
	}
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	z, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := z.Write(state); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	fmt.Printf("%d events, %d bytes of events, a fold of %d bytes, state.json %d bytes\n", s.Sequence, len(events), len(sealed), len(state))
	return w.Close()
}
