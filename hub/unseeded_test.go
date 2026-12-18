package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func replaceUnseededStatus(t *testing.T, h http.Handler, bearer string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", ReplaceUnseededPath+"sha256:"+strings.Repeat("0", 64), strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var rep Reply
	_ = json.NewDecoder(w.Body).Decode(&rep)
	return w.Code, rep.Error
}

func TestAC4ReplaceUnseededRefusesALeaseDeviceTokenFileAndAnotherPrincipal(t *testing.T) {
	data, f := blankVolume(t)
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "stray"}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"owner"}}); err != nil {
		t.Fatal(err)
	}
	auth := kindAuth{"bob-lease": {"bob", KindLease}, "bob-device": {"bob", KindDevice}, "carol": {"carol", KindPerson}, "bob-file": {"bob", CredentialTokenFile}}
	h := Server{Factory: f, Auth: auth, Blank: &BlankSeed{Owner: func() (string, error) { return "bob", nil }, Volume: data, Publish: VolumePublish(data)}}
	for bearer, want := range map[string]string{"bob-lease": "lease", "bob-device": "device", "bob-file": "token-file", "carol": ErrNotBoundOwner.Error()} {
		if code, msg := replaceUnseededStatus(t, h, bearer); code != http.StatusForbidden || !strings.Contains(msg, want) {
			t.Errorf("AC4: %s = %d %q", bearer, code, msg)
		}
	}
}

func TestAC4ReplaceUnseededIsNotOfferedWithoutABoundOwner(t *testing.T) {
	_, f := blankVolume(t)
	h := Server{Factory: f, Auth: kindAuth{"bob": {"bob", KindPerson}}}
	if code, _ := replaceUnseededStatus(t, h, "bob"); code != http.StatusNotFound {
		t.Fatalf("AC4: replace-unseeded on a hub without a bound owner = %d", code)
	}
}

func TestAC1AnonymousInfoNamesTheStateButNoStoryOfUnseededWork(t *testing.T) {
	data, f := blankVolume(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "secret title"})
	if err != nil {
		t.Fatal(err)
	}
	h := Server{Factory: f, Auth: kindAuth{"bob": {"bob", KindPerson}}, Blank: &BlankSeed{Owner: func() (string, error) { return "bob", nil }, Volume: data, Publish: VolumePublish(data)}}
	req := httptest.NewRequest("GET", InfoPath, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	body := w.Body.String()
	var rep Reply
	if err := json.Unmarshal([]byte(body), &rep); err != nil || rep.Info == nil {
		t.Fatalf("AC1: anonymous info %d %s: %v", w.Code, body, err)
	}
	if rep.Info.State != HubUnseeded || rep.Info.Unseeded != nil || rep.Info.Detail != "" {
		t.Fatalf("AC1: anonymous info discloses the unseeded work: %+v", rep.Info)
	}
	if strings.Contains(body, r.Item.ID) || strings.Contains(body, "secret title") || strings.Contains(body, `"unseeded":`) {
		t.Fatalf("AC1: anonymous info names the stray story: %s", body)
	}
}
