package web

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/web/assets"
)

func TestEveryPageSendsReferrerPolicySameOriginAC1(t *testing.T) {
	pages := map[string]func(*httptest.ResponseRecorder){
		"home":         func(r *httptest.ResponseRecorder) { Home(r, 200, HomeView{}) },
		"sign-out":     func(r *httptest.ResponseRecorder) { SignOut(r, 200, SignOutView{}) },
		"connections":  func(r *httptest.ResponseRecorder) { Connections(r, 200, ConnectionsView{}) },
		"device":       func(r *httptest.ResponseRecorder) { Device(r, 200, DeviceView{Step: DeviceEnter}) },
		"invite":       func(r *httptest.ResponseRecorder) { Invite(r, 200, InviteView{}) },
		"consent":      func(r *httptest.ResponseRecorder) { Consent(r, 200, "https://client.example", ConsentView{}) },
		"oauth error":  func(r *httptest.ResponseRecorder) { OAuthError(r, 400, "bad") },
		"revise story": func(r *httptest.ResponseRecorder) { ReviseStory(r, 200, StoryForm{}) },
		"request":      func(r *httptest.ResponseRecorder) { Request(r, 200, RequestForm{}) },
		"factories":    func(r *httptest.ResponseRecorder) { Factories(r, 200, FactoriesView{}) },
		"factory":      func(r *httptest.ResponseRecorder) { Factory(r, 200, FactoryView{}) },
		"members":      func(r *httptest.ResponseRecorder) { Members(r, 200, MembersView{}) },
		"stories":      func(r *httptest.ResponseRecorder) { Stories(r, 200, StoriesView{}) },
		"item":         func(r *httptest.ResponseRecorder) { ItemPage(r, 200, ItemView{}) },
		"events":       func(r *httptest.ResponseRecorder) { Events(r, 200, EventsView{}) },
	}
	for name, render := range pages {
		rec := httptest.NewRecorder()
		render(rec)
		h := rec.Header()
		if got := h.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("AC1: %s sends Referrer-Policy %q", name, got)
		}
		if h.Get("Content-Type") != "text/html; charset=utf-8" || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(h.Get("Content-Security-Policy"), assets.CSP) {
			t.Errorf("AC1: %s changed another security header: %v", name, h)
		}
	}
	rec := httptest.NewRecorder()
	Body(rec, "note.txt", []byte("text"))
	h := rec.Header()
	if h.Get("Referrer-Policy") != "same-origin" || h.Get("Content-Security-Policy") != BlobCSP || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("AC1: an attachment body's headers: %v", h)
	}
}
