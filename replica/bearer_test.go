package replica

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

// AC3 (story sto_454b688c): a replica uses the hubs.toml entry of the
// principal it joined as, so a checkout joined by a device sign-in for
// worker acts as worker on a host that also holds a person's sign-in; with
// no joined principal it uses the resource's default entry.
func TestBearerUsesJoinedPrincipal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	exp := time.Now().Add(time.Hour).UTC()
	for _, c := range []hub.Credential{
		{Resource: "https://hub.example/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: "sdat_bob", Expires: exp},
		{Resource: "https://hub.example/v1", Principal: "worker", Kind: hub.KindDevice, Host: "box", AccessToken: "sdat_worker", Expires: exp},
	} {
		if err := hub.SaveCredential(c); err != nil {
			t.Fatal(err)
		}
	}
	for principal, want := range map[string]string{"worker": "sdat_worker", "bob": "sdat_bob", "": "sdat_bob", "gone": "sdat_bob"} {
		r := &remote{url: "https://hub.example", principal: principal}
		if _, cred, err := r.signIn(); err != nil || cred.AccessToken != want {
			got := cred.AccessToken
			t.Errorf("AC3: replica joined as %q uses %q (%v), want %q", principal, got, err, want)
		}
	}
}
