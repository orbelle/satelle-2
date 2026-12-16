// Package observe folds runs and classifications from a verified event stream.
package observe

import (
	"encoding/json"

	"github.com/orbelle/satelle/v2/factory"
)

type Group struct {
	Gate     string    `json:"gate,omitempty"`
	Harness  string    `json:"harness,omitempty"`
	Rule     string    `json:"rule,omitempty"`
	Runs     []Run     `json:"runs"`
	Refusals []Refusal `json:"would_refuse"`
}

type Run struct {
	Event   uint64 `json:"event"`
	Subject string `json:"subject"`
	Result  string `json:"result"`
}

type Refusal struct {
	Event    uint64          `json:"event"`
	Subject  string          `json:"subject"`
	Class    string          `json:"class"`
	Action   string          `json:"action"`
	Return   string          `json:"return,omitempty"`
	Evidence json.RawMessage `json:"evidence"`
}

// Report keeps first-seen order, separating each harness's evidence. A gate
// result is the run, not its additional would_refuse. For hooks a refusal
// itself records the attempted check, including on older ledgers.
func Report(events []factory.Event, subject string) []*Group {
	type key struct{ Gate, Harness, Rule string }
	groups := map[key]*Group{}
	out := []*Group{}
	group := func(k key) *Group {
		if groups[k] == nil {
			groups[k] = &Group{Gate: k.Gate, Harness: k.Harness, Rule: k.Rule, Runs: []Run{}, Refusals: []Refusal{}}
			out = append(out, groups[k])
		}
		return groups[k]
	}
	classes := map[uint64]string{}
	for _, e := range events {
		if e.Operation == factory.OpClassify {
			var c factory.Classification
			if json.Unmarshal([]byte(e.Evidence), &c) == nil {
				classes[c.Event] = c.Class
			}
		}
	}
	for _, e := range events {
		if subject != "" && subject != e.Subject {
			continue
		}
		switch e.Operation {
		case factory.OpGateResult, factory.OpHookRun, factory.OpWouldRefuse, factory.OpRefused:
		default:
			continue
		}
		var d struct {
			Gate, Harness, Rule, Result, Action, Return string
			Checks                                      []string
		}
		if json.Unmarshal([]byte(e.Evidence), &d) != nil {
			continue
		}
		if d.Gate != "" {
			if e.Operation == factory.OpGateResult {
				g := group(key{Gate: d.Gate})
				g.Runs = append(g.Runs, Run{e.Sequence, e.Subject, d.Result})
			}
		} else {
			for _, rule := range d.Checks {
				if rule != d.Rule {
					g := group(key{Harness: d.Harness, Rule: rule})
					g.Runs = append(g.Runs, Run{e.Sequence, e.Subject, "pass"})
				}
			}
			if d.Rule != "" {
				result := "pass"
				switch e.Operation {
				case factory.OpWouldRefuse:
					result = "reject"
				case factory.OpRefused:
					result = "refused" // an enforce refusal: a run, not observe evidence to classify
				}
				g := group(key{Harness: d.Harness, Rule: d.Rule})
				g.Runs = append(g.Runs, Run{e.Sequence, e.Subject, result})
			}
		}
		if e.Operation != factory.OpWouldRefuse {
			continue
		}
		class := classes[e.Sequence]
		if class == "" {
			class = "unclassified"
		}
		if d.Action == "" {
			d.Action = "refuse"
		}
		g := group(key{d.Gate, d.Harness, d.Rule})
		g.Refusals = append(g.Refusals, Refusal{e.Sequence, e.Subject, class, d.Action, d.Return, json.RawMessage(e.Evidence)})
	}
	return out
}
