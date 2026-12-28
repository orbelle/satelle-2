package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestOnlyTheOwnerOfTheServerReadsHowTheServicesDo(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	hub, err := store.OpenHub(t.Context(), c.Hub, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	const id, line, figure = "copy-7", "a line of the log", "a_figure_total 3"
	if err := hub.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName}, ID: id, Figures: figure, Lines: []cloud.Line{{At: time.Now(), N: 1, Text: line}}}); err != nil {
		t.Fatal(err)
	}
	const link = `href="/logz"`
	without := func(who string, page *browsertest.Page) {
		t.Helper()
		for _, held := range []string{id, line, figure} {
			if strings.Contains(page.Body, held) {
				t.Errorf("%s is shown %q:\n%s", who, held, page.Body)
			}
		}
	}

	visitor := browsertest.New(t, nil).Open(c.server + "/logz")
	if to := visitor.Header.Get("Location"); visitor.Status != http.StatusSeeOther || to != "/auth/login?"+(url.Values{"to": {"/logz"}}).Encode() {
		t.Errorf("without a sign-in the answer is %d and leads to %q", visitor.Status, to)
	}
	without("a visitor", visitor)

	member := c.member("bo", "admin")
	refused := member.Open(c.server + "/logz")
	if refused.Status != http.StatusForbidden {
		t.Errorf("a member with every right in a factory is answered %d", refused.Status)
	}
	without("a member", refused)
	if page := member.Open(c.server + "/settings"); page.Status != http.StatusOK || strings.Contains(page.Body, link) {
		t.Errorf("the settings of a member answer %d and lead to the log:\n%s", page.Status, page.Body)
	}

	if page := c.ann.Open(c.server + "/settings"); !strings.Contains(page.Body, link) {
		t.Errorf("the settings of the owner do not lead to the log:\n%s", page.Body)
	}
	page := c.ann.Open(c.server + "/logz")
	for _, held := range []string{id, line, figure} {
		if page.Status != http.StatusOK || !strings.Contains(page.Body, held) {
			t.Errorf("the owner is answered %d without %q:\n%s", page.Status, held, page.Body)
		}
	}
}
