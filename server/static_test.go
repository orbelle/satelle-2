package server_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/web/assets"
)

// TestStaticAssets is AC7 (sto_eb06a162): satelle-server serves the shared
// web/assets files under /static/ at their hashed names, without sign-in,
// with the long cache lifetime.
func TestStaticAssets(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	for _, name := range []string{"css/tokens.css", "js/site.js", "fonts/space-grotesk-latin.woff2"} {
		resp, _ := e.get(assets.Path(name), nil)
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != assets.CacheControl {
			t.Errorf("AC7: GET %s = %s %q", assets.Path(name), resp.Status, resp.Header.Get("Cache-Control"))
		}
	}
	if resp, _ := e.get("/static/css/tokens.css", nil); resp.StatusCode != 404 {
		t.Errorf("AC7: an unhashed name answered %s", resp.Status)
	}
}
