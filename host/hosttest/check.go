package hosttest

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) ChecksWith(script, more string) {
	w.T.Helper()
	w.Edit(factory.ConfigFile, "[machine]\n", "[machine]\ncheck = \"fit\"\n"+more)
	w.Put(map[string]string{"scripts/fit": script})
}

func (m *Member) Unpassed(want ...string) {
	m.T.Helper()
	m.Until("status names the machine and "+strings.Join(want, ", "), func() bool {
		now, err := m.Status(m.T.Context())
		Must(m.T, err)
		if len(want) == 0 {
			return len(now.Unpassed) == 0
		}
		return len(now.Unpassed) == 1 && slices.Equal(want, func() (all []string) {
			for _, l := range now.Unpassed[0].Lacks {
				all = append(all, l.What+": "+l.Why)
			}
			return all
		}())
	})
}

func PartOf(t *testing.T, c *cloud.Check, name string) cloud.Part {
	t.Helper()
	i := slices.IndexFunc(c.Parts, func(p cloud.Part) bool { return p.Name == name })
	if i < 0 {
		t.Fatalf("the check has no part %s: %+v", name, c)
	}
	return c.Parts[i]
}

func Ages(a *factory.Able, need string) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	found := a.Found[need]
	found.Again, found.Until = time.Now(), time.Now()
	a.Found[need] = found
}

func (w *Trial) NamesChecks(checks, more string, files map[string]string) {
	w.T.Helper()
	w.Edit(factory.ConfigFile, "[machine]\n", checks+"[machine]\n"+more)
	w.Put(files)
}

func Fails(result string) string {
	return "cat > /dev/null\necho '{\"type\":\"result\",\"is_error\":true,\"result\":\"'\"" + result + "\"'\"}'\nexit 1\n"
}

func (w *Trial) RaisesInEach() {
	w.T.Helper()
	for id, repository := range map[string]string{"sto_child": "child", "sto_factory": "factory", "sto_none": ""} {
		Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: repository}, Ann))
	}
}

func (w *Trial) GoesNowhere(when, id, because string) {
	w.T.Helper()
	for what, a := range WorkOf(id, "small") {
		w.GoesAs(when+": "+what+" of "+id, a, "", because)
		if _, why, _ := w.Assign(w.T.Context(), a); !strings.HasPrefix(why, factory.Nobody) {
			w.T.Errorf("%s: %s of %s waits because %q", when, what, id, why)
		}
	}
}

func (w *Trial) GoesHere(when string, ids ...string) {
	w.T.Helper()
	for _, id := range ids {
		for what, a := range WorkOf(id, "small") {
			w.GoesAs(when+": "+what+" of "+id, a, w.Me(), "")
		}
	}
}

const SomeAgent = "[can_run.roles]\norchestrator = []\ntester = [\"small\"]\nchecker = [{ gate = \"seen\" }]\nwriter = [\"written\"]\n[gates.seen]\ncommand = \"small\"\n" + OnlyRule

func SomeAgentWork(model string) map[string]string {
	return map[string]string{"workflows/rules.toml": SomeAgent, "workflows/written.toml": strings.Replace(Works, "\"small\"", "\"written\"", 1), "skills/do.md": "Do it.\n",
		factory.AgentsFile: strings.Replace(Coder, "model = \"coder\"", "model = \""+model+"\"", 1)}
}

func (w *Trial) CanRunByFile(roles ...string) {
	w.T.Helper()
	list, err := json.Marshal(roles)
	Must(w.T, err)
	w.Put(map[string]string{factory.MachinesFile: fmt.Sprintf("max_stories = 2\n[machines.%q]\ncan_run = %s\n", w.FullName(), list)})
}

const (
	SlowLogin = "could not hand over the login: the update_daemon_auth request to Grok's background service timed out after 30s"
	SlowModel = "slow-at-times"
)

func SlowAtTimes(t *testing.T, io int) *Trial {
	t.Helper()
	Proc(t)
	w := NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": Works, "skills/do.md": "Do it.\n",
		factory.AgentsFile: strings.Replace(Coder, "\"coder\"", "\""+SlowModel+"\"", 1) + "check = \"1h\"\n"})
	Must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, Ann))
	w.PressedBy(io)
	return w
}

func (w *Trial) PressedBy(io int) {
	w.T.Helper()
	Write(w.T, filepath.Join(factory.ProcDir, "pressure", "io"), fmt.Sprintf("some avg10=%d avg60=0.00 avg300=0.00 total=1\n", io))
	now := time.Now()
	w.Recall(now)
	Must(w.T, w.Measure(w.T.Context(), now))
}

func (w *Trial) Later(name string, by time.Duration) {
	w.T.Helper()
	kept, err := w.Results()
	Must(w.T, err)
	n := kept[name]
	n.Checked = n.Checked.Add(-by)
	kept[name] = n
	data, err := json.Marshal(kept)
	Must(w.T, err)
	Must(w.T, factory.WriteFile(w.Runtime(factory.ChecksFile), string(data)))
	w.Able.Mu.Lock()
	defer w.Able.Mu.Unlock()
	if at, ok := w.Able.Slow[name]; ok {
		w.Able.Slow[name] = at.Add(-by)
	}
	found := w.Able.Found[factory.AgentOf(name)]
	found.At, found.Again, found.Until = found.At.Add(-by), found.Again.Add(-by), found.Until.Add(-by)
	if !found.Late.IsZero() {
		found.Late = found.Late.Add(-by)
	}
	w.Able.Found[factory.AgentOf(name)] = found
}
