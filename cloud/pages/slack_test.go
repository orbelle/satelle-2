package pages_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

func TestTheSlackPageSaysWhoReadsTheAnswersAndWhatSlackRefuses(t *testing.T) {
	t.Parallel()
	const at = home + "slack"
	w := layout(t)
	w.source.crew = staffed()
	w.source.rights = staff.Rights()
	if strings.Contains(w.page(membersAt), at) {
		t.Error("a server with no app at Slack offers the page")
	}
	w.source.crew.Slack = true
	if !strings.Contains(w.page(membersAt), `<a href="`+at+`">Requests from Slack</a>`) {
		t.Error("Members does not lead to the page")
	}
	w.source.slack = &cloud.SlackLink{Connect: "https://slack.example/in?a=1"}
	shows := func(when string, wants, hidden []string) {
		t.Helper()
		page := w.page(at)
		for _, want := range wants {
			if !strings.Contains(page, want) {
				t.Errorf("%s the page does not say %q", when, want)
			}
		}
		for _, not := range hidden {
			if strings.Contains(page, not) {
				t.Errorf("%s the page says %q", when, not)
			}
		}
	}
	const all, over = "Everybody in a channel reads the answers there", "until the workspace is connected again"
	shows("before it is connected", []string{`<a href="https://slack.example/in?a=1">Connect a Slack workspace</a>`}, []string{all, "Disconnect"})
	w.source.slack.Workspace, w.source.slack.Channels = "Acme", []cloud.SlackChannel{{ID: "C1", Name: "wishes"}}
	shows("once connected", []string{"The workspace Acme", all, "#wishes", "Disconnect"}, []string{over, "waiting to be posted"})
	w.has("the opened channel", w.openedAt(at, "channel-C1"), "raises no request", "Stop listening")
	w.source.slack.Fault, w.source.slack.Since, w.source.slack.Waits = "Slack does not answer", time.Now(), 3
	shows("while Slack is away", []string{"Slack does not answer", "3 waiting to be posted"}, []string{over})
	w.source.slack.Fault, w.source.slack.Stopped = "Slack answers token_revoked", true
	shows("once the key is revoked", []string{"Slack answers token_revoked", over}, nil)
	w.source.rights = []string{"manage"}
	shows("for whoever only manages", []string{"The workspace Acme"}, nil)
	w.source.rights = []string{"see"}
	w.source.slack = nil
	if got := w.get(at); got.Code != http.StatusNotFound {
		t.Errorf("whoever does not manage opens the page: %d", got.Code)
	}
}
