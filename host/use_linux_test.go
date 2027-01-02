package host

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWhatARunStartedCountsForItsFactoryAlsoWhenItLeftItsGroup(t *testing.T) {
	ownFolder(t)
	calm := procDir
	procDir = "/proc"
	t.Cleanup(func() { procDir = calm })
	at := t.TempDir()
	one, two := newSmall(t), newSmall(t)
	p := newPool(t, nil).joined(one.Root, two.Root)
	one.lentBy(p.places)
	one.put(map[string]string{"scripts/hold": `#!/bin/sh
(setsid sh -c 'held=$(head -c 80000000 /dev/zero | tr "\0" a); echo "$PPID" > "$1/began"; while :; do :; done' sh "` + at + `" > /dev/null 2>&1 &)
while test ! -e "` + at + `/open"; do sleep 0.1; done
`})
	over := make(chan error, 1)
	go func() {
		r, err := one.runsScript(t.Context(), filepath.Join(one.Root, folder), nil, nil, false, "hold")
		if err == nil && r.Verdict != engine.Passed {
			t.Errorf("the run ends with %s: %s", r.Verdict, r.Reason)
		}
		over <- err
	}()
	until := func(what string, done func() bool) {
		t.Helper()
		testutil.Until(t, 20*time.Millisecond, what, done, nil)
	}
	until("the program that left its group holds its memory", func() bool { return exists(filepath.Join(at, "began")) })
	reads := func() (here, there cloud.Use) {
		t.Helper()
		p.mu.Lock()
		defer p.mu.Unlock()
		p.divides(time.Now())
		return p.uses[one.Root], p.uses[two.Root]
	}
	here, there := reads()
	if here.Memory == nil || *here.Memory < 70<<20 || there.Memory == nil || *there.Memory != 0 {
		t.Errorf("it holds 80 MB, and its factory uses %v, and the other %v", here, there)
	}
	until("its factory uses a processor", func() bool {
		here, there = reads()
		return here.Processors != nil && *here.Processors > 0
	})
	if there.Processors == nil || *there.Processors != 0 {
		t.Errorf("the other factory uses %v", there)
	}
	must(t, os.WriteFile(filepath.Join(at, "open"), nil, 0o600))
	must(t, <-over)
	if spent := p.meter.spent.take()[one.Root]; len(spent) != 1 {
		t.Errorf("of the run that ended this is counted: %v", spent)
	}
}
