package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/site"
)

type siteFleet map[string]http.Handler

func (f siteFleet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h, ok := f[r.Header.Get(InstanceHeader)]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

func siteMachine(t *testing.T, commit, id string) http.Handler {
	t.Helper()
	h, err := site.New(site.Config{Server: "https://app.satelle.dev", Version: "2.2.7", Commit: commit, Machine: id})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSiteAC2EverySiteMachineHealthzAnswers200NamingTheDeployedCommit(t *testing.T) {
	ts := httptest.NewServer(siteFleet{"s1": siteMachine(t, deployed, "s1"), "s2": siteMachine(t, deployed, "s2")})
	t.Cleanup(ts.Close)
	code, out, errs := check(t, ts.URL, "s1,s2")
	if code != 0 {
		t.Fatalf("AC2: every site machine serves %s, yet validate-release failed: %s%s", deployed, out, errs)
	}
	for _, want := range []string{"machine s1: /healthz 200, commit " + deployed, "machine s2: /healthz 200, commit " + deployed} {
		if !strings.Contains(out, want) {
			t.Errorf("AC2: the output lacks %q:\n%s", want, out)
		}
	}
}

func TestSiteAC2TheRunFailsNamingEachPendingSiteMachine(t *testing.T) {
	old := "0123456789abcdef0123456789abcdef01234567"
	ts := httptest.NewServer(siteFleet{
		"s1": siteMachine(t, deployed, "s1"),
		"s2": siteMachine(t, old, "s2"),
		"s3": siteMachine(t, "", "s3"),
		"s4": siteMachine(t, deployed, "elsewhere"),
	})
	t.Cleanup(ts.Close)
	code, out, errs := check(t, ts.URL, "s1,s2,s3,s4,s5")
	if code != 1 {
		t.Fatalf("AC2: validate-release exited %d with site machines pending: %s%s", code, out, errs)
	}
	for _, want := range []string{
		`machine s2: /healthz names commit "` + old + `", not ` + deployed,
		`machine s3: /healthz names commit "", not ` + deployed,
		"machine s4: the answer came from machine elsewhere",
		"machine s5: /healthz answered 404",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("AC2: the failure does not name %q:\n%s", want, errs)
		}
	}
	if strings.Contains(errs, "machine s1:") {
		t.Errorf("AC2: the failure names the healthy machine s1:\n%s", errs)
	}
}
