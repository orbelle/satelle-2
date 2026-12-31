package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func unready(t *testing.T, c command) (code int, faults string) {
	t.Helper()
	var asked atomic.Int64
	services := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer services.Close()
	var out, bad bytes.Buffer
	c.key, c.out, c.err = cloudtest.NewCheck(t).PEM(t), &out, &bad
	code = c.run(t.Context(), []string{"-server", services.URL, "-hub", services.URL, "-factory", "north", "-limit", "0"})
	if asked.Load() != 0 || out.Len() != 0 || strings.Contains(bad.String(), "Active") {
		t.Errorf("without a browser the services were asked %d times:\n%s\n%s", asked.Load(), &out, &bad)
	}
	return code, bad.String()
}

func TestAnArchiveWithAnotherChecksumIsNotUsed(t *testing.T) {
	t.Parallel()
	gives := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "something else") }))
	defer gives.Close()
	c := command{cache: t.TempDir(), archives: pinned()}
	for i := range c.archives {
		c.archives[i].url = gives.URL
	}
	if code, faults := unready(t, c); code != unarmed || !strings.Contains(faults, "has the checksum") {
		t.Errorf("the command ends with %d:\n%s", code, faults)
	}
	if left, err := os.ReadDir(c.cache + "/satelle-test"); err != nil || len(left) != 0 {
		t.Errorf("what is left is %v, %v", left, err)
	}
}

func TestWithoutABrowserOrPlaywrightTheCommandSaysSoAndEndsWithItsOwnCode(t *testing.T) {
	gone := httptest.NewServer(nil)
	gone.Close()
	c := command{cache: t.TempDir(), archives: pinned()}
	for i := range c.archives {
		c.archives[i].url = gone.URL
	}
	if code, faults := unready(t, c); code != unarmed || !strings.HasPrefix(faults, "smoke: this test needs Playwright: ") {
		t.Errorf("without Playwright the command ends with %d:\n%s", code, faults)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("SATELLE_TEST_BROWSER", "")
	if code, faults := unready(t, c); code != unarmed || faults != "smoke: this test needs a Chromium: no Chromium is on PATH\n" {
		t.Errorf("without a browser the command ends with %d:\n%s", code, faults)
	}
}
