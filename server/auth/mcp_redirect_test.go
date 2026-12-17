package auth

import "testing"

func TestRedirectAllowedRefusesUnsafeHostsAC2AC4AC6(t *testing.T) {
	for _, uri := range []string{
		"https://client.example/cb", "https://client.example:8443/cb?x=1", "https://client.example./cb",
		"http://127.0.0.1/cb", "http://127.0.0.1:33418/callback", "http://[::1]:8080/cb", "http://localhost:3000/oauth",
	} {
		if !RedirectAllowed(uri) {
			t.Errorf("AC2: %q refused", uri)
		}
	}
	for _, uri := range []string{
		"https://*/cb", "https://*.client.example/cb", "https://a.example;sandbox/cb", "https://a.example,evil.example/cb",
		"https://a.example'/cb", "https://a.example$x/cb", "https://a.example!/cb", "https://a.example+x/cb",
		"https://a.example=x/cb", "https://a.example&x/cb", "https://a.example(x)/cb", "https://client.example:/cb",
		"https://client.example:0443/cb", "https://client.example:+443/cb", "https://a_b.example/cb", "https://-a.example/cb",
		"https://a..example/cb", "https://[fe80::1%25eth0]/cb", "https://%2A/cb", "http://localhost:/cb",
	} {
		if RedirectAllowed(uri) {
			t.Errorf("AC2: %q allowed", uri)
		}
		if o := redirectOrigin(uri); o != "" {
			t.Errorf("AC6: %q gives the consent CSP origin %q", uri, o)
		}
	}
	if o := redirectOrigin("https://client.example:8443/cb?x=1"); o != "https://client.example:8443" {
		t.Errorf("AC6: origin %q", o)
	}
}
