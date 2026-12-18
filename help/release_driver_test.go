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

func TestAC5HelpReleaseSaysTheRaceDetectorRunsOnceADayInTheNightlyRegressionAndNeverInARelease(t *testing.T) {
	topic, ok := Lookup("release")
	if !ok {
		t.Fatal("no topic release")
	}
	body := strings.Join(strings.Fields(topic.Body), " ")
	for _, want := range []string{
		"The race detector runs once a day in the nightly regression",
		"and never in a release",
		"go test -count=1 ./... without -race, the integration package included",
		"refuses the release before building while the latest completed nightly regression run on main failed, naming that run",
		"names the latest nightly run's id, commit and result in its notes, or says none has run",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC5: help release lacks %q", want)
		}
	}
}
