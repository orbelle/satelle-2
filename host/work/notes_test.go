package work_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	anAct   = `{"tool_calls":[{"tool_name":"Bash"},{"tool_name":"Read"}]}`
	lastAct = `{"tool_calls":[{"tool_name":"StructuredOutput"}]}`
)

func hands(t *testing.T, line, input string) (said string, code int) {
	t.Helper()
	cmd := exec.Command("sh", "-c", line)
	cmd.Stdin = strings.NewReader(input)
	var fault bytes.Buffer
	cmd.Stderr = &fault
	out, _ := cmd.Output()
	if len(out) == 0 {
		return "", cmd.ProcessState.ExitCode()
	}
	var told struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	hosttest.Must(t, json.Unmarshal(out, &told))
	if told.HookSpecificOutput.HookEventName != "PostToolBatch" || fault.Len() != 0 {
		t.Fatalf("the agent program is told %s%s", out, fault.String())
	}
	return told.HookSpecificOutput.AdditionalContext, cmd.ProcessState.ExitCode()
}

func TestOnlyAnAgentThatDoesTheWorkIsGivenNotesAndNoReaderOfAGate(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	w.Recorded("sto_1")
	note, err := w.Tell("sto_1", "Mind the margin", hosttest.Lead)
	hosttest.Must(t, err)
	for kind, given := range map[engine.Kind]bool{engine.KindAgent: true, engine.KindCold: false} {
		_, _, s, err := w.Session(t.Context(), engine.Action{Item: "sto_1", Kind: kind, Agent: "coder", Family: "claude", Revision: w.RevisionOf("sto_1")})
		hosttest.Must(t, err)
		want := fmt.Sprintf(" give-notes claude %s sto_1 %s %d || exit 1", factory.Word(w.Root), s.ID, note)
		if args := strings.Join(factory.Claude.Args(s), " "); strings.Contains(args, want) != given || strings.Contains(args, "PostToolBatch") != given {
			t.Errorf("a session of kind %s is started with %s", kind, args)
		}
	}
}

func TestALongNoteIsGivenWholeInPartsThatTheAgentProgramTakes(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	line := w.AtWork("sto_1")
	text := strings.Repeat("Mind the 🧵 margin\n\n", 700) + strings.Repeat("🧵", 4000) + "\nto its end"
	_, err := w.Tell("sto_1", text, hosttest.Lead)
	hosttest.Must(t, err)
	var whole strings.Builder
	calls := 0
	for {
		said, code := hands(t, line, anAct)
		if code != 0 {
			t.Fatalf("it ended with %d", code)
		}
		if said == "" {
			break
		}
		if n := len(utf16.Encode([]rune(said))); n > 10000 {
			t.Errorf("%d characters are given at once", n)
		}
		if n := len(givenHere(w)); n != 0 && whole.Len() == 0 {
			t.Errorf("after the first part %d notes count as given", n)
		}
		blocks := strings.Split(said, "\n\n")
		if blocks[0] != "# Notes of the orchestrator for the agent that works on this item" || len(blocks)%2 != 1 {
			t.Fatalf("it is given\n%s", said)
		}
		for i := 1; i < len(blocks); i += 2 {
			if !strings.Contains(blocks[i], ", part ") || !strings.Contains(blocks[i], ` from "claude", at `) {
				t.Errorf("a part is headed %q", blocks[i])
			}
			whole.WriteString(strings.ReplaceAll(strings.TrimPrefix(blocks[i+1], "> "), "\n> ", "\n"))
		}
		calls++
	}
	if calls < 2 || whole.String() != text {
		t.Errorf("in %d calls it is given %d bytes of %d", calls, whole.Len(), len(text))
	}
	if n := len(givenHere(w)); n != 1 {
		t.Errorf("after the last part %d notes count as given", n)
	}
	hosttest.Must(t, w.NoteGivens([]cloud.Host{{Machine: "nut", This: true}}))
	it, err := w.Item("sto_1")
	hosttest.Must(t, err)
	if it.Wishes[0].Given.IsZero() || len(givenHere(w)) != 0 {
		t.Errorf("the ledger holds %v, and %d wait for it", it.Wishes[0].Given, len(givenHere(w)))
	}
}

func givenHere(w *hosttest.Trial) []factory.GivenNote {
	w.T.Helper()
	notes, err := w.Givens()
	hosttest.Must(w.T, err)
	return notes
}

func TestANoteThatCannotBeHandedOnStopsNothingAndIsNotCalledGiven(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	line := w.AtWork("sto_1")
	_, err := w.Tell("sto_1", "Mind the margin", hosttest.Lead)
	hosttest.Must(t, err)
	quiet := func(what, input string, want int) {
		t.Helper()
		if said, code := hands(t, line, input); said != "" || code != want {
			t.Errorf("%s: it ends with %d and says %q", what, code, said)
		}
	}
	quiet("input that is no JSON", "no call", 1)
	quiet("the last act", lastAct, 0)
	ledger := w.Runtime("ledger.db")
	hosttest.Must(t, os.Rename(ledger, ledger+".away"))
	quiet("no ledger", anAct, 1)
	hosttest.Must(t, os.Rename(ledger+".away", ledger))

	read, closed, err := os.Pipe()
	hosttest.Must(t, err)
	hosttest.Must(t, read.Close())
	cmd := exec.Command("sh", "-c", line)
	cmd.Stdin, cmd.Stdout = strings.NewReader(anAct), closed
	cmd.Run()
	hosttest.Must(t, closed.Close())
	if code := cmd.ProcessState.ExitCode(); code != 1 {
		t.Errorf("when nobody reads it, it ends with %d", code)
	}
	if n := len(givenHere(w)); n != 0 {
		t.Errorf("%d notes count as given", n)
	}
	if said, code := hands(t, line, anAct); code != 0 || !strings.HasSuffix(said, "\n\n> Mind the margin") {
		t.Errorf("the next act ends with %d and is given %q", code, said)
	}
	if n := len(givenHere(w)); n != 1 {
		t.Errorf("after that %d notes count as given", n)
	}
}

func TestANoteReachesAnAgentThatWorksOnAnotherMachineAndTheLedgerSaysSoOnce(t *testing.T) {
	testutil.Beside(t)
	out := t.TempDir()
	hosttest.RunsAs(t, "noted-at-work", `prompt=$(cat)
case $prompt in *"- item: sto_"*)
	for given; do
		case $given in *PostToolBatch*) hook=$(printf '%s\n' "$given" | sed 's/.*"command":"\([^"]*\)".*/\1/') ;; esac
	done
	echo > "`+out+`/started-$SATELLE_ITEM"
	said=
	while [ -z "$said" ]; do
		sleep 0.1
		said=$(echo '`+anAct+`' | sh -c "$hook")
	done
	printf '%s' "$said" > "`+out+`/said-$SATELLE_ITEM" ;;
esac
echo '{"type":"result","is_error":false,"structured_output":{"verdict":"passed","reason":"ok"}}'
`)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"small.toml": hosttest.Works, "../skills/do.md": "Do it.\n",
		"../agents.toml": "[agents.coder]\nprogram = \"claude\"\nmodel = \"noted-at-work\"\nfamily = \"one\"\nlimit = \"2m\"\n"}, nil)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	works := func(id string) func() bool {
		return func() bool { return factory.Exists(filepath.Join(out, "started-"+id)) }
	}
	a.RaiseAt("sto_1")
	a.Until("an agent works on the first", works("sto_1"))
	a.RaiseAt("sto_2")
	a.Until("an agent works on the second", works("sto_2"))
	for _, id := range []string{"sto_1", "sto_2"} {
		_, err := a.Tell(id, "Mind the margin of "+id, hosttest.Lead)
		hosttest.Must(t, err)
	}
	given := func(id string) (hosts []string) {
		for _, e := range a.Events0() {
			if e.Operation == engine.OpNoteGiven && e.Subject == id {
				hosts = append(hosts, e.Host)
			}
		}
		return hosts
	}
	files := func() int { found, _ := filepath.Glob(b.Runtime("given", "*")); return len(found) }
	a.Until("both notes are in the ledger as given", func() bool { return len(given("sto_1")) != 0 && len(given("sto_2")) != 0 })
	a.Until("both end", func() bool { return a.Ended("sto_1") && a.Ended("sto_2") })
	b.Until("its file is gone", func() bool { return files() == 0 })
	time.Sleep(factory.Again + factory.Every)
	workers := map[string]bool{}
	for _, id := range []string{"sto_1", "sto_2"} {
		at := given(id)
		if len(at) != 1 {
			t.Errorf("the note of %s is noted as given at %q", id, at)
		}
		workers[cmp.Or(at...)] = true
		if said := hosttest.Read(t, out, "said-"+id); strings.Count(said, "Mind the margin of ") != 1 || !strings.Contains(said, "Mind the margin of "+id) {
			t.Errorf("the agent of %s is given %s", id, said)
		}
	}
	if len(workers) != 2 {
		t.Errorf("both agents worked at %v", workers)
	}
}
