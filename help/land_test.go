package help

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC5KaikakuAndReleaseListTheSameLandPlaceholders(t *testing.T) {
	const lead = "Land placeholders, the same for satelle land and the release train: "
	for _, name := range []string{"kaikaku", "release"} {
		topic, ok := Lookup(name)
		if !ok {
			t.Fatalf("no topic %s", name)
		}
		_, rest, found := strings.Cut(topic.Body, lead)
		line, _, _ := strings.Cut(rest, "\n")
		if !found || !slices.Equal(strings.Fields(strings.TrimSuffix(line, ".")), kernel.LandPlaceholders) {
			t.Fatalf("help %s lists land placeholders %q, want %v", name, line, kernel.LandPlaceholders)
		}
	}
}
