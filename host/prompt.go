package host

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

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
