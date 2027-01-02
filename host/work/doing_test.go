package work_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestASecretInACommandOrAPrintedLineIsHiddenInWhatIsSeen(t *testing.T) {
	const secret = "s3cret-of-what-is-seen-4711"
	factory.Conceal(secret)
	w := hosttest.NewTrial(t)
	agent := w.Puts(1, w.AgentIs("claude"))
	hosttest.Prints(agent, `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"`+strings.Repeat("a", 80)+` `+secret+`"}}]}}`)
	script := w.Puts(2, &factory.Child{Scratch: t.TempDir()})
	out := filepath.Join(script.Scratch, "out")
	seen := func(want string) {
		t.Helper()
		all := w.Doing(time.Now())
		if len(all) != 2 || all[1].What != want {
			t.Errorf("it is seen as %+v", all)
		}
		hosttest.Must(t, w.NoteDoing())
		p, err := agent.Recorded(w.Base(), &factory.Loans{})
		hosttest.Must(t, err)
		handed, err := json.Marshal(p)
		hosttest.Must(t, err)
		for where, text := range map[string]string{"the file for the screen": hosttest.Read(t, w.Runtime(), work.DoingFile), "the offer": offertest.Text(w.Offer(t.Context())), "the record for the next program": string(handed)} {
			if !strings.Contains(text, "aaa") || strings.Contains(text, secret[:4]) {
				t.Errorf("%s holds the secret, or not what is done: %s", where, text)
			}
		}
	}
	hosttest.Write(t, out, "it is "+secret+"\n")
	seen("it is " + factory.Hidden)
	const given = "s3cret-of-the-server-2718"
	script.SignIn = t.TempDir()
	hosttest.Write(t, filepath.Join(script.SignIn, "call-1", factory.GhToken), given)
	hosttest.Write(t, out, "it is now "+given+"\n")
	seen("it is now " + factory.Hidden)
	hosttest.Write(t, out, "done\nit is "+secret[:12])
	seen("done")
	w.Share.Hands = w.Share.Hands[:1]
	if all := w.Doing(time.Now()); all[0].What != "runs "+strings.Repeat("a", 80)+" "+factory.Hidden {
		t.Errorf("alone it is seen as %+v", all)
	}
	w.Share.Hands = nil
	hosttest.Must(t, w.NoteDoing())
	if factory.Exists(w.Runtime(work.DoingFile)) {
		t.Error("what was done is still said when nothing runs")
	}
}

func TestWhatRunsOnAnotherMachineIsSeenAndOnlyTheLastIsKept(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	long := strings.Repeat("y", 150)
	fl := s.Fleet(2, "", map[string]string{"small.toml": strings.Replace(hosttest.OneStep, `"small"`+"\npass", `"talk"`+"\npass", 1)}, map[string]string{
		"talk": "echo said first\nwhile [ ! -e $stage/next ]; do sleep 0.1; done\necho then " + long + "\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	var mu sync.Mutex
	paths := map[string]bool{}
	asked := func(r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		if bytes.Contains(data, []byte("said first")) || bytes.Contains(data, []byte("then yyy")) {
			mu.Lock()
			defer mu.Unlock()
			paths[r.URL.Path] = true
		}
	}
	b.Asked.Store(&asked)
	for i, id := range []string{"sto_1", "sto_2"} {
		a.RaiseAt(id)
		a.Until(id+" is begun", a.Started(id))
		if who := a.Runs(id); who != fmt.Sprintf("host %d", i+1) {
			t.Fatalf("%s is with %s", id, who)
		}
	}
	view := a.LiveView()
	sees := func(want string) {
		t.Helper()
		a.Until("the other machine is seen at "+want, func() bool {
			l := a.Lives(view)
			for _, v := range l.Views {
				for _, e := range v.Entries {
					if e.ID == "sto_2" && len(e.Runs) == 1 {
						return l.Does[e.Runs[0].Event].What == want
					}
				}
			}
			return false
		})
	}
	sees("said first")
	hosttest.Write(t, filepath.Join(fl.Folder, "next"), "")
	sees(("then " + long)[:factory.ShownMost])
	kept := hosttest.Column(t, s.Owner, "SELECT offer::text FROM cloud.hosts WHERE host = 2")
	var o factory.Offer
	hosttest.Must(t, json.Unmarshal([]byte(kept[0]), &o))
	if len(kept) != 1 || len(o.Does) != 1 || len(o.Does[0].What) != factory.ShownMost || strings.Contains(kept[0], "said first") {
		t.Errorf("the server keeps %q", kept)
	}
	mu.Lock()
	if len(paths) != 1 || !paths[cloud.PrimePath] {
		t.Errorf("what is done goes to %v, and not only with the beat", paths)
	}
	mu.Unlock()
	for _, e := range a.Events0() {
		if strings.Contains(e.Evidence, "said first") || strings.Contains(e.Evidence, "yyy") {
			t.Errorf("the ledger holds what is done: %+v", e)
		}
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open"), "")
}
