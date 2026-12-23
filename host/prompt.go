package host

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var words = regexp.MustCompile(`\w+`)

type fact struct{ name, value string }

func prompt(skill string, it engine.Item, evidence []string, facts []fact) string {
	var b strings.Builder
	if skill != "" {
		fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(skill))
	}
	if it.Title != "" || it.Text != "" {
		fmt.Fprintf(&b, "# %s\n\n%s\n\n", it.Title, strings.TrimSpace(it.Text))
	}
	if len(evidence) != 0 {
		b.WriteString("# Evidence\n\n")
		for _, e := range evidence {
			fmt.Fprintf(&b, "- %s\n", strings.ReplaceAll(strings.TrimSpace(e), "\n", "\n  "))
		}
		b.WriteString("\n")
	}
	b.WriteString("# Facts\n\n")
	for _, f := range facts {
		if f.value != "" {
			fmt.Fprintf(&b, "- %s: %s\n", f.name, f.value)
		}
	}
	return b.String()
}

func indented(text string) string {
	return strings.ReplaceAll(strings.TrimSpace(veil(text)), "\n", "\n  ")
}

func named(reason string, state engine.State, events []ledger.Event) ([]fact, error) {
	tasks := map[string]string{}
	for _, e := range events {
		if e.Operation != engine.OpCreated {
			continue
		}
		var c engine.Created
		if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
			return nil, err
		}
		for _, carried := range c.Carries {
			tasks[carried.Item] = e.Subject
		}
	}
	var facts []fact
	seen := map[string]bool{}
	for _, id := range words.FindAllString(reason, -1) {
		it := state.Items[id]
		if it == nil || seen[id] {
			continue
		}
		seen[id] = true
		last := "not moved yet"
		if it.Last.To != "" {
			last = fmt.Sprintf("last moved from %s to %s: %s", it.Last.Step, it.Last.To, it.Last.Reason)
		}
		facts = append(facts, fact{"named in the reason", indented(fmt.Sprintf("%s, %s; at step %s; carried by %s; %s",
			id, it.Title, it.Step, cmp.Or(tasks[id], "no task"), last))})
	}
	return facts, nil
}

func looked(a engine.Action, flow engine.Workflow, state engine.State) []fact {
	facts := []fact{{"judged against", a.Code}}
	list := func(name string, ids []string) {
		for _, id := range ids {
			if it := state.Items[id]; it != nil {
				facts = append(facts, fact{name, indented(fmt.Sprintf("%s, %s; at step %s", id, it.Title, it.Step))})
			}
		}
	}
	list("finished since it was raised or last looked at", a.Look.Finished)
	list("waits beside it", a.Look.Beside)
	list("waits for this story, and is named in the reason of an answer that ends it", a.Look.Dependents)
	for _, word := range slices.Sorted(maps.Keys(a.Look.To)) {
		to := a.Look.To[word]
		says := "the story goes to " + to
		switch {
		case to == flow.Place():
			says = "the story stays at " + to
		case flow.Steps[to].End:
			says = "the story ends at " + to
		}
		facts = append(facts, fact{"answer " + word, says})
	}
	return facts
}

func skillText(dir, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	data, err := os.ReadFile(skillIn(dir, name))
	return string(data), err
}

func evidence(events []ledger.Event, id string, returned []string) ([]string, error) {
	type spot struct {
		step, gate string
		part       int
	}
	said := map[spot]string{}
	var order []spot
	for _, e := range events {
		if e.Subject != id || e.Operation != engine.OpFinished {
			continue
		}
		var r engine.Result
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			return nil, err
		}
		at := spot{e.Station, r.Gate, r.Part}
		if _, ok := said[at]; !ok {
			order = append(order, at)
		}
		what := "step " + e.Station
		if r.Gate != "" {
			what += ", gate " + r.Gate
		}
		said[at] = fmt.Sprintf("%s %s on revision %s: %s", what, r.Verdict, r.Revision, r.Reason)
	}
	var out []string
	for _, reason := range returned {
		out = append(out, "the last move: "+reason)
	}
	for _, at := range order {
		out = append(out, said[at])
	}
	return out, nil
}
