package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	atATime = 20

	RefusalsUnread = "a refusal that is kept here is not told: "
)

type RefusedAct struct {
	ID       string `json:",omitempty"`
	By       string
	Kind     string `json:",omitempty"`
	Act      string
	Item     string `json:",omitempty"`
	Reason   string
	SignedIn string `json:",omitempty"`
}

func (f *Factory) Refusals() ([]RefusedAct, error) {
	return unnoted(f, "refused", func(RefusedAct) bool { return true })
}

func unnoted[T any](f *Factory, kind string, stands func(T) bool) (found []T, unread error) {
	files, unread := filepath.Glob(f.Runtime(kind, "*.json"))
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
