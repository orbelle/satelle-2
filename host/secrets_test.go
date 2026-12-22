package host

import (
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestEveryFormOfASecretIsHidden(t *testing.T) {
	t.Setenv("TRIAL_PASSWORD", "one\"two<three")
	t.Setenv("TRIAL_Api_Key", "first line of it\nsecond line of it\nend")
	t.Setenv("TRIAL_SECRET", "short")
	t.Setenv("TRIAL_COLOUR", "aquamarine")
	for text, want := range map[string]string{
		"a one\"two<three b":             "a [hidden] b",
		`a one\"two\u003cthree b`:        "a [hidden] b",
		"x second line of it":            "x [hidden]",
		`first line of it\nsecond line`:  `[hidden]\nsecond line`,
		"a short stay in aquamarine end": "a short stay in aquamarine end",
	} {
		if got := veil(text); got != want {
			t.Errorf("%q became %q and not %q", text, got, want)
		}
	}
	if veiled(nil) != nil || veiled(errors.New("x second line of it")).Error() != "x [hidden]" {
		t.Error("an error is not veiled")
	}
}

func TestAPromptHoldsNoSecret(t *testing.T) {
	w := newTrial(t)
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	r := w.ask(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, session{id: "s", dir: w.child, prompt: "use s3cret-value-1234\n"}, nil)
	if got := read(t, w.sessionDir("s"), "prompt.md"); r.Verdict != engine.Passed || got != "use [hidden]\n" {
		t.Fatalf("%+v was told %q", r, got)
	}
}
