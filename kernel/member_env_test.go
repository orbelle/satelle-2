package kernel

import (
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestAC1AMembersDeclaredEnvironmentDecodesAndValidates(t *testing.T) {
	var r Repository
	src := "[members.infra]\norigin = \"git@github.com:o/infra.git\"\n[members.infra.env]\nFLY_APP = \"satelle-2-server\"\nDEPLOY_REGION = \"syd\"\n"
	if err := toml.Unmarshal([]byte(src), &r); err != nil {
		t.Fatal(err)
	}
	m := r.Members["infra"]
	if m.Env["FLY_APP"] != "satelle-2-server" || m.Env["DEPLOY_REGION"] != "syd" {
		t.Fatalf("AC1: the member's environment decoded as %v", m.Env)
	}
	if ds := diagnoseMemberEnv("infra", m); len(ds) != 0 {
		t.Fatalf("AC1: a valid environment refused: %+v", ds)
	}
	for key, want := range map[string]string{
		"1BAD":          "is not an environment variable name",
		"HAS SPACE":     "is not an environment variable name",
		"A=B":           "is not an environment variable name",
		"SATELLE_SHA":   "is set by Satelle",
		"GIT_DIR":       "is set by Satelle",
		"GIT_WORK_TREE": "is set by Satelle",
	} {
		ds := diagnoseMemberEnv("infra", Member{Env: map[string]string{key: "x"}})
		if len(ds) != 1 || ds[0].Location != "members.infra.env."+key || !strings.Contains(ds[0].Message, want) {
			t.Fatalf("AC1: env %q: %+v", key, ds)
		}
	}
	if ds := diagnoseMemberEnv("infra", Member{Env: map[string]string{"OK": "a\x00b"}}); len(ds) != 1 {
		t.Fatalf("AC1: a NUL in a value: %+v", ds)
	}
}
