package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func (d *devHub) browser() *browsertest.Browser {
	return browsertest.New(d.t, d.ts.Client().Transport)
}

func (d *devHub) deviceBrowser(id oidctest.Identity) *browsertest.Browser {
	d.t.Helper()
	b := d.browser()
	d.signInAtDevice(b, id)
	return b
}

func (d *devHub) signInAtDevice(b *browsertest.Browser, id oidctest.Identity) *browsertest.Page {
	d.t.Helper()
	d.iss.SignIn(id)
	out := b.Open(d.ts.URL + auth.DevicePath)
	if out.Status != http.StatusOK || out.Field("csrf") != "" {
		d.t.Fatalf("AC2: /device signed out: %d\n%s", out.Status, out.Body)
	}
	back := b.Follow(b.Click(out, "Sign in"))
	if back.URL.String() != d.ts.URL+auth.DevicePath || back.Status != http.StatusOK || back.Field("csrf") == "" {
		d.t.Fatalf("AC2: sign-in from /device ended at %s: %d\n%s\n%s", back.URL, back.Status, back.Body, d.logs.String())
	}
	if b.Cookie(d.ts.URL, auth.SessionCookie) == nil {
		d.t.Fatal("AC2: sign-in from /device left the browser with no session")
	}
	return back
}

func (d *devHub) decide(b *browsertest.Browser, code, decision string) (int, string) {
	d.t.Helper()
	confirm := b.Submit(b.Open(d.ts.URL+auth.DevicePath), auth.DevicePath, url.Values{"user_code": {code}})
	if confirm.Status != http.StatusOK {
		return confirm.Status, confirm.Body
	}
	done := b.Submit(confirm, auth.DevicePath, url.Values{"decision": {decision}})
	return done.Status, done.Body
}

type noReferrerWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *noReferrerWriter) WriteHeader(status int) {
	if !w.wrote {
		w.wrote = true
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *noReferrerWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (d *devHub) userCode() string {
	d.t.Helper()
	resp, err := d.ts.Client().PostForm(d.ts.URL+auth.DeviceAuthorizationPath, url.Values{
		"client_id": {"satelle-cli"}, "resource": {d.ts.URL + "/v1"}, "host": {"nuc"},
	})
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		UserCode string `json:"user_code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.UserCode == "" {
		d.t.Fatalf("device authorization: %s %v", resp.Status, err)
	}
	return out.UserCode
}

func TestDeviceApprovalFailsWhenPagesSendNoReferrerAC4(t *testing.T) {
	t.Parallel()
	d := startDevHub(t)
	served := *d.handler.Load()
	var mutated http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.ServeHTTP(&noReferrerWriter{ResponseWriter: w}, r)
	})
	d.handler.Store(&mutated)

	modern := d.deviceBrowser(signInBob)
	legacy := d.deviceBrowser(signInBob)
	legacy.OmitsFetchMetadata = true
	code := d.userCode()

	page := modern.Open(d.ts.URL + auth.DevicePath)
	if got := browsertest.ReferrerPolicy(page.Header); got != "no-referrer" {
		t.Fatalf("AC4: the mutated server's /device sends Referrer-Policy %q", got)
	}
	confirm := modern.Submit(page, auth.DevicePath, url.Values{"user_code": {code}})
	if got := confirm.Sent.Get("Origin"); got != "null" || confirm.Sent.Get("Sec-Fetch-Site") != "same-origin" {
		t.Errorf("AC4: under no-referrer the browser posted Origin %q with Sec-Fetch-Site %q", got, confirm.Sent.Get("Sec-Fetch-Site"))
	}
	if status, body := d.decide(legacy, code, "approve"); status != http.StatusForbidden {
		t.Errorf("AC4: under no-referrer the device test's approval still passed: %d %s", status, body)
	}

	d.handler.Store(&served)
	if status, body := d.decide(legacy, code, "approve"); status != http.StatusOK || !strings.Contains(body, "Approved.") {
		t.Errorf("AC4: with Referrer-Policy same-origin the approval failed: %d %s", status, body)
	}
}
