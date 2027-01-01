package factory

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const usual = "medium"

var (
	ofEffort   = regexp.MustCompile(`(?i)(\b|_|reasoning)effort\b`)
	unknownKey = regexp.MustCompile(`(?i)\b(unknown|unexpected|undefined|unrecogni[sz]ed) (option|flag|argument)s?\b[^-]{0,3}-|\bflag provided but not defined\b`)
)

func (a Agent) named() (model, level string) {
	at := strings.LastIndex(a.Model, "-")
	if at > 0 && slices.Contains(Adapters[a.Program].levels, a.Model[at+1:]) {
		return a.Model[:at], a.Model[at+1:]
	}
	return a.Model, ""
}

func (a Agent) asks() string {
	if _, level := a.named(); level != "" {
		return ""
	}
	return a.Effort
}

func (a Agent) instead() string {
	model, level := a.named()
	if level == "" {
		return ""
	}
	return fmt.Sprintf("model = %q with effort = %q", model, level)
}

func Levels(agents map[string]Agent) error {
	var faults []string
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		a, known := agents[name], Adapters[agents[name].Program].levels
		if _, level := a.named(); level != "" {
			faults = append(faults, fmt.Sprintf("%s: agents.%s.model is %q, which ends in the level %s: write %s", AgentsFile, name, a.Model, level, a.instead()))
		} else if !slices.Contains(known, a.Effort) {
			last := len(known) - 1
			faults = append(faults, fmt.Sprintf("%s: agents.%s.effort is %q, and %s takes %s or %s", AgentsFile, name, a.Effort, a.Program, strings.Join(known[:last], ", "), known[last]))
		}
	}
	if len(faults) != 0 {
		return errors.New(strings.Join(faults, "\n"))
	}
	return nil
}

func (a Agent) unlevelled(said string) string {
	if a.asks() == "" || !ofEffort.MatchString(said) || unknownKey.MatchString(said) {
		return said
	}
	return fmt.Sprintf("the model %s does not take the level %s: %s", a.Model, a.Effort, said)
}
