package web_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/web/assets"
)

func TestTheReportTellsPagesMachinesAIClientsAndVisitorsApart(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "").URL
	visitor, ann := browsertest.New(t, nil), s.SignIn(server, cloudtest.Ann)
	for _, path := range []string{"/", "/about", "/robots.txt", "/auth/login", assets.Path("css/pages.css"), "/v1/nothing", cloud.HeadPath, cloud.AddressPath, "/.well-known/oauth-authorization-server", "/mcp", "/nothing"} {
		visitor.Open(server + path)
	}
	for _, path := range []string{"/", "/f/", "/settings", "/oauth/authorize"} {
		ann.Open(server + path)
	}
	want := map[[2]string]bool{
		{"GET /{$}", "public"}: true, {"GET /about", "public"}: true, {"GET /robots.txt", "public"}: true,
		{"GET /{$}", "page"}: true, {"GET /auth/login", "page"}: true, {"GET /auth/callback", "page"}: true, {"GET " + assets.Prefix, "page"}: true, {"GET /f/{$}", "page"}: true, {"GET /settings", "page"}: true,
		{"/", "machine"}: true, {"GET " + cloud.HeadPath, "machine"}: true, {"GET " + cloud.AddressPath, "machine"}: true,
		{"GET /.well-known/oauth-authorization-server", "mcp"}: true, {"/mcp", "mcp"}: true, {"GET /oauth/authorize", "mcp"}: true,
		{"/", "service"}: true,
	}
	var text string
	testutil.Until(t, 10*time.Millisecond, "each request is counted under its kind", func() bool {
		rec := httptest.NewRecorder()
		s.Report.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		text = rec.Body.String()
		got := map[[2]string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^satelle_requests_total\{service="satelle-server",route="([^"]+)",kind="([a-z]+)",`).FindAllStringSubmatch(text, -1) {
			got[[2]string{m[1], m[2]}] = true
		}
		return maps.Equal(got, want)
	}, func() string { return text })
}
