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
		"The satelle repository's release train runs its scripts/release/ commands on a factory host for the landed commit, in this order",
		"writes a release record (release.json) naming the commit, the version vX.Y.Z and each image's kind (server or site), app, service URL, archive and sha256, and no registry or registry digest, the record satelle-2-infra reads to deploy the release, and builds no CLI binary",
		"tag.sh pushes the tag vVERSION at the commit",
		"the GitHub release vVERSION carries every CLI binary and SHA256SUMS",
		"The satelle repository runs no fly or flyctl command: satelle-2-infra owns every change to Fly",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC5: help release lacks %q", want)
		}
	}
	if strings.Contains(body, "nightly regression") {
		t.Error("AC1: help release still says a nightly regression runs the suite on GitHub")
	}
	for _, gone := range []string{"deploy.sh", "publish.sh publishes", "flyctl deploy", "FLY_API_TOKEN"} {
		if strings.Contains(body, gone) {
			t.Errorf("AC2 (sto_e93d01db): help release still names %q", gone)
		}
	}
}
