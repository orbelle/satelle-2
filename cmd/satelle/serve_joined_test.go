package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC3AJoinedServeMintsLeaseCredentialsFromTheDriverPrincipalsDeviceGrantOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const url = "https://hub.example"
	login := policy.HubSettings{Hub: url, CA: "/ca.pem", Auth: policy.AuthLogin}
	if _, err := leaseMinter(login, "driver"); err == nil || !strings.Contains(err.Error(), "--device --as driver") {
		t.Fatalf("AC3: a sign-in checkout with no device grant drives: %v", err)
	}
	if m, err := leaseMinter(policy.HubSettings{Hub: url, TokenFile: "/token"}, "driver"); err != nil || m != nil {
		t.Fatalf("AC3: a token-file checkout mints %v, %v", m, err)
	}
	if err := hub.SaveCredential(hub.Credential{Resource: url + "/v1", Principal: "driver", Kind: hub.KindPerson, AccessToken: "sdat_person"}); err != nil {
		t.Fatal(err)
	}
	if _, err := leaseMinter(login, "driver"); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "person sign-in") {
		t.Fatalf("AC3: a person's sign-in drives: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := hub.SaveCredential(hub.Credential{Resource: url + "/v1", Principal: "driver", Kind: hub.KindDevice, AccessToken: "sdat_device"}); err != nil {
		t.Fatal(err)
	}
	m, err := leaseMinter(login, "driver")
	if err != nil {
		t.Fatal(err)
	}
	if x, ok := m.(hub.LeaseExchange); !ok || x != (hub.LeaseExchange{Hub: url, CA: "/ca.pem", Driver: "driver"}) {
		t.Fatalf("AC3: the minter is %#v, not the driver principal's exchange", m)
	}
}
