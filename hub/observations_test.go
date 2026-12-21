package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC5GetObservationsReturnsTheReportTheHubHostComputes(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Observe(factory.OpWouldRefuse, "sess-1", map[string]any{"harness": "claude", "rule": "no-lease"}, false); err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewHandler(f))
	defer srv.Close()
	get := func(protocol string) (int, Reply) {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+ObservationsPath+"?item=sess-1", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Satelle-Protocol", protocol)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rep Reply
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, rep
	}
	if code, rep := get("1"); code != 400 || rep.Observations != nil {
		t.Fatalf("protocol 1: %d %+v", code, rep.Observations)
	}
	code, rep := get(strconv.Itoa(Protocol))
	if code != 200 || rep.Observations == nil {
		t.Fatalf("protocol %d: %d %s", Protocol, code, rep.Error)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want, err := ReportObservations(s, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(rep.Observations)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) || len(want.Groups) != 1 || len(want.Groups[0].Refusals) != 1 || want.Groups[0].Refusals[0].Observation == "" {
		t.Fatalf("served\n%s\nhub host\n%s", a, b)
	}
}
