package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func bucketEndpoint(t *testing.T) string {
	t.Helper()
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_REGION", "auto")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>no such key</Message></Error>`))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func statelessSettings(t *testing.T) map[string]string {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	settings := serverSettings()
	settings["SATELLE_SERVER_DATABASE_URL"] = pgtest.Schema(t)
	settings["SATELLE_SERVER_BLOB_BUCKET"] = "satelle-blobs-test"
	settings["SATELLE_SERVER_BLOB_ENDPOINT"] = bucketEndpoint(t)
	return settings
}
