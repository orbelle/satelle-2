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
		"The satelle repository builds and publishes its release on the factory's machine with its scripts/release/ commands, in this order",
		"build.sh builds the program for Linux and macOS, an image archive for each of satelle-hub, satelle-server and satelle-site, and release.json",
		"publish.sh makes the GitHub release vVERSION at the commit, which is seen, with its tag, only when every file is there",
		"live.sh waits for the rollout and fails unless every service answers with the released commit, but for one given to it by name as not deployed yet",
		"deploy.yml, which builds nothing: it swaps each app's image by digest and changes no setting",
		"satelle-2-infra owns apps, settings, secrets and tokens",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC5: help release lacks %q", want)
		}
	}
	if strings.Contains(body, "nightly regression") {
		t.Error("AC1: help release still says a nightly regression runs the suite on GitHub")
	}
	for _, gone := range []string{"tag.sh", "verify.sh", "cli-release.yml"} {
		if strings.Contains(body, gone) {
			t.Errorf("AC8: help release still names %q", gone)
		}
	}
}
