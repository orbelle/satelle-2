package factory_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestATalkNamesAnAgentAndASkillThatTheFactoryHolds(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Advising(t)
	for from, want := range map[string]string{`agent = "adviser"`: "nobody", `skill = "advise"`: "nothing"} {
		to := from[:strings.Index(from, `"`)] + fmt.Sprintf("%q", want)
		m.Edit("workflows/rules.toml", from, to)
		hosttest.Git(t, m.Root, "commit", "--quiet", "-am", "Another")
		if _, err := m.Apply(t.Context(), factory.Caller{Actor: hosttest.Ann}, factory.Exception{}); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "requests.talk") {
			t.Errorf("with %s it is applied, or says %v", to, err)
		}
		m.Edit("workflows/rules.toml", to, from)
	}
}
