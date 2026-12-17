package help

import (
	"os"
	"strings"
	"testing"
)

func TestAC8RunStartAndReleaseStateNumberingPublishingAndUpdates(t *testing.T) {
	run, err := os.ReadFile("../docs/RUN.md")
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]string{"docs/RUN.md": string(run)}
	for _, name := range []string{"start", "release"} {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("no topic %s", name)
		}
		docs["help "+name] = topic.Body
	}
	numbering := []string{"MAJOR.MINOR", "first-parent commits on main since", "vMAJOR.MINOR.0", "-dev"}
	published := []string{"publish", "landed", "release.yml"}
	commands := []string{"satelle update --check", "satelle update --to", "satelle update --rollback", `update = "release"`}
	want := map[string][]string{
		"docs/RUN.md":  append(append(append([]string{}, numbering...), published...), commands...),
		"help start":   append(append(append([]string{}, numbering...), "release workflow for the landed commit"), commands...),
		"help release": append(append([]string{}, published...), "vMAJOR.MINOR.N", "satelle unpark CANDIDATE publishes again", "satelle help start"),
	}
	for name, phrases := range want {
		text := strings.Join(strings.Fields(docs[name]), " ")
		for _, p := range phrases {
			if !strings.Contains(text, p) {
				t.Errorf("AC8: %s lacks %q", name, p)
			}
		}
	}
}
