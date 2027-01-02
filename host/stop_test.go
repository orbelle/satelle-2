package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestASessionIsLetGoWithTheReasonWhenWhatIsLeftCannotBeTold(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		const call = `{"session_id":"s-1"}`
		halted := func(context.Context, string) ([]engine.Remaining, error) {
			return []engine.Remaining{{Keys: []string{"sto_1 4"}, Item: "sto_1", Step: "plan", Says: "it waits"}}, nil
		}
		never := make(chan struct{})
		t.Cleanup(func() { close(never) })
		for name, c := range map[string]struct {
			call  string
			limit time.Duration
			look  func(root string) remains
			want  string
		}{
			"a ledger that cannot be read": {call, time.Minute, func(root string) remains {
				write(t, filepath.Join(root, folder, "runtime", "ledger.db"), "no ledger")
				return func(ctx context.Context, _ string) ([]engine.Remaining, error) {
					f, err := Read(root, &Opener{Ends: ctx})
					if err == nil {
						f.Close()
					}
					return nil, err
				}
			}, "database"},
			"a look that does not end": {call, time.Millisecond, func(string) remains {
				return func(context.Context, string) ([]engine.Remaining, error) { <-never; return nil, nil }
			}, "did not end within 1ms"},
			"a note that cannot be kept": {call, time.Minute, func(root string) remains {
				write(t, filepath.Join(root, folder, "runtime", toldFiles), "no folder")
				return halted
			}, toldFiles},
			"a call without a session": {`{}`, time.Minute, func(string) remains { return halted }, "names no session"},
		} {
			asPart(t, name, func(t *testing.T) {
				root := t.TempDir()
				write(t, filepath.Join(root, folder, configFile), "name = \"trial\"\n")
				must(t, os.MkdirAll(filepath.Join(root, folder, "runtime"), 0o700))
				var out strings.Builder
				err := (&Factory{Root: root}).holdsBack(t.Context(), strings.NewReader(c.call), &out, c.limit, c.look(root))
				holds(t, err, "the session is let go")
				holds(t, err, c.want)
				if out.Len() != 0 || strings.Contains(err.Error(), "\n") {
					t.Errorf("it says %q and %v", out.String(), err)
				}
			})
		}
	})
}
