package help

import (
	"strings"
	"testing"
)

func TestAC5HelpReleaseSaysAPublishedReleaseReachesADriverThroughSatelleUpdate(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	topic, ok := Lookup("release")
	if !ok {
		t.Fatal("no topic release")
	}
	body := flat(topic.Body)
	for _, want := range []string{
		"A PUBLISHED RELEASE AND THE DRIVER",
		"A published release reaches a driver only through satelle update",
		"it reloads onto the new release between sweeps through its binary reload",
		"satelle service restart in the factory's control checkout",
		"satelle service install in the control checkout, run as the updated satelle",
		"satelle serve --drain in the control checkout, then start the updated binary's serve there",
		"To run the driver from the updated binary for good, start it from that file",
		"with no network they say the latest release is unknown",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC5: help release lacks %q", want)
		}
	}
	commands, _ := Lookup("commands")
	for _, want := range []string{"names each satelle serve running on this host", "releases_behind", "build kind release or dev"} {
		if !strings.Contains(flat(commands.Body), want) {
			t.Errorf("AC5: help commands lacks %q", want)
		}
	}
}

func TestAC5HelpReleaseSaysGitHubRunsNoTestsAndAPushToMainSwapsTheImagesInBeforePublishing(t *testing.T) {
	topic, ok := Lookup("release")
	if !ok {
		t.Fatal("no topic release")
	}
	body := strings.Join(strings.Fields(topic.Body), " ")
	for _, want := range []string{
		"No test run uses the race detector",
		"GitHub runs no tests: tests run in the factory's stations",
		"The satelle repository's release train runs its scripts/release/ commands on a factory host for the landed commit, and GitHub Actions runs none of them",
		"swaps each in with flyctl deploy --image by digest and no --config, the server first",
		"verify.sh checks each deployed app's", "An app that does not exist in Fly or has no machines is skipped",
		"refuses naming infisical login when it cannot",
		"satelle-2-infra owns fly.toml, secrets and the first deploy",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC5: help release lacks %q", want)
		}
	}
	if strings.Contains(body, "nightly regression") {
		t.Error("AC1: help release still says a nightly regression runs the suite on GitHub")
	}
}
