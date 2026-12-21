package replica

import (
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func TestAReplicaActsWithTheHostsOneSignIn(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	exp := time.Now().Add(time.Hour).UTC()
	for _, c := range []hub.Credential{
		{Resource: "https://hub.example/v1", Principal: "bob", Kind: hub.KindPerson, AccessToken: "sdat_bob", Expires: exp},
		{Resource: "https://hub.example/v1", Principal: "worker", Kind: hub.KindDevice, Host: "box", AccessToken: "sdat_worker", Expires: exp},
	} {
		if err := hub.SaveCredential(c); err != nil {
			t.Fatal(err)
		}
		for _, joined := range []string{"", "worker", "bob"} {
			r := &remote{url: "https://hub.example", principal: joined}
			if _, cred, err := r.signIn(); err != nil || cred.AccessToken != c.AccessToken {
				t.Errorf("a replica joined as %q acts as %q (%v), want the host's sign-in %q", joined, cred.Principal, err, c.Principal)
			}
		}
	}
}
