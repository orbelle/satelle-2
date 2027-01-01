package hosttest

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func Revokes(t *testing.T, b *browsertest.Browser, server string) {
	t.Helper()
	page := b.Open(server + "/keys")
	for _, of := range []string{`href="(\?open=key-[^"#]+)#`, `name="key" value="([^"]+)"`} {
		found := regexp.MustCompile(of).FindStringSubmatch(page.Body)
		if found == nil {
			t.Fatalf("the page of the keys has no %s:\n%s", of, page.Body)
		}
		if value := html.UnescapeString(found[1]); strings.HasPrefix(value, "?") {
			page = b.Open(server + "/keys" + value)
		} else {
			b.Submit(page, "/keys", url.Values{"key": {value}})
		}
	}
}
