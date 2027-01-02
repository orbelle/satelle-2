package factory_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestASessionIsLetGoWithTheReasonWhenWhatIsLeftCannotBeTold(t *testing.T) {
	testutil.Beside(t)
	const call = `{"session_id":"s-1"}`
	halted := func(context.Context, string) ([]engine.Remaining, error) {
		return []engine.Remaining{{Keys: []string{"sto_1 4"}, Item: "sto_1", Step: "plan", Says: "it waits"}}, nil
	}
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	for name, c := range map[string]struct {
		call  string
		limit time.Duration
		look  func(root string) factory.Remains
		want  string
	}{
		"a ledger that cannot be read": {call, time.Minute, func(root string) factory.Remains {
			hosttest.Write(t, filepath.Join(root, factory.Folder, "runtime", "ledger.db"), "no ledger")
			return func(ctx context.Context, _ string) ([]engine.Remaining, error) {
				f, err := factory.Read(root, &factory.Opener{Ends: ctx})
				if err == nil {
					f.Close()
				}
				return nil, err
			}
		}, "database"},
		"a look that does not end": {call, time.Millisecond, func(string) factory.Remains {
			return func(context.Context, string) ([]engine.Remaining, error) { <-never; return nil, nil }
		}, "did not end within 1ms"},
		"a note that cannot be kept": {call, time.Minute, func(root string) factory.Remains {
			hosttest.Write(t, filepath.Join(root, factory.Folder, "runtime", factory.ToldFiles), "no folder")
			return halted
		}, factory.ToldFiles},
		"a call without a session": {`{}`, time.Minute, func(string) factory.Remains { return halted }, "names no session"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			root := t.TempDir()
			hosttest.Write(t, filepath.Join(root, factory.Folder, factory.ConfigFile), "name = \"trial\"\n")
			hosttest.Must(t, os.MkdirAll(filepath.Join(root, factory.Folder, "runtime"), 0o700))
			var out strings.Builder
			err := (&factory.Factory{Root: root}).HoldsBack(t.Context(), strings.NewReader(c.call), &out, c.limit, c.look(root))
			hosttest.Holds(t, err, "the session is let go")
			hosttest.Holds(t, err, c.want)
			if out.Len() != 0 || strings.Contains(err.Error(), "\n") {
				t.Errorf("it says %q and %v", out.String(), err)
			}
		})
	}
}
