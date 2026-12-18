package server_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server/auth"
)

type fetchHeaders struct{ origin, site string }

func (f fetchHeaders) String() string { return "Origin " + f.origin + " Sec-Fetch-Site " + f.site }

func (e *env) browserPost(client *http.Client, path string, session *http.Cookie, f fetchHeaders, form url.Values) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if f.origin != "" {
		req.Header.Set("Origin", f.origin)
	}
	if f.site != "" {
		req.Header.Set("Sec-Fetch-Site", f.site)
	}
	if session != nil {
		req.AddCookie(session)
	}
	resp, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

type formPage struct {
	name     string
	post     func(f fetchHeaders, withCSRF bool) (status int, acted bool)
	accepted int
}

func formPages(e *env) []formPage {
	return []formPage{
		{name: "device", accepted: http.StatusOK, post: func(f fetchHeaders, withCSRF bool) (int, bool) {
			session := e.session(bob)
			_, code := e.deviceRequest("worker", "nuc-agents")
			form := url.Values{"user_code": {code}}
			if withCSRF {
				form.Set("csrf", e.csrf(session))
			}
			status, body := e.browserPost(noRedirect, auth.DevicePath, session, f, form)
			return status, strings.Contains(body, "nuc-agents")
		}},
		{name: "account sign-out", accepted: http.StatusSeeOther, post: func(f fetchHeaders, withCSRF bool) (int, bool) {
			session := e.session(bob)
			form := url.Values{}
			if withCSRF {
				form.Set("csrf", e.pageCSRF(auth.SignOutPath, session))
			}
			status, _ := e.browserPost(noRedirect, auth.SignOutPath, session, f, form)
			return status, !e.live(session)
		}},
		{name: "invitation", accepted: http.StatusBadRequest, post: func(f fetchHeaders, withCSRF bool) (int, bool) {
			session := e.session(ada)
			form := url.Values{"code": {"sdiv_" + strings.Repeat("1", 64)}}
			if withCSRF {
				form.Set("csrf", e.inviteCSRF(session))
			}
			status, body := e.browserPost(noRedirect, auth.InvitePath, session, f, form)
			return status, strings.Contains(body, "not valid")
		}},
	}
}

func TestSameOriginFormPostsAcceptedAC2(t *testing.T) {
	e := newDeviceEnv(t)
	for _, page := range formPages(e) {
		for _, f := range []fetchHeaders{{e.ts.URL, ""}, {e.ts.URL, "same-origin"}, {"null", "same-origin"}, {"", "same-origin"}} {
			if status, acted := page.post(f, true); status != page.accepted || !acted {
				t.Errorf("AC2: %s with %v: %d acted=%v, want %d", page.name, f, status, acted, page.accepted)
			}
		}
	}
}

func TestCrossSiteFormPostsRefusedAC3(t *testing.T) {
	e := newDeviceEnv(t)
	for _, page := range formPages(e) {
		for _, f := range []fetchHeaders{
			{"https://evil.test", ""}, {"https://evil.test", "same-origin"}, {"https://evil.test", "cross-site"},
			{"null", "cross-site"}, {"", "cross-site"}, {"null", "same-site"}, {"", "same-site"}, {"https://sub.evil.test", "same-site"},
		} {
			for _, withCSRF := range []bool{true, false} {
				if status, acted := page.post(f, withCSRF); status != http.StatusForbidden || acted {
					t.Errorf("AC3: %s with %v, CSRF %v: %d acted=%v, want 403", page.name, f, withCSRF, status, acted)
				}
			}
		}
	}
}

func TestPostsWithoutSameOriginEvidenceRefusedAC4(t *testing.T) {
	e := newDeviceEnv(t)
	for _, page := range formPages(e) {
		for _, f := range []fetchHeaders{{"", ""}, {"null", ""}, {"", "none"}, {"null", "none"}, {e.ts.URL + "/", ""}, {strings.ToUpper(e.ts.URL), ""}} {
			if status, acted := page.post(f, true); status != http.StatusForbidden || acted {
				t.Errorf("AC4: %s with %v: %d acted=%v, want 403", page.name, f, status, acted)
			}
		}
	}
}

func TestDeviceApprovedByBrowserPostWithNullOriginAC5(t *testing.T) {
	e := newDeviceEnv(t)
	session := e.session(bob)
	device, code := e.deviceRequest("worker", "nuc-agents")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	form := url.Values{"csrf": {e.csrf(session)}, "user_code": {code}, "decision": {"approve"}}
	status, body := e.browserPost(client, auth.DevicePath, session, fetchHeaders{"null", "same-origin"}, form)
	if status != http.StatusOK || !strings.Contains(body, "Approved") {
		t.Fatalf("AC5: approve with Origin null and Sec-Fetch-Site same-origin: %d %s\n%s", status, body, e.logs.String())
	}
	status, out := e.poll(device)
	if status != http.StatusOK || out["principal"] != "worker" || out["kind"] != "device" || out["host"] != "nuc-agents" {
		t.Fatalf("AC5: poll after approval: %d %v", status, out)
	}
}
