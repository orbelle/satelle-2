package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// AC3: satelle-dev serve refuses to start while no owner is bound and
// either owner setting is empty. The flags are those of satelle hub serve.
func TestServeRefusesWithoutOwnerSettings(t *testing.T) {
	data := t.TempDir()
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{
		"SATELLE_DEV_BASE_URL":           "https://hub.example",
		"SATELLE_DEV_OIDC_ISSUER":        "https://issuer.example",
		"SATELLE_DEV_OIDC_CLIENT_ID":     "client",
		"SATELLE_DEV_OIDC_CLIENT_SECRET": "secret",
		"SATELLE_DEV_OIDC_NAMESPACE":     "ns",
		"SATELLE_DEV_OWNER_EMAIL":        "bob@example.com",
		"SATELLE_DEV_OWNER_PRINCIPAL":    "bob",
	}
	for _, empty := range []string{"SATELLE_DEV_OWNER_EMAIL", "SATELLE_DEV_OWNER_PRINCIPAL"} {
		getenv := func(k string) string {
			if k == empty {
				return ""
			}
			return settings[k]
		}
		var stderr bytes.Buffer
		err := run(context.Background(), []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "c", "--tls-key", "k", "--data", data, "--token-files"}, getenv, &stderr, &stderr)
		if err == nil || !strings.Contains(err.Error(), "SATELLE_DEV_OWNER_EMAIL and SATELLE_DEV_OWNER_PRINCIPAL") {
			t.Errorf("AC3: started with %s empty: %v", empty, err)
		}
	}
	var out bytes.Buffer
	for _, args := range [][]string{
		{"serve", "--data", data}, // neither TLS nor a proxy
		{"serve", "--behind-proxy", "--tls-cert", "c", "--tls-key", "k"}, // both
		{"serve", "--tls-cert", "c"},                                     // half a TLS pair
		{"serve", "extra"},
		{},
	} {
		if err := run(context.Background(), args, func(string) string { return "" }, &out, &out); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if err := run(context.Background(), []string{"version"}, nil, &out, &out); err != nil || !strings.HasPrefix(out.String(), "satelle-dev ") {
		t.Errorf("version: %v %q", err, out.String())
	}
}
