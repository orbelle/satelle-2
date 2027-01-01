package hosttest

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const PlacesFlow = `name = "small"
start = "first"

[steps.first]
command = "small"
pass = "second"

[steps.second]
command = "small"
pass = "ready"

[steps.ready]
queue = "train"
pass = "last"
fail = "second"

[steps.last]
end = true

[queues.train]
workflow = "train"
start = "auto"
min = 1

[workflows]
default = "small"
`

func (w *Trial) CarryKinds(id string, kinds ...engine.Kind) {
	w.T.Helper()
	for _, kind := range kinds {
		due, err := w.Book.Due()
		Must(w.T, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool {
			return a.Kind == kind && (a.Item == id || a.Kind == engine.KindTask)
		})
		if i < 0 {
			w.T.Fatalf("no %s is due for %s: %+v", kind, id, due)
		}
		a := due[i]
		if kind == engine.KindTask {
			a.Item = id
		}
		Must(w.T, w.Book.Do(a, factory.Satelle, factory.Worker))
		if kind == engine.KindCommand {
			Must(w.T, w.Book.Finish(a.Answer(engine.Passed, ""), factory.Satelle))
		}
	}
}

func (w *Trial) ListedAs(id string) (views []engine.Entry, in []string, lines map[string][]factory.Line) {
	w.T.Helper()
	s, err := w.Status(w.T.Context())
	Must(w.T, err)
	for _, v := range s.Views {
		for _, e := range v.Entries {
			if e.ID == id {
				views, in = append(views, e), append(in, v.Kind)
			}
		}
	}
	lines = map[string][]factory.Line{}
	for kind, all := range map[string][]factory.Line{"orchestrator": s.Orchestrator, "person": s.Person, "waits": slices.Concat(s.Waits, s.Places)} {
		for _, l := range all {
			if l.Item == id {
				lines[kind] = append(lines[kind], l)
			}
		}
	}
	return views, in, lines
}

func (w *Trial) OfferedOf(id string) (all []engine.Offered) {
	w.T.Helper()
	all, err := w.Offers(Ann)
	Must(w.T, err)
	return slices.DeleteFunc(all, func(o engine.Offered) bool { return o.Item != id })
}

func (m *Member) StatusOfServer() map[string]any {
	m.T.Helper()
	s, err := client.SignedIn(m.Server)
	Must(m.T, err)
	answer, err := s.Query(m.T.Context(), "trial", json.RawMessage(`{"version":1,"parts":{"status":{}}}`))
	Must(m.T, err)
	var said struct {
		Parts map[string]struct{ Rows []map[string]any }
	}
	Must(m.T, json.Unmarshal(answer, &said))
	if len(said.Parts["status"].Rows) != 1 {
		m.T.Fatalf("the server answers %s", answer)
	}
	return said.Parts["status"].Rows[0]
}

func (m *Member) statusOfMachine() map[string]any {
	m.T.Helper()
	now, err := m.Status(m.T.Context())
	Must(m.T, err)
	data, err := json.Marshal(now)
	Must(m.T, err)
	fields, found := map[string]any{}, map[string]any{}
	Must(m.T, json.Unmarshal(data, &fields))
	for _, itself := range []string{"Name", "Version", "Serves", "Newer", "Serving", "Change", "Items", "Agents", "Machine", "Stories", "Type", "Tags", "RunMemory", "CanRun", "Offers", "Shared", "Service", "Unread", "Replaced", "Lacks"} {
		delete(fields, itself)
	}
	joined := fields["Joined"].(map[string]any)
	for _, itself := range []string{"Server", "Name", "Page", "SignedIn", "Key", "Unsent", "Fault", "Others", "Away", "Until", "Started", "Removed"} {
		delete(joined, itself)
	}
	for name, value := range fields {
		if list, is := value.([]any); value != nil && (!is || len(list) != 0) {
			found[strings.ToLower(regexp.MustCompile(`([a-z])([A-Z])`).ReplaceAllString(name, "${1}_$2"))] = value
		}
	}
	return found
}

func withoutBeats(status map[string]any) map[string]any {
	joined, _ := status["joined"].(map[string]any)
	hosts, _ := joined["Hosts"].([]any)
	for _, h := range hosts {
		host := h.(map[string]any)
		delete(host, "seen")
		if offer, is := host["offer"].(map[string]any); is {
			delete(offer, "does")
		}
	}
	return status
}

func (m *Member) AgreesWithTheServer(when string, want ...string) {
	m.T.Helper()
	var differs string
	defer func() {
		if differs != "" {
			m.T.Logf("%s:%s", when, differs)
		}
	}()
	m.Until("the server says of the factory what status says, "+when, func() bool {
		differs = ""
		machine, server := withoutBeats(m.statusOfMachine()), withoutBeats(m.StatusOfServer())
		for _, name := range want {
			if server[name] == nil {
				differs += "\nthe server says nothing of " + name
			}
		}
		names := maps.Clone(machine)
		maps.Copy(names, server)
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if !reflect.DeepEqual(machine[name], server[name]) {
				one, _ := json.Marshal(machine[name])
				other, _ := json.Marshal(server[name])
				differs += fmt.Sprintf("\n%s\n  machine %s\n  server  %s", name, one, other)
			}
		}
		return differs == ""
	})
}
