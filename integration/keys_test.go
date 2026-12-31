package integration

import (
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (m *machine) keyAlone(name string) (private, said string) {
	m.w.t.Helper()
	vault := filepath.Join(m.home, "vault-"+name)
	made := m.command("key", "new", name, "--work", "--factory", "trial", "--to", `umask 077; cat > "$VAULT"`)
	made.Env = append(slices.Clone(made.Env), "VAULT="+vault)
	out, err := made.CombinedOutput()
	if err != nil {
		m.w.t.Fatalf("the key %s is not made: %v\n%s", name, err, out)
	}
	if strings.Contains(string(out), "http") {
		m.w.t.Errorf("the key %s is made with the words\n%s", name, out)
	}
	return strings.TrimSpace(readIf(m.w.t, vault)), string(out)
}

func TestAnOrchestratorReplacesTheKeyOfItsMachinesWithNobodyPresent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	person := w.machine("laptop", w.newer)
	person.makeFactory("trial", map[string]string{"satelle.toml": settings("trial", "items = 1\nwork_grace = \"0s\""),
		"workflows/roles.toml": "[can_run.roles]\norchestrator = []\nworker = [\"small\"]\n"})
	person.login()
	person.ok("join", "--as", "lead", "--no-service")
	prime := w.container("prime", person.keyOf("trial", "leads"), "SATELLE_CAN_RUN=orchestrator")
	w.await("the container that leads is prime", func() bool { return prime.status().prime() })
	client := w.client()
	const members = "/f/trial/members"
	if done := w.browser.Submit(w.item(members), members, url.Values{"do": {"keys-on"}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the switch answers %d:\n%s", done.Status, done.Body)
	}

	does := func(m *machine, title string) {
		t.Helper()
		id := client.raises(map[string]any{"key": title, "title": title, "text": "Do it\nmake " + title + " made | changed", "repository": "trial"})
		w.await(title+" ends", func() bool { return prime.ended(id) })
		if did := prime.doers(id); len(did) == 0 || slices.ContainsFunc(did, func(d string) bool { return !strings.HasSuffix(d, " on "+m.worker()) }) {
			t.Errorf("of %s these were started: %q, and not all on %s", title, did, m.worker())
		}
	}
	first, said := person.keyAlone("first")
	old := w.container("old", first, "SATELLE_CAN_RUN=worker")
	does(old, "one")
	second, more := person.keyAlone("second")
	next := w.container("next", second, "SATELLE_CAN_RUN=worker")
	person.ok("key", "revoke", "first")
	w.await("the machine of the first key is refused", func() bool { return strings.Contains(old.serving.Said(), "is no longer good") })
	w.kill(old.serving)
	does(next, "two")

	for _, name := range []string{"first", "second"} {
		w.await("the log names the key "+name, func() bool {
			return slices.ContainsFunc(strings.Split(prime.ok("log"), "\n"), func(line string) bool {
				return strings.Contains(line, "made "+name) && strings.Contains(line, "and nobody confirmed it")
			})
		})
	}
	said += more + prime.ok("log") + strings.Join(prime.entries(), "\n") + person.ok("key", "ls") + w.open("/settings")
	said += prime.serving.Said() + old.serving.Said() + next.serving.Said()
	for _, s := range w.services {
		said += s.program.Said()
	}
	for _, private := range []string{first, second} {
		if private == "" || strings.Contains(said, private) {
			t.Error("the command did not get the private half, or it is shown elsewhere")
		}
	}
}
