package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAMachineSaysWhenItHoldsSomethingThatWasNotSent(t *testing.T) {
	testutil.Beside(t)
	puts := func(w *hosttest.Trial, kind, name, text string) string {
		hosttest.Must(t, os.MkdirAll(w.Runtime(kind), 0o700))
		hosttest.Write(t, w.Runtime(kind, name+".json"), text)
		return w.Runtime(kind, name+".json")
	}
	cases := map[string]func(w *hosttest.Trial) (want string){
		"nothing": func(*hosttest.Trial) string { return "" },
		"a commit": func(w *hosttest.Trial) string {
			p := w.Story("sto_1", "child")
			hosttest.Must(t, w.SetJoined(func(j *factory.Membership) *factory.Membership { j.Sent, _ = w.Store.Last(); return j }))
			hosttest.Git(t, w.Child, "remote", "add", "origin", filepath.Join(t.TempDir(), "nowhere.git"))
			if err := w.Factory.Brings(t.Context(), p, p.Commit(t.Context(), "HEAD")); err == nil {
				t.Error("the push did not fail")
			}
			return "the commits of sto_1 at the git remote of repository child: "
		},
		"an event": func(w *hosttest.Trial) string {
			hosttest.Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, hosttest.Ann))
			return " of the ledger"
		},
		"a story": func(w *hosttest.Trial) string {
			puts(w, "kept", "sto_9", `{"ID":"sto_9"}`)
			return "story sto_9"
		},
		"a refusal and one that cannot be read": func(w *hosttest.Trial) string {
			puts(w, "refused", "one", `{"ID":"one","By":"ann","Act":"apply","Reason":"no"}`)
			return puts(w, "refused", "another", "{")
		},
	}
	for _, kind := range []string{"refused", "given", "exceptions", "kept"} {
		cases["a file of "+kind+" that cannot be read"] = func(w *hosttest.Trial) string { return puts(w, kind, "one", "{") }
	}
	for name, does := range cases {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			last, err := w.Store.Last()
			hosttest.Must(t, err)
			hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
				return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Sent: last}
			}))
			want := does(w)
			o := w.Offer(t.Context()).Said()
			if (o.Unsent == "") != (want == "") || !strings.Contains(o.Unsent, want) {
				t.Errorf("it says %q, and not %q", o.Unsent, want)
			}
			if told := len(o.Refused) == 1; told != (name == "a refusal and one that cannot be read") {
				t.Errorf("it tells the refusals %+v", o.Refused)
			}
		})
	}
}
