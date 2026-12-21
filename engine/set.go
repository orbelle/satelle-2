package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Set struct {
	Source    string
	Workflows map[string]Workflow
	Gates     map[string]Gate
	Queues    map[string]Queue
	Rules     Rules
	Depends   Depends
	Groups    []Group
}

type Workflow struct {
	Name   string
	Start  string
	Stuck  string
	Steps  map[string]Step
	Routes []Route
}

type Step struct {
	Agent    string
	Skill    string
	Command  string
	Person   string
	Writes   []string
	Commands []string
	Needs    []string
	Gates    [][]string
	Queue    string
	Pass     string
	Fail     string
	Stuck    string
	Hold     *Hold
	Limit    Duration
	When     When
	End      bool
	Park     bool
	Carried  string
}

type Hold struct {
	Rounds int
	To     string
}

type Route struct {
	From  []string
	To    string
	By    []string
	Gates [][]string
	When  When
}

type Gate struct {
	Command     string
	Review      string
	Agents      []string
	Combine     string
	OtherFamily bool `toml:"other_family"`
	Person      string
	Ask         string
	Answer      string
	Limit       Duration
	Carry       bool
	When        When
}

type Queue struct {
	Workflow string
	Start    string
	Min      int
	Max      int
	Wait     Duration
	AtOnce   int `toml:"at_once"`
}

type Rules struct {
	Default string
	Rule    []Rule
}

type Rule struct {
	Category string
	Tag      string
	Workflow string
}

type Depends struct {
	Tag   string
	MetBy []string `toml:"met_by"`
}

type Group struct {
	Name  string
	Steps []string
	Busy  int
	Over  int
}

type When struct {
	Category string
	Tag      string
	Paths    []string
}

const (
	Prior = "@prior"
	Any   = "*"

	carriedPass  = "pass"
	carriedFail  = "fail"
	carriedQueue = "queue"

	startAuto = "auto"

	combineAll      = "all"
	combineAny      = "any"
	combineMajority = "majority"
)

type Duration time.Duration

func (d *Duration) UnmarshalText(b []byte) error {
	s := string(b)
	var whole time.Duration
	if days, rest, ok := strings.Cut(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return fmt.Errorf("%q is not a length of time such as 90s, 15m or 5d", b)
		}
		whole, s = time.Duration(n)*24*time.Hour, rest
	}
	if s != "" {
		part, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("%q is not a length of time such as 90s, 15m or 5d", b)
		}
		whole += part
	}
	if whole < 0 {
		return fmt.Errorf("%q is less than nothing", b)
	}
	*d = Duration(whole)
	return nil
}

func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func (d Duration) String() string { return time.Duration(d).String() }

func (s *Set) Version() string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *Set) Choose(category string, tags []string) string {
	for _, r := range s.Rules.Rule {
		if (When{Category: r.Category, Tag: r.Tag}).unmet(category, tags, nil) == "" {
			return r.Workflow
		}
	}
	return s.Rules.Default
}

func (w When) unmet(category string, tags, paths []string) string {
	switch {
	case w.Category != "" && w.Category != category:
		return "when category = " + w.Category
	case w.Tag != "" && !slices.Contains(tags, w.Tag):
		return "when tag = " + w.Tag
	case len(w.Paths) != 0 && !touches(w.Paths, paths):
		return "when paths = " + strings.Join(w.Paths, ", ")
	}
	return ""
}

func touches(patterns, paths []string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		return slices.ContainsFunc(paths, func(p string) bool {
			return matches(strings.Split(pattern, "/"), strings.Split(p, "/"))
		})
	})
}

func matches(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := range len(name) + 1 {
			if matches(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	return err == nil && ok && matches(pattern[1:], name[1:])
}

func (w Workflow) covers(r Route, step string) bool {
	if slices.Contains(r.From, step) {
		return true
	}
	s := w.Steps[step]
	return slices.Contains(r.From, Any) && !s.End && !s.Park
}

func (s Step) works() bool { return s.Agent != "" || s.Command != "" || s.Person != "" }
