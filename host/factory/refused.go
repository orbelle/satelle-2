package factory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const atATime = 20

type RefusedAct struct {
	ID       string `json:",omitempty"`
	By       string
	Kind     string `json:",omitempty"`
	Act      string
	Item     string `json:",omitempty"`
	Reason   string
	SignedIn string `json:",omitempty"`
}

func (f *Factory) Refusals() []RefusedAct {
	return unnoted(f, "refused", func(RefusedAct) bool { return true })
}

func unnoted[T any](f *Factory, kind string, stands func(T) bool) (found []T) {
	files, _ := filepath.Glob(f.Runtime(kind, "*.json"))
	for _, file := range files {
		if f.Book.Did(strings.TrimSuffix(filepath.Base(file), ".json")) {
			os.Remove(file)
			continue
		}
		var one T
		if data, err := os.ReadFile(file); err != nil || json.Unmarshal(data, &one) != nil || len(found) == atATime {
			continue
		}
		if !stands(one) {
			os.Remove(file)
			continue
		}
		found = append(found, one)
	}
	return found
}
