package client_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestContentThatIsNotWhatTheLedgerRecordedIsRefused(t *testing.T) {
	t.Parallel()
	const picture = "\x89PNG\x00 a door"
	sum := sha256.Sum256([]byte(picture))
	a := ledger.Attachment{Name: "the door.png", Type: "image/png", Size: int64(len(picture)), SHA256: hex.EncodeToString(sum[:])}
	var status int
	var body string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != cloud.AttachmentsPath+a.SHA256 || r.URL.Query().Get("factory") != "trial" || r.Header.Get("Authorization") != "Bearer ours" {
			t.Errorf("the server is asked %s %s with %q", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer hub.Close()
	s := client.SignIn{Server: hub.URL, Hub: hub.URL, Token: "ours"}
	status, body = http.StatusOK, picture
	if got, err := s.Attachment(t.Context(), "trial", a); err != nil || string(got) != picture {
		t.Fatalf("what the ledger recorded comes as %q %v", got, err)
	}
	for name, other := range map[string]string{"other bytes": "\x89PNG\x00 a gate", "more": picture + "\n", "less": picture[:4], "nothing": ""} {
		body = other
		if got, err := s.Attachment(t.Context(), "trial", a); !errors.Is(err, client.ErrContent) || got != nil {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	for _, status = range []int{http.StatusForbidden, http.StatusNotFound} {
		fault, err := json.Marshal(cloud.Fault{Text: "no such content"})
		if err != nil {
			t.Fatal(err)
		}
		body = string(fault)
		if got, err := s.Attachment(t.Context(), "trial", a); client.Status(err) != status || got != nil {
			t.Errorf("%d: %q %v", status, got, err)
		}
	}
}
