package factory_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWhetherASessionHadStartedIsKnownAfterAChangeOfTheProgram(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	for name, c := range map[string]struct{ began, older, want bool }{
		"it had started":                        {true, false, true},
		"it had not started":                    {false, false, false},
		"the earlier program did not record it": {false, true, true},
	} {
		c0 := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "claude"}, Exited: true, Answer: factory.Answer{Began: c.began}}
		hosttest.Must(t, os.MkdirAll(w.SessionDir(c0.Session), 0o755))
		p, err := c0.Recorded(w.Base(), &factory.Loans{})
		hosttest.Must(t, err)
		text, err := json.Marshal(p)
		hosttest.Must(t, err)
		if c.older {
			text = []byte(strings.Replace(string(text), `"Unbegun":true`, `"Unheard":true`, 1))
		}
		var kept factory.Process
		hosttest.Must(t, json.Unmarshal(text, &kept))
		again, err := kept.Child(w.Base())
		hosttest.Must(t, err)
		again.Log.Close()
		if again.Answer.Began != c.want {
			t.Errorf("%s: after the change the session had started: %t", name, again.Answer.Began)
		}
	}
}
