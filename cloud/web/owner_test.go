package web_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAC5TheOwnerSignsInUnderANewSubjectAndAnotherOwnerEndsTheSessionsOfTheEarlier(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	first := s.SignIn(server, cloudtest.Ann)
	ann := s.SignIn(server, cloudtest.Person{Subject: "sub-new", Email: "Ann@Example.com", Principal: "ann"})
	for name, b := range map[string]*browsertest.Browser{"the first subject": first, "the new one": ann} {
		if page := b.Open(server + "/device"); page.Status != http.StatusOK {
			t.Errorf("AC5: %s opens a page of the server: %d", name, page.Status)
		}
	}
	s.Issuer.SignIn(oidctest.Identity{Subject: "sub-ann", Email: "ann@example.com"})
	b := browsertest.New(t, nil)
	if page := b.Follow(b.Open(server + "/auth/login")); page.Status != http.StatusForbidden {
		t.Errorf("AC5: an address that is not verified, of the owner's own subject: %d", page.Status)
	}

	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "ann"}
	next := s.StartServer(bob, "https://hub.example").URL
	ann.SetCookie(next, ann.Cookie(server, "satelle-session"))
	if page := ann.Open(next + "/"); !strings.Contains(page.Body, "Sign in to see your factories") {
		t.Errorf("AC5: the session of the earlier owner goes on:\n%s", page.Body)
	}
	if page := cloudtest.SignIn(browsertest.New(t, nil), s.Issuer, next, cloudtest.Ann, "/"); page.Status != http.StatusForbidden {
		t.Errorf("AC5: the earlier owner signs in: %d", page.Status)
	}
	if page := s.SignIn(next, bob).Open(next + "/device"); page.Status != http.StatusOK {
		t.Errorf("AC5: the owner that the settings now name: %d", page.Status)
	}
	if said := strings.ToLower(s.Log.String()); strings.Contains(said, "example.com") {
		t.Errorf("AC5: an address is in the log:\n%s", said)
	}
}
