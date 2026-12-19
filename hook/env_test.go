package hook

import "testing"

const factEnv = "SATELLE_TEST_FACT"

func (e Env) fact() string { return e.Var(factEnv) }

func TestAC2ASessionFactIsReadFromTheEnvironmentWithoutAnEnvField(t *testing.T) {
	env := map[string]string{factEnv: "seen"}
	if got := (Env{Getenv: func(name string) string { return env[name] }}).fact(); got != "seen" {
		t.Fatalf("fact %q", got)
	}
	if got := (Env{}).fact(); got != "" {
		t.Fatalf("an Env built without the environment reads %q", got)
	}
}
