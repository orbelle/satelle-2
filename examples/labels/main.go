// Command labels is a small, deterministic station adapter and independent
// checker for the disposable two-language example. It is not a general agent.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func main() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		panic(err)
	}
	var check factory.RunInput
	if err := json.Unmarshal(data, &check); err != nil {
		panic(err)
	}
	var output any
	if check.Kind != "" {
		output = verify(check)
	} else {
		var item factory.Item
		if err := json.Unmarshal(data, &item); err != nil {
			panic(err)
		}
		output = station(item)
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		panic(err)
	}
}

func station(item factory.Item) factory.Command {
	c := factory.Command{Op: "advance"}
	name := item.ID + ".txt"
	switch item.Station {
	case "plan":
		c.Fields = map[string]string{"plan": "Write one line to " + name}
	case "code":
		c.Files = map[string]string{name: item.Fields["label"] + "\n"}
	case "unit":
		line := item.Files[name]
		c.Fields = map[string]string{"result": "fail"}
		c.Evidence = "expected one nonblank newline-terminated label: " + name
		if strings.TrimSpace(line) != "" && strings.Count(line, "\n") == 1 && strings.HasSuffix(line, "\n") {
			c.Fields["result"] = "pass"
			c.Evidence = "one label with final newline at " + item.Revision
		}
	case "propose":
		// The authority publishes the proposal from its own immutable inputs.
	case "approve":
		c.Revision = item.Revision
	default:
		return factory.Command{Op: "fault", Evidence: "unsupported label station " + item.Station}
	}
	return c
}

func verify(in factory.RunInput) factory.RunResult {
	var behaviors []string
	seen := map[string]bool{}
	for _, lang := range []string{"en", "fr"} {
		data, err := os.ReadFile(filepath.Join(in.Directory, "self", lang+".txt"))
		if err != nil || len(data) == 0 || seen[string(data)] {
			return factory.RunResult{Evidence: "missing, empty or duplicate label: " + lang}
		}
		seen[string(data)] = true
		if in.Kind == "objective" {
			want := map[string]string{"en": "Hello\n", "fr": "Bonjour\n"}
			if string(data) != want[lang] {
				return factory.RunResult{Evidence: fmt.Sprintf("incorrect %s greeting: %q", lang, data)}
			}
			behaviors = append(behaviors, lang)
		}
	}
	return factory.RunResult{Passed: true, Evidence: in.Kind + ": checked both published labels on " + in.ArtifactDigest, Behaviors: behaviors}
}
