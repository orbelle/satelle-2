package help

import (
	"os"
	"strings"
	"testing"
)

func TestAC6HelpCommandsAndSpec97SayAContainedSessionsPushIsPerformedByTheDriver(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	topic, ok := Lookup("commands")
	if !ok {
		t.Fatal("no commands topic")
	}
	b, err := os.ReadFile("../docs/SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	_, spec, _ := strings.Cut(string(b), "### 9.7 ")
	spec, _, _ = strings.Cut(spec, "\n## ")
	for where, body := range map[string]string{"satelle help commands": topic.Body, "docs/SPEC.md 9.7": spec} {
		body = flat(body)
		for _, want := range []string{"A contained session's push is performed by the driver", "SATELLE_PUSH=driver", "plain push"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", where, want)
			}
		}
	}
}
