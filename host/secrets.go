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

func quoted(text string) string {
	data, _ := json.Marshal(text)
	return string(data[1 : len(data)-1])
}

func Veiled(err error) error {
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
		all = append(all, value, quoted(value))
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= secretLength {
				all = append(all, line, quoted(line))
			}
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return all
}
