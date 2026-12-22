package host

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
)

const (
	hidden       = "[hidden]"
	secretLength = 8
)

var secretName = regexp.MustCompile(`(?i)token|secret|key|passw|credential`)

func veil(text string) string {
	for _, s := range secrets() {
		text = strings.ReplaceAll(text, s, hidden)
	}
	return text
}

func veiled(err error) error {
	if err == nil || veil(err.Error()) == err.Error() {
		return err
	}
	return errors.New(veil(err.Error()))
}

func secrets() (all []string) {
	for _, e := range os.Environ() {
		name, value, _ := strings.Cut(e, "=")
		if len(value) < secretLength || !secretName.MatchString(name) {
			continue
		}
		quoted, _ := json.Marshal(value)
		all = append(all, value, string(quoted[1:len(quoted)-1]))
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= secretLength {
				all = append(all, line)
			}
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return all
}
