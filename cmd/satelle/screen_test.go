package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func ago(d time.Duration) *time.Time {
	at := time.Now().Add(-d)
	return &at
}

func busy() host.Status {
	return host.Status{Name: "trial", Version: version(), Applied: "0123456789abcdef", Newer: "fedcba9876543210", Serving: true, Items: 4,
		Joined: &host.Joined{Server: "https://satelle.example", Name: "trial", Page: "https://satelle.example/f/trial/", SignedIn: "ann",
			Hosts: []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true, Principal: "ann", Does: staff.Lead, Manages: true}}}}
}

func printed(s host.Status) string {
	var out bytes.Buffer
	call{out: &out}.print(s)
	return out.String()
}

func TestStatusNamesTheServerTheRoleAndThePage(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*host.Status)
		want   []string
	}{
		"prime":     {func(*host.Status) {}, []string{"joined to https://satelle.example as trial: signed in as ann, 0 events", "this machine: lead, leads now, of ann, does lead", "this machine: takes every workflow", "page https://satelle.example/f/trial/", "a newer commit fedcba987654 waits"}},
		"stands by": {func(s *host.Status) { s.Joined.Hosts[0].Prime = false }, []string{"this machine: worker, of ann, does lead"}},
		"only lead": {func(s *host.Status) {
			s.Joined.Hosts[0].Prime, s.Joined.CanRun = false, map[int64]host.CanRun{1: {Roles: []string{"lead"}, Takes: &engine.RoleWork{}}}
		}, []string{"this machine: lead, of ann, does lead", "this machine: takes no workflow"}},
		"lead and more": {func(s *host.Status) {
			s.Joined.Hosts[0].Prime, s.Joined.CanRun = false, map[int64]host.CanRun{1: {Roles: []string{"lead", "smith"}, Takes: &engine.RoleWork{Workflows: []string{"small"}}}}
		}, []string{"this machine: worker, of ann, does lead", "this machine: takes workflow small"}},
		"handed back": {func(s *host.Status) { s.Joined.Hosts[0].HandedBack = true }, []string{"this machine: lead, leads now, handed the role back, of ann, does lead"}},
		"not signed in": {func(s *host.Status) {
			s.Joined.SignedIn, s.Joined.Fault, s.Joined.Hosts = "", "run satelle login", nil
		}, []string{"as trial: run satelle login", "this machine: its role is not known yet"}},
		"removed": {func(s *host.Status) {
			s.Joined.Removed, s.Joined.Hosts = true, []cloud.Host{{ID: 2, Machine: "mac", Prime: true}}
		}, []string{"this machine: removed from the factory, and satelle join brings it back"}},
		"no server": {func(s *host.Status) { s.Joined, s.Newer = nil, "" }, []string{"no server: this machine works alone", "this machine: lead, leads now\n", "this machine: takes every workflow\n", "no newer commit waits"}},
	} {
		s := busy()
		c.change(&s)
		got := printed(s)
		for _, want := range append(c.want, "trial: serve runs", "applied 0123456789ab", version()) {
			if !strings.Contains(got, want) {
				t.Errorf("%s: status does not say %q:\n%s", name, want, got)
			}
		}
		if s.Joined == nil && strings.Contains(got, "page ") {
			t.Errorf("a factory with no server has a page:\n%s", got)
		}
	}
}

func TestStatusSaysWhichHostCannotWorkAndWhy(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Offer: offertest.Of(`{"items":0,"cannot":"the commit is away"}`)},
		cloud.Host{ID: 3, Machine: "pi", Offer: offertest.Of(`{"items":0,"cannot":"the commit is lost"}`)})
	s.Runs = []host.Line{{Item: "sto_a", Step: "validate", What: "gate tests", Since: ago(time.Minute), Host: "mac (host 2)"}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	for _, want := range []string{`mac  +.*cannot work: the commit is away, does sto_a validate`, `pi  +.*cannot work: the commit is lost  +does not say`} {
		if !regexp.MustCompile(want).MatchString(out.String()) {
			t.Errorf("AC4: status does not say %q:\n%s", want, out.String())
		}
	}
}

func TestOnlyAFailedAgentIsListedAsNotWorking(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Agents = []cloud.Agent{{Name: "coder", State: cloud.Working, Checked: *ago(time.Minute)}, {Name: "planner", State: cloud.Failing, Reason: "no sign-in", Checked: *ago(time.Minute)},
		{Name: "writer", State: cloud.AtLimit, Until: *ago(-time.Hour), Checked: *ago(time.Minute)}, {Name: "reviewer", State: cloud.Unchecked},
		{Name: "spare", State: cloud.Unchecked, Checked: *ago(24 * time.Hour)}}
	text := printed(s)
	const at = `\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`
	want := `(?s)\nagents not working\n +planner +failing +no sign-in +checked ` + at + ` +satelle doctor\n +writer +at its limit until ` + at + ` +checked ` + at + ` +satelle doctor\n` +
		`\nagents not checked lately\n +reviewer +never checked\n +spare +checked ` + regexp.QuoteMeta(clock(s.Agents[4].Checked)) + `\n`
	_, faults, _ := strings.Cut(text, "\nagents not working")
	if !regexp.MustCompile(want).MatchString(text) || strings.Contains(faults, "coder") {
		t.Errorf("status is\n%s", text)
	}
}

func TestStatusSaysWhyAFallbackDoesTheWorkOfAnAgent(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		cloud.NotInstalled("agy"): "not installed here, its fallback spare does its work",
		"Not logged in":           "not signed in here, its fallback spare does its work",
		"API Error: 500":          "failing here, its fallback spare does its work",
	} {
		s := busy()
		s.Agents = []cloud.Agent{{Name: "reviewer", Program: "agy", Fallback: "spare", State: cloud.Failing, Reason: reason, Checked: *ago(time.Minute)},
			{Name: "spare", Program: "claude", State: cloud.Working, Checked: *ago(time.Minute)}}
		if text := printed(s); !strings.Contains(text, want) {
			t.Errorf("of %q status does not say %q:\n%s", reason, want, text)
		}
	}
}

func TestStatusNamesAnAgentThatFailsOnAnotherMachine(t *testing.T) {
	t.Parallel()
	s := busy()
	parts := []cloud.Part{{Name: "agent planner", Passed: true}, {Name: "agent coder", Narrow: true, Why: "API Error: 500; its fallback spare answers", At: *ago(time.Minute)}}
	at := func(id int64, machine, state string, parts ...cloud.Part) cloud.Host {
		offer, err := offers.Write(offers.Offer{Check: &cloud.Check{State: state, Parts: parts}})
		if err != nil {
			t.Fatal(err)
		}
		return cloud.Host{ID: id, Machine: machine, Serves: true, Offer: offer}
	}
	gone := at(4, "pi", cloud.CheckPassed, parts...)
	gone.Gone = true
	s.Joined.Hosts = append(s.Joined.Hosts, at(2, "mac", cloud.CheckPassed, parts...), at(3, "old", cloud.CheckFailed, cloud.Part{Name: "agent coder", Why: "Not logged in"}), gone)
	text := printed(s)
	_, ill, _ := strings.Cut(text, "\nagents not working\n")
	want := `^ +coder +failing on mac +API Error: 500; its fallback spare answers +checked ` + regexp.QuoteMeta(clock(parts[1].At)) + `\s+satelle machine check mac\n`
	if !regexp.MustCompile(want).MatchString(ill) || strings.Count(text, "failing on") != 1 || strings.Contains(text, "gets no work") {
		t.Errorf("status is\n%s", text)
	}
}

func TestStatusShowsTheLevelBesideTheModel(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Agents = []cloud.Agent{{Name: "coder", Program: "claude", Model: "opus", Effort: "xhigh", State: cloud.Working}, {Name: "planner", Program: "agy", Model: "gemini-helium", Effort: "medium", State: cloud.Failing}}
	if text := printed(s); !regexp.MustCompile(`agents\n +coder +claude +opus +effort xhigh\n +planner +agy +gemini-helium +effort medium\n`).MatchString(text) {
		t.Errorf("status is\n%s", text)
	}
}

func TestStatusNamesAnAgentToChange(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Agents = []cloud.Agent{{Name: "coder", Program: "claude", Model: "opus", Effort: "medium", State: cloud.Working},
		{Name: "planner", Program: "agy", Model: "gemini-helium-high", Effort: "high", Change: `model = "gemini-helium" with effort = "high"`, State: cloud.Working}}
	if text := printed(s); !regexp.MustCompile(`agents to change\n +planner +in agents.toml write model = "gemini-helium" with effort = "high"\n`).MatchString(text) {
		t.Errorf("status is\n%s", text)
	}
	s.Agents[1].Change = ""
	if text := printed(s); strings.Contains(text, "agents to change") {
		t.Errorf("status still is\n%s", text)
	}
}

func TestStatusNamesWhatAMachineLacksAndWhy(t *testing.T) {
	t.Parallel()
	s := busy()
	offer := offertest.Of(`{"lacks":{"tool pen":"the sum is another","agent scribe":"shown elsewhere"}}`)
	s.Lacks = []cloud.Lack{{What: "the hub", Why: "it does not answer"}}
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Offer: offer}, cloud.Host{ID: 3, Machine: "pi", Offer: offer, Gone: true}, cloud.Host{ID: 4, Machine: "own", This: true, Offer: offer})
	if text := printed(s); !regexp.MustCompile(`machines lack\n +nut +the hub +it does not answer\n +mac +tool pen +the sum is another\n`).MatchString(text) || strings.Contains(text, "scribe") || strings.Count(text, "tool pen") != 1 {
		t.Errorf("AC4: status is\n%s", text)
	}
	s.Joined = nil
	if text := printed(s); !regexp.MustCompile(`machines lack\n +this machine +the hub +it does not answer\n`).MatchString(text) {
		t.Errorf("without a server status is\n%s", text)
	}
}

func TestStatusSaysWhichHostDoesWhat(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Principal: "bo", Does: staff.Own, Chose: staff.Work}, cloud.Host{ID: 3, Machine: "pi", Principal: "cy", Does: staff.Watch})
	s.Runs = []host.Line{
		{Item: "sto_a", Step: "validate", What: "gate tests", Since: ago(time.Minute), Host: "nut (host 1)", Gate: "tests", Who: "tests@nut"},
		{Item: "sto_a", Step: "validate", What: "gate review", Since: ago(time.Minute), Host: "mac (host 2)", Gate: "review", Who: "reviewer@mac"},
	}
	said := printed(s)
	for _, want := range []string{`\nmachines\n +nut +lead, leads now +of ann, does lead .*does sto_a validate +this machine`,
		`mac .*of bo, does own \(work was chosen, and bo has no right change\) .*does sto_a validate`, `pi .*of cy, does watch .*does nothing now`} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	s.Joined.Hosts[2].Machine = "nut"
	said = printed(s)
	for _, want := range []string{`nut \(machine 1\) +lead, leads now .*does sto_a validate`, `mac +worker .*does sto_a validate`, `nut \(machine 3\) +worker .*does nothing now`} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("AC1: status does not say %q:\n%s", want, said)
		}
	}
	if strings.Contains(said, "prime") || !strings.Contains(said, "the lead hands the work out") {
		t.Errorf("status does not call the one that hands out the work lead:\n%s", said)
	}
}

func TestStatusSaysUntilWhenTheWorkOfAMachineIsKept(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac"}, cloud.Host{ID: 3, Machine: "pi"})
	since := time.Date(2026, 12, 23, 14, 3, 0, 0, time.Local)
	s.Unheard = []host.Unheard{{Machine: 2, Since: since, Until: since.Add(5 * time.Minute)}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	want := "not heard since 2026-12-23 14:03:00, its work is kept until 2026-12-23 14:08:00"
	if said := out.String(); strings.Count(said, "not heard since") != 1 || !regexp.MustCompile(`\n +mac .*`+want).MatchString(said) {
		t.Errorf("status does not say %q of mac alone:\n%s", want, said)
	}
}

func TestStatusNamesWorkThatWaitsToBeBroughtOver(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac"})
	const commit = "0a1b2c3d4e5f60718293a4b5c6d7e8f901234567"
	s.Unbrought = []host.Unbrought{{Event: 7, Machine: 2, Item: "sto_1", Step: "code", Commit: commit, For: "the token\nmay not write", Until: time.Date(2026, 12, 30, 22, 56, 0, 0, time.Local)}}
	said := printed(s)
	if !regexp.MustCompile(`\nwork that waits to be brought over\n +sto_1 +code +mac +commit ` + commit + ` +waits until 2026-12-30 22:56:00 for: the token may not write\n`).MatchString(said) {
		t.Errorf("status does not say where the work is, what it waits for and until when:\n%s", said)
	}
}

func TestTheLogNamesMachines(t *testing.T) {
	t.Parallel()
	checked := func(sequence uint64, name string) ledger.Event {
		return ledger.Event{Sequence: sequence, Operation: "host.checked", Evidence: fmt.Sprintf(`{"Host":%q,"Agent":"coder","State":"working"}`, name)}
	}
	said := func(known []cloud.Host, events ...ledger.Event) string {
		var out bytes.Buffer
		list := entries(events)
		call{out: &out}.entries(list, othersIn(list, known))
		return out.String()
	}
	nut := []cloud.Host{{ID: 1, Machine: "nut"}}
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"one":                  {said(nut, checked(1, "nut (host 1)")), []string{"machine.checked coder on m1 working"}},
		"one with an alias":    {said([]cloud.Host{{ID: 1, Machine: "nut", Offer: offertest.Of(`{"short":"desk"}`)}}, checked(1, "nut (host 1)")), []string{"on desk working"}},
		"no server":            {said(nil, checked(1, "nut")), []string{"machine.checked coder on nut working"}},
		"another of the name":  {said(append(nut, cloud.Host{ID: 2, Machine: "nut"}), checked(1, "nut (host 1)")), []string{"on m1 working"}},
		"another that is gone": {said(nut, checked(1, "nut (host 1)"), checked(2, "nut (host 4)")), []string{"on m1 working", "on nut (machine 4) working"}},
		"one that was removed": {said(nut, ledger.Event{Sequence: 1, Actor: "ann", At: "2026-12-26T01:02:03Z", Operation: engine.OpRemoved, Evidence: `{"Worker":"host 4","Host":"attic (host 4)"}`}),
			[]string{"ann", "2026-12-2", "machine.removed attic"}},
		"the role was moved": {said(nut, ledger.Event{Sequence: 1, Actor: "ann", At: "2026-12-26T01:02:03Z", Operation: engine.OpLed, Evidence: `{"From":"nut","To":"attic (machine 4)"}`}),
			[]string{"ann", "machine.led from nut to attic (machine 4)"}},
		"Satelle moved the role": {said(nut, ledger.Event{Sequence: 1, Actor: "satelle", At: "2026-12-26T01:02:03Z", Operation: engine.OpLed, Evidence: `{"From":"nut","To":"attic (machine 4)","Reason":"nothing was started since noon"}`}),
			[]string{"satelle", "machine.led from nut to attic (machine 4)", "nothing was started since noon"}},
		"the machines cannot be read": {said(nil, checked(1, "nut (host 1)"), checked(2, "mac (host 2)")), []string{"on nut working", "on mac working"}},
	} {
		for _, want := range c.want {
			if !strings.Contains(c.text, want) {
				t.Errorf("%s: the log does not say %q:\n%s", name, want, c.text)
			}
		}
	}
}

func TestTheLogColoursOnlyTheMarkAndKeepsItsColumnsInLine(t *testing.T) {
	t.Parallel()
	events := []ledger.Event{
		{Sequence: 1, Operation: "engine.asked", Subject: "sto_a", Station: "code", Evidence: `{"First":true,"Call":{"Kind":"do","Title":"Ask only you","Reason":"it costs money","Only":"the card","By":"coder"}}`},
		{Sequence: 2, Operation: "engine.released", Subject: "sto_a", Station: "code", Evidence: `{"ID":1,"Kind":"do","Only":"the account"}`},
		{Sequence: 3, Operation: "engine.released", Subject: "sto_b", Station: "code", Evidence: `{"ID":9,"Reason":"it needs a key"}`},
		{Sequence: 4, Operation: "engine.asked", Subject: "sto_c", Station: "code", Evidence: `{"First":true,"Call":{"Kind":"allow","Title":"Clean up","Reason":"it is for good","Act":"Delete it","Target":"the bucket","By":"coder"}}`},
		{Sequence: 5, Operation: "engine.replied", Subject: "sto_c", Station: "code", Evidence: `{"ID":4,"Answer":"always"}`},
	}
	said := func(colours bool) string {
		var out bytes.Buffer
		list := entries(events)
		call{out: &out, colours: colours}.entries(list, othersIn(list, nil))
		return out.String()
	}
	bare, coloured := said(false), said(true)
	for _, want := range []string{"asked do, waits for the orchestrator by coder: Ask only you ", "it costs money; proposed as what only you have: the card\n", "released 1 do, only you ", "  only you have: the account\n", "released 9 ",
		"asked allow, only you by coder: Clean up ", "it is for good; what will be done: Delete it; to what: the bucket\n", "replied 4 always: allowed for this one run, and wanted as a rule (Clean up)"} {
		if !strings.Contains(bare, want) {
			t.Errorf("the log does not say %q:\n%s", want, bare)
		}
	}
	marked := regexp.MustCompile(`\x1b\[35m([^\x1b]+)\x1b\[39m`).FindAllStringSubmatch(coloured, -1)
	if len(marked) != 2 || marked[0][1] != "only you" || marked[1][1] != "only you" || !strings.Contains(coloured, "asked allow, "+marked[1][0]) || !strings.Contains(coloured, "released 1 do, "+marked[0][0]) {
		t.Errorf("the coloured parts are %q in\n%q", marked, coloured)
	}
	if got := strings.NewReplacer(magenta, "", usual, "").Replace(coloured); got != bare {
		t.Errorf("with colours the log is\n%s\nand without\n%s", got, bare)
	}
}

func TestTheLogOfAllItemsIsPrintedWhileItIsReadWithTheNamesAndTitlesOfTheWholeLedger(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("w", 300)
	add := func(events []ledger.Event, operation, evidence string) []ledger.Event {
		return append(events, ledger.Event{Sequence: uint64(len(events) + 1), At: "2026-12-26T01:02:03Z", Actor: "satelle", Operation: operation, Subject: "sto_a", Station: "code", Evidence: evidence})
	}
	checked := func(name, reason string) string {
		return fmt.Sprintf(`{"Host":%q,"Agent":"coder","State":"working","Reason":%q}`, name, reason)
	}
	events := add(nil, "host.checked", checked("nut (host 1)", "first"))
	events = add(events, "engine.asked", `{"First":true,"Call":{"Kind":"allow","Title":"Clean up","Reason":"it is for good","Act":"Delete it","Target":"the bucket","By":"coder"}}`)
	for len(events) < 2*aPart+100 {
		events = add(events, "host.checked", checked("mac (host 2)", "well"))
	}
	events = add(events, "engine.replied", `{"ID":2,"Answer":"once"}`)
	events = add(events, "engine.taken-back", fmt.Sprintf(`{"Reply":%d}`, len(events)))
	events = add(events, "host.checked", checked(long, "wide"))
	events = add(events, "host.checked", checked("nut (host 4)", "last"))
	said := func(colours bool) string {
		var out bytes.Buffer
		pass, early := 0, 0
		each := func(see func(ledger.Event) error) error {
			pass++
			handed := events
			if pass == 2 {
				handed = add(events[:len(events):len(events)], "host.checked", checked("late (host 7)", "written meanwhile"))
			}
			for i, e := range handed {
				if pass == 2 && i == len(events)-1 {
					early = out.Len()
				}
				if err := see(e); err != nil {
					return err
				}
			}
			return nil
		}
		if err := (call{out: &out, colours: colours}).logInParts(each, nil); err != nil {
			t.Fatal(err)
		}
		if early == 0 {
			t.Error("the log prints nothing before the last entry is read for printing")
		}
		return out.String()
	}
	atOnce := func(colours bool) string {
		var out bytes.Buffer
		list := entries(events)
		call{out: &out, colours: colours}.entries(list, othersIn(list, nil))
		return out.String()
	}
	words := func(text string) string { return regexp.MustCompile(` +`).ReplaceAllString(text, " ") }
	bare, coloured := said(false), said(true)
	if words(bare) != words(atOnce(false)) {
		t.Error("the log in parts does not say what the log at once says")
	}
	lines := strings.Split(strings.TrimSuffix(bare, "\n"), "\n")
	if len(lines) != len(events) {
		t.Fatalf("the log of %d entries has %d lines", len(events), len(lines))
	}
	for line, want := range map[int]string{0: "on nut (machine 1) working", len(lines) - 4: "replied 2 once: allowed for this one run (Clean up)",
		len(lines) - 3: "taken-back 2 once: allowed for this one run (Clean up)", len(lines) - 2: "on " + long + " working", len(lines) - 1: "on nut (machine 4) working"} {
		if !strings.Contains(lines[line], want) {
			t.Errorf("line %d does not say %q:\n%s", line+1, want, lines[line])
		}
	}
	if len(lines[0]) >= len(long) {
		t.Errorf("a wide text of the last part widens the first line to %d characters", len(lines[0]))
	}
	marked := regexp.MustCompile(`\x1b\[35m([^\x1b]+)\x1b\[39m`).FindAllString(coloured, -1)
	if len(marked) != 1 || marked[0] != magenta+onlyYou+usual || !strings.Contains(strings.Split(coloured, "\n")[1], "asked allow, "+marked[0]) {
		t.Errorf("the coloured parts are %q", marked)
	}
	if strings.NewReplacer(magenta, "", usual, "").Replace(coloured) != bare {
		t.Error("with colours the log has other columns than without")
	}
}

func TestTheLogOfAnItemAndTheListOfStoriesArePrintedRowByRow(t *testing.T) {
	t.Parallel()
	const rows = 5
	broken := errors.New("the ledger cannot be read")
	name := func(i int) string { return fmt.Sprintf("row-%d", i) }
	handed := func(fails bool, out *bytes.Buffer, hand func(i int) error) (each func() error, streamed func() bool) {
		printed := map[int]bool{}
		return func() error {
				for i := range rows {
					if i != 0 && strings.Contains(out.String(), name(i-1)) && !strings.Contains(out.String(), name(i)) {
						printed[i-1] = true
					}
					if fails && i == rows-1 && out.Len() != 0 {
						return broken
					}
					if err := hand(i); err != nil {
						return err
					}
				}
				return nil
			}, func() bool {
				return len(printed) == rows-1
			}
	}
	none := func() error { return errors.New("the item has no entries") }
	log := func(print func(c call, each eachEvent) error) func(call, bool, *bytes.Buffer) (bool, error) {
		return func(c call, fails bool, out *bytes.Buffer) (bool, error) {
			var see func(ledger.Event) error
			pass, streamed := handed(fails, out, func(i int) error {
				return see(ledger.Event{Sequence: uint64(i + 1), At: "2026-12-26T01:02:03Z", Actor: "satelle", Operation: "engine.moved", Subject: "sto_a", Evidence: fmt.Sprintf(`{"To":"code","Reason":%q}`, name(i))})
			})
			err := print(c, func(to func(ledger.Event) error) error {
				see = to
				return pass()
			})
			return streamed(), err
		}
	}
	list := func(c call, fails bool, out *bytes.Buffer) (bool, error) {
		var see func(row) error
		pass, streamed := handed(fails, out, func(i int) error { return see(row{ID: name(i), Title: "a story"}) })
		err := c.stories(func(to func(row) error) error {
			see = to
			return pass()
		})
		return streamed(), err
	}
	one := log(func(c call, each eachEvent) error { return c.logOne(each, nil, none) })
	for _, c := range []struct {
		name  string
		call  call
		print func(c call, fails bool, out *bytes.Buffer) (streamed bool, err error)
	}{
		{"log ID", call{}, one},
		{"log ID with colours", call{colours: true}, one},
		{"log ID --json", call{json: true}, log(func(c call, each eachEvent) error { return c.logJSON(each, none) })},
		{"story ls", call{}, list},
		{"story ls --json", call{json: true}, list},
	} {
		for _, fails := range []bool{false, true} {
			var out bytes.Buffer
			of := c.call
			of.out = &out
			streamed, err := c.print(of, fails, &out)
			if !streamed {
				t.Errorf("%s does not print each row before it reads the next", c.name)
			}
			if fails != errors.Is(err, broken) || !fails && err != nil {
				t.Errorf("%s ends with %v", c.name, err)
			}
			if got := strings.Count(out.String(), "row-"); fails && got != rows-1 || !fails && got != rows {
				t.Errorf("%s prints %d rows", c.name, got)
			}
			if of.json && json.Valid(out.Bytes()) == fails {
				t.Errorf("%s, which ends with %v, prints\n%s", c.name, err, out.String())
			}
		}
	}
}

func TestProgramsStillReadTheNamesTheyKnow(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac"})
	s.Joined.CanRun = map[int64]host.CanRun{2: {Roles: []string{"lead"}}}
	s.Runs = []host.Line{{Item: "sto_a", Step: "code", What: "work", Since: ago(time.Minute), Host: "mac (host 2)", Who: "coder@mac"}}
	s.Views = []engine.View{{Kind: engine.InRunning, Label: "Running", Entries: []engine.Entry{{ID: "sto_a", Step: "code", Since: *ago(time.Minute), Runs: []engine.Working{{Who: "coder@mac"}}}}}}
	var people, programs bytes.Buffer
	call{out: &people}.print(s)
	for _, want := range []string{"  code  coder@mac  1m\n"} {
		if !strings.Contains(people.String(), want) {
			t.Errorf("people do not read %q:\n%s", want, people.String())
		}
	}
	if err := (call{out: &programs}).encode(s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Host": "mac (host 2)"`, `"Hosts": [`, `"machine": "mac"`, `"Orchestrator": `, `"CanRun": {`, `"Roles": [`} {
		if !strings.Contains(programs.String(), want) {
			t.Errorf("programs do not read %s:\n%s", want, programs.String())
		}
	}
	programs.Reset()
	if err := (call{out: &programs}).encode(entries([]ledger.Event{{Operation: "host.checked", Evidence: `{"Host":"mac (host 2)"}`}})); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Did": "host.checked"`, `"Host": "mac (host 2)"`} {
		if !strings.Contains(programs.String(), want) {
			t.Errorf("programs do not read %s in the log:\n%s", want, programs.String())
		}
	}
}

func TestStatusShowsTheLoadAndWhy(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Serves: true, Offer: offertest.Of(`{"load":{"number":1,"most":4,"why":"free memory is 5%"}}`)})
	said := func(name string, want ...string) {
		t.Helper()
		text := printed(s)
		for _, w := range append(want, "takes 1 of 4 items at once: free memory is 5%") {
			if !strings.Contains(text, w) {
				t.Errorf("%s: status does not say %q:\n%s", name, w, text)
			}
		}
	}
	said("before the first measurement", "load: not measured yet")
	s.Machine = &cloud.Load{Number: 2, Most: 4, Why: "it began with the 2 places that it had when it stopped"}
	said("where it began", "load: takes 2 of 4 items at once: it began with the 2 places that it had when it stopped", "not measured yet")
	s.Machine = &cloud.Load{Number: 3, Most: 4, Why: "cpu use is 93% and the most is 80%", Measures: []cloud.Measure{{Name: "cpu use", Value: 93}, {Name: "io pressure", Fault: "gone"}}}
	said("measured", "load: takes 3 of 4 items at once: cpu use is 93% and the most is 80%", "cpu use 93%, io pressure cannot be read")

	const short = "free memory is 7% and the least is 10%"
	s.Machine = &cloud.Load{Number: 3, Most: 4, By: "cpu use", Why: "all is within the limits", Measures: []cloud.Measure{{Name: "free memory", Value: 6}}, Short: &cloud.Shortage{Why: short}}
	s.Joined.Hosts[1].Offer = offertest.Of(`{"load":{"number":1,"most":4,"why":"all is within the limits","by":"cpu use","measures":[{"name":"free memory","value":5}],"short":{"why":"` + short + `"}}}`)
	text := printed(s)
	for _, want := range []string{"\nload: takes no new work, short of memory: " + short + "\nfree memory 6%\n", "  takes no new work, short of memory: " + short + "; free memory 5%"} {
		if !strings.Contains(text, want) || strings.Contains(text, "at once: ") || strings.Contains(text, "held back by cpu use") {
			t.Errorf("status of machines short of memory does not say %q, or says how many they take:\n%s", want, text)
		}
	}

	const swap, load = "swap is 60% and the most is 50%", "load is 13 for each of 4 processors and the most is 2"
	s.Machine.Short, s.Machine.Held = nil, []cloud.Shortage{{Measure: "swap", Why: swap}, {Measure: "load", Why: load}}
	s.Joined.Hosts[1].Offer = offertest.Of(`{"load":{"number":1,"most":4,"by":"cpu use","measures":[{"name":"swap","value":60}],"held":[{"measure":"swap","why":"` + swap + `"}]}}`)
	text = printed(s)
	for _, want := range []string{"\nload: takes no further item, held back: " + swap + "; " + load + "\n", "  takes no further item, held back: " + swap + "; swap 60%"} {
		if !strings.Contains(text, want) || strings.Contains(text, "held back by cpu use") {
			t.Errorf("status of machines that are held back does not say %q:\n%s", want, text)
		}
	}
}

func TestStatusSaysMaxStoriesBesideTheNumberInForce(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true}, {ID: 2, Machine: "box"}, {ID: 3, Machine: "attic"}}
	s.Joined.Stories = map[int64]host.Stories{1: {Max: -1, Now: 3}, 2: {Max: -1, UpTo: 4, Now: 2}, 3: {Max: 4}}
	s.Joined.HeavyGates = map[int64]int{1: 2, 2: 1}
	text := printed(s)
	for _, want := range []string{`\nmax_stories dynamic, 3 in force\nheavy_gates 2\n`, `\n  nut .*  max_stories dynamic, 3 in force +heavy_gates 2`, `\n  box .*  max_stories dynamic up to 4, 2 in force +heavy_gates 1`, `\n  attic .*  max_stories 4(  .*)?\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status of the machines does not say %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "heavy_gates"); n != 3 {
		t.Errorf("status says heavy_gates %d times, and not only of the machines that have a number:\n%s", n, text)
	}
	s.Joined, s.Stories, s.HeavyGates = nil, &host.Stories{Max: 4, Now: 3}, 1
	s.Machine = &cloud.Load{Number: 3, Most: 3, Why: "all is within the limits", Dynamic: true}
	for _, want := range []string{"\nmax_stories 4, 3 in force\nheavy_gates 1\n", "\nload: takes 3 items at once, dynamic: all is within the limits\n"} {
		if text := printed(s); !strings.Contains(text, want) {
			t.Errorf("status of a machine alone does not say %q:\n%s", want, text)
		}
	}
	s.Items, s.Stories, s.HeavyGates = 0, &host.Stories{}, 0
	s.Machine.Measures = []cloud.Measure{{Name: "cpu use", Value: 20}}
	rests := busy()
	rests.Items = 0
	rests.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true},
		{ID: 2, Machine: "box", Serves: true, Offer: offertest.Of(`{"load":{"number":2,"most":4,"why":"all is within the limits","measures":[{"name":"cpu use","value":3}]}}`)}}
	rests.Joined.Stories = map[int64]host.Stories{1: {Max: 4, Now: 3}, 2: {}}
	for want, text := range map[string]string{`\nmax_stories 0, takes nothing new\n(.*\n)?load: cpu use 20%\n`: printed(s), `\n  box .*  max_stories 0, takes nothing new +cpu use 3%`: printed(rests)} {
		if !regexp.MustCompile(want).MatchString(text) || strings.Contains(text, "at once") {
			t.Errorf("status of a machine that takes nothing new does not say %q, or says how many it takes:\n%s", want, text)
		}
	}
	const short = "free memory is 7% and the least is 10%"
	s.Machine.Short = &cloud.Shortage{Why: short}
	rests.Joined.Hosts[1].Offer = offertest.Of(`{"load":{"number":2,"most":4,"why":"all is within the limits","measures":[{"name":"cpu use","value":3}],"short":{"why":"` + short + `"}}}`)
	const says = `takes no new work, short of memory: ` + short
	for want, text := range map[string]string{`\nmax_stories 0, takes nothing new\n(.*\n)?load: ` + says + `\ncpu use 20%\n`: printed(s), `\n  box .*  max_stories 0, takes nothing new +` + says + `; cpu use 3%`: printed(rests)} {
		if !regexp.MustCompile(want).MatchString(text) || strings.Contains(text, "at once") {
			t.Errorf("status of a machine that takes nothing new and is short of memory does not say %q, or says how many it takes:\n%s", want, text)
		}
	}
}

func TestStatusSaysTheTypeTheLoadAndTheLimitThatHoldsAMachineBack(t *testing.T) {
	t.Parallel()
	s := busy()
	offer := func(load string) offertest.Received { return offertest.Of(`{"load":` + load + `}`) }
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true},
		{ID: 2, Machine: "box", Serves: true, Offer: offer(`{"number":2,"most":4,"why":"all is within the limits for 15s","by":"io pressure","measures":[{"name":"io pressure","value":3}]}`)},
		{ID: 3, Machine: "attic", Serves: true, Offer: offer(`{"number":4,"most":4,"why":"all is within the limits","measures":[{"name":"cpu use","value":97}]}`)}}
	s.Joined.Types = map[int64]string{1: "balanced", 2: "server", 3: "server"}
	s.Joined.Tags = map[int64][]string{1: {"home"}, 2: {"machine:container", "small"}}
	says := func(when string, want ...string) {
		t.Helper()
		text := printed(s)
		for _, w := range want {
			if !regexp.MustCompile("(?m)^" + w + "$").MatchString(text) {
				t.Errorf("%s status does not say %q:\n%s", when, w, text)
			}
		}
	}
	back := &cloud.Load{Number: 3, Most: 4, Why: "all is within the limits for 30s", By: "cpu use", Measures: []cloud.Measure{{Name: "cpu use", Value: 20}}}
	s.Machine = back
	says("while it comes back,", "machine_type balanced", "tags home", "load: takes 3 of 4 items at once: all is within the limits for 30s, held back by cpu use", "cpu use 20%",
		`  nut .*  machine_type balanced +tags home.*`,
		`  box .*  machine_type server +tags machine:container, small  takes 2 of 4 items at once: all is within the limits for 15s, held back by io pressure; io pressure 3%.*`,
		`  attic .*  machine_type server +takes 4 of 4 items at once: all is within the limits; cpu use 97%.*`)
	s.Machine = &cloud.Load{Number: 3, Most: 4, Why: "cpu use is 90% and the most is 85%, for 1m0s", By: "cpu use"}
	says("past its limit,", "load: takes 3 of 4 items at once: cpu use is 90% and the most is 85%, for 1m0s")
	s.Machine = &cloud.Load{Number: 1, Most: 1, Dynamic: true, By: "a limit that ran out",
		Why: "all is within the limits; it takes at most 1 until 2026-12-30T22:45:00Z, because sto_1 ran out of the limit of 45m0s of gate check at step verify while other work ran here"}
	says("after a limit ran out,", "load: takes 1 item at once, dynamic: .* at most 1 until 2026-12-30T22:45:00Z, because sto_1 ran out of the limit of 45m0s of gate check at step verify while other work ran here, held back by a limit that ran out")
	s.Joined, s.Type, s.Tags, s.Machine = nil, "server", []string{"a", "b"}, back
	says("alone,", "machine_type server", "tags a, b", "load: .*, held back by cpu use")
	s.Tags = nil
	if text := printed(s); strings.Contains(text, "tags") {
		t.Errorf("status of a machine without tags speaks of them:\n%s", text)
	}
}

func TestStatusOfAMachineThatLeadsSaysHowOftenItsProcessorQuotaHeldItBack(t *testing.T) {
	t.Parallel()
	share := 19.0
	const calm = "all is within the limits"
	const holds = "its processor quota held it back in 19% of the periods since the measurement before (processors: 2)"
	load := func(q cloud.Quota) *cloud.Load {
		return &cloud.Load{Number: 2, Most: 2, Why: calm, Measures: []cloud.Measure{{Name: "cpu use", Value: 20}}, Quota: &q}
	}
	held := load(cloud.Quota{Processors: 2, Share: &share})
	offer, err := json.Marshal(map[string]any{"load": held})
	if err != nil {
		t.Fatal(err)
	}
	of := func(here *cloud.Load, stories int, hosts ...cloud.Host) (s host.Status) {
		s = busy()
		s.Machine = here
		if s.Joined.Hosts = hosts; len(hosts) == 0 {
			s.Joined, s.Stories = nil, &host.Stories{Max: stories, Now: stories}
		}
		return s
	}
	here := func(prime bool) cloud.Host { return cloud.Host{ID: 1, Machine: "nut", This: true, Prime: prime} }
	there := func(prime bool) cloud.Host {
		return cloud.Host{ID: 2, Machine: "box", Serves: true, Prime: prime, Offer: offertest.Of(string(offer))}
	}
	for name, c := range map[string]struct {
		s    host.Status
		want string
	}{
		"alone":                       {of(held, 2), "cpu use 20%\n" + holds + "\n"},
		"with no item":                {of(held, 0), "load: cpu use 20%\n" + holds + "\n"},
		"that is prime":               {of(held, 2, here(true), there(false)), "cpu use 20%\n" + holds + "\n"},
		"that is another one":         {of(nil, 2, here(false), there(true)), "takes 2 of 2 items at once: " + calm + "; cpu use 20%; " + holds},
		"with a share not known":      {of(load(cloud.Quota{Processors: 1.5}), 2), "\nits processor quota held it back in a share of the periods that is not known, since the measurement before (processors: 1.5)\n"},
		"with a quota not known":      {of(load(cloud.Quota{Fault: "it is torn"}), 2), "cpu use 20%\nwhether its processor quota holds it back is not known: it is torn\n"},
		"no more, or that never did":  {of(held, 2, here(false), there(false)), ""},
		"without a quota that counts": {of(&cloud.Load{Number: 2, Most: 2, Why: calm}, 2), ""},
	} {
		if text := printed(c.s); !strings.Contains(text, c.want) || c.want == "" && strings.Contains(text, "processor quota") {
			t.Errorf("status of a machine that leads %s does not say %q:\n%s", name, c.want, text)
		}
	}
}

func TestStatusSaysWhyAMachineTakesNothing(t *testing.T) {
	t.Parallel()
	s := busy()
	pressed := offertest.Of(`{"full":"this machine is under pressure: io is 44% and the most is 30%"}`)
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Serves: true, Offer: pressed}, cloud.Host{ID: 3, Machine: "pi", Offer: pressed},
		cloud.Host{ID: 4, Machine: "calm", Serves: true, Offer: offertest.Of(`{"items":2}`)})
	lines := map[string]string{}
	for line := range strings.Lines(printed(s)) {
		if words := strings.Fields(line); len(words) != 0 {
			lines[words[0]] = line
		}
	}
	const full, off = "this machine is under pressure: io is 44% and the most is 30%", "its serve does not run"
	for name, want := range map[string][2]bool{"mac": {true, false}, "pi": {false, true}, "calm": {false, false}, "nut": {false, false}} {
		line, there := lines[name]
		if got := [2]bool{strings.Contains(line, full), strings.Contains(line, off)}; !there || got != want {
			t.Errorf("of %s status says %q", name, line)
		}
	}
}

func TestAHostThatStandsByWaitsOnlyForItsOwnWorkToChangeItsProgram(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Change = &host.Change{Next: "satelle 2.9.2", Since: time.Now()}
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true}, {ID: 2, Machine: "mac", This: true}}
	s.Runs = []host.Line{
		{Item: "sto_a", Step: "code", What: "work", Host: "nut (host 1)"},
		{Item: "sto_b", Step: "code", What: "work", Host: "mac (host 2)"},
	}
	if said := changes(s); strings.Contains(said, "sto_a") || !strings.Contains(said, "sto_b at code") {
		t.Errorf("a host that stands by waits for %q", said)
	}
	s.Joined.Hosts[0].Prime, s.Joined.Hosts[1].Prime = false, true
	if said := changes(s); !strings.Contains(said, "sto_a") || !strings.Contains(said, "sto_b") {
		t.Errorf("the prime waits for %q", said)
	}
}

func TestStatusMarksTheHostThatDiffersFromThePrime(t *testing.T) {
	t.Parallel()
	runs := func(version, commit, build, more string) offertest.Received {
		return offertest.Of(fmt.Sprintf(`{"runs":{"version":%q,"commit":%q,"build":%q%s}}`, version, commit, build, more))
	}
	s := busy()
	s.Joined.Hosts = []cloud.Host{
		{ID: 1, Machine: "nut", Prime: true, Offer: runs("2.9.2", "4567cdef", "release", "")},
		{ID: 2, Machine: "same", Offer: runs("2.9.2", "4567cdef", "release", "")},
		{ID: 3, Machine: "mac", This: true, Offer: runs("2.9.1", "0123abcd", "release", `,"stays":"the disk is full"`)},
		{ID: 4, Machine: "commit", Offer: runs("2.9.2", "0123abcd", "release", "")},
		{ID: 5, Machine: "build", Offer: runs("2.9.2", "4567cdef", "dev", "")},
		{ID: 6, Machine: "before"},
	}
	var out bytes.Buffer
	call{out: &out}.print(s)
	said := out.String()
	for _, want := range []string{
		`nut .*satelle 2\.9\.2 commit 4567cdef release\n`,
		`same .*satelle 2\.9\.2 commit 4567cdef release\n`,
		`mac .*satelle 2\.9\.1 commit 0123abcd release +differs from the lead +it does not follow the lead: the disk is full\n`,
		`commit .*satelle 2\.9\.2 commit 0123abcd release +differs from the lead\n`,
		`build .*satelle 2\.9\.2 commit 4567cdef dev +differs from the lead\n`,
		`before .*does not say which satelle it runs\n`,
	} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	for _, want := range []string{"serve on this machine runs satelle 2.9.1 commit 0123abcd release, and the lead runs satelle 2.9.2 commit 4567cdef release", "this machine: it does not follow the lead: the disk is full"} {
		if !strings.Contains(said, want) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
}

func TestStatusSaysThatAMachineMakesItsStateOrWaitsForItsTurn(t *testing.T) {
	t.Parallel()
	const makes, noLead, off, waits = "it makes its state", " and does not lead yet", "its serve does not run", "it waits for its turn to take the release of the lead"
	runs := func(version, more string) offertest.Received {
		return offertest.Of(fmt.Sprintf(`{"runs":{"version":%q,"commit":"4567cdef","build":"release"%s`, version, more))
	}
	s := busy()
	s.Joined.Hosts = []cloud.Host{
		{ID: 1, Machine: "nut", Prime: true, Serves: true, Offer: runs("2.9.2", `},"making":true}`)},
		{ID: 2, Machine: "mac", Offer: runs("2.9.2", `},"making":true}`)},
		{ID: 3, Machine: "pi", This: true, Serves: true, Offer: runs("2.9.1", `,"waits":true}}`)},
		{ID: 4, Machine: "lacking", Offer: runs("2.9.2", `},"making":true,"cannot":"it has no git"}`)},
		{ID: 5, Machine: "stopped", Offer: runs("2.9.2", `},"making":true,"stops":true}`)},
	}
	lines := map[string]string{}
	for line := range strings.Lines(printed(s)) {
		if words := strings.Fields(line); len(words) != 0 {
			lines[words[0]] = line
		}
	}
	for name, want := range map[string][4]bool{"nut": {true, false, false, false}, "mac": {true, true, false, false}, "lacking": {true, true, false, false}, "stopped": {false, false, true, false}, "pi": {false, false, false, true}} {
		var got [4]bool
		for i, text := range []string{makes, noLead, off, waits} {
			got[i] = strings.Contains(lines[name], text)
		}
		if got != want {
			t.Errorf("of %s status says %q", name, lines[name])
		}
	}
	if said := printed(s); !strings.Contains(said, "this machine: "+waits) {
		t.Errorf("the head of status does not say that this machine waits:\n%s", said)
	}
	s.Joined.Hosts[1].This, s.Joined.Hosts[2].This = true, false
	if said := printed(s); !strings.Contains(said, "this machine: "+makes+noLead) {
		t.Errorf("the head of status does not say that this machine makes its state:\n%s", said)
	}
}

func TestStatusSaysThatThisProgramCannotReadTheAppliedCommit(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Unread, s.Items = "the applied commit 0123456789ab: satelle.toml: unknown key machine.new", 0
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, Offer: offertest.Of(`{"runs":{"version":"2.9.2","commit":"4567cdef","build":"release"}}`)}, {ID: 2, Machine: "mac", This: true}}
	want := "this program is " + version() + ", which cannot read " + s.Unread + ", and the lead runs satelle 2.9.2 commit 4567cdef release"
	if text := printed(s); !strings.Contains(text, want) || strings.Contains(text, "at most 0") {
		t.Errorf("status does not say %q:\n%s", want, text)
	}
}

func TestStatusSaysWhyNothingNewStarts(t *testing.T) {
	t.Parallel()
	since := time.Now().Add(-10 * time.Minute)
	late, early := time.Now().Add(-time.Minute), time.Now().Add(time.Minute)
	other := cloud.Host{ID: 2, Machine: "attic"}
	for name, c := range map[string]struct {
		change func(*host.Joined)
		want   string
	}{
		"a prime within its time": {func(j *host.Joined) { j.Hosts, j.Until = append(j.Hosts, other), &early },
			"new work starts until " + early.Format(time.TimeOnly) + ", when its time as lead ends"},
		"a prime after its time": {func(j *host.Joined) { j.Hosts, j.Until = append(j.Hosts, other), &late },
			"nothing new starts, because its time as lead ended at " + late.Format(time.TimeOnly) + " and another may be named; what runs goes on"},
		"a worker": {func(j *host.Joined) { j.Hosts = []cloud.Host{{ID: 1, This: true}, {ID: 2, Prime: true}} },
			"nothing new starts, because the lead gives work through the server; what runs goes on"},
		"a started machine that is alone, after its time": {func(j *host.Joined) { j.Started, j.Until = true, &late },
			"nothing new starts, because its time as lead ended at " + late.Format(time.TimeOnly) + " and another may be named; what runs goes on"},
		"a prime after its time, beside a machine that has left the list": {func(j *host.Joined) { j.Others, j.Until = true, &late },
			"nothing new starts, because its time as lead ended at " + late.Format(time.TimeOnly) + " and another may be named; what runs goes on"},
		"a machine that is alone": {func(*host.Joined) {}, "work goes on, because no other machine can lead"},
		"a machine that cannot work": {func(j *host.Joined) {
			j.Hosts = []cloud.Host{{ID: 1, This: true, Prime: true, Offer: offertest.Of(`{"items":0,"cannot":"the commit is away"}`)}}
		}, "nothing new starts, because this machine cannot work: the commit is away"},
	} {
		s := busy()
		s.Joined.Unsent = 7
		if said := strings.Join(head(s), "\n"); strings.Contains(said, "does not answer") || strings.Contains(said, "starts") {
			t.Errorf("AC5: %s: with a server that answers it says\n%s", name, said)
		}
		s.Joined.Away = &since
		c.change(s.Joined)
		text := printed(s)
		for _, want := range []string{"the server does not answer since " + clock(since) + ", and 7 events wait to be sent", c.want} {
			if !strings.Contains(text, want) {
				t.Errorf("AC5: %s: status does not say %q:\n%s", name, want, text)
			}
		}
	}
}

func TestStatusMarksStoriesOnAnotherCommit(t *testing.T) {
	t.Parallel()
	w := trialWorld(t)
	first := w.status().Applied
	title, date := w.git(w.factory, "log", "-1", "--format=%s"), clock(w.status().Commit.Date)
	id := w.story("One", "a text")
	tried := w.try(w.beside(func() {}))
	commit := w.items()[tried].Commit
	if out := w.ok("status"); !strings.Contains(out, "applied "+first[:12]+" of "+date+": "+title) || strings.Contains(out, "on commit") {
		t.Errorf("status says\n%s", out)
	}
	w.edit("machines.toml", "max_stories = 4", "max_stories = 5")
	w.commit(w.factory, "The next one")
	w.ok("apply")
	s := w.status()
	if s.Applied == first || s.Commit.Title != "The next one" || s.Commit.Date.IsZero() {
		t.Errorf("%s is applied: %+v", s.Applied, s.Commit)
	}
	text := w.ok("status")
	for _, want := range []string{
		"applied " + s.Applied[:12] + " of " + clock(s.Commit.Date) + ": The next one\n",
		`(?m)^  ` + id + ` +\w+ +backlog +One +\d+s\n(    .*\n)*    on commit ` + first[:12], `(?m)^  ` + tried + ` +\w+ +\w+ +Try it +\d+s\n(    .*\n)*    trial of commit ` + commit[:12],
	} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
}

func TestStatusNamesTheVersionThatServes(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Serves = line(newer)
	for _, want := range []string{"serve runs " + line(newer), "this program is " + version()} {
		if text := printed(s); !strings.Contains(text, want) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
	s.Serves = s.Version
	if text := printed(s); strings.Count(text, version()) != 1 || strings.Contains(text, "this program is") {
		t.Errorf("status does not name the one version once:\n%s", text)
	}
}

func TestAScreenThatCannotReadTheFactoryStillNamesTheVersionThatServes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	runtime := filepath.Join(root, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "serve.json"), []byte(`{"Version":"`+line(newer)+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Create(filepath.Join(runtime, "serve.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if l := unread(root); !l.Serving || l.Serves != line(newer) {
		t.Errorf("while it is served, the screen names %q", l.Serves)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if l := unread(root); l.Serving || l.Serves != "" {
		t.Errorf("when nothing serves, the screen names %q", l.Serves)
	}
}

func TestTheListOfMachinesHasBothNames(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "omarchy-ann-home", Prime: true, This: true}, {ID: 2, Machine: "omarchy-ann-agents"}, {ID: 3, Machine: "pi"}}
	s.Joined.Shorts = map[int64]string{1: "home", 2: "agents", 3: "pi"}
	s.Runs = []host.Line{{Item: "sto_a", Step: "code", What: "the work of the step", Who: "coder@agents", Since: ago(time.Minute), Host: "omarchy-ann-agents (host 2)"}}
	var people, programs bytes.Buffer
	call{out: &people}.print(s)
	if want := `\nmachines\n  omarchy-ann-home    home    lead, leads now .*\n  omarchy-ann-agents  agents  worker .*\n  pi {26}worker `; !regexp.MustCompile(want).MatchString(people.String()) {
		t.Errorf("AC6: the machines are\n%s", people.String())
	}
	if err := (call{out: &programs}).encode(s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Who": "coder@agents"`, `"Host": "omarchy-ann-agents (host 2)"`, `"What": "the work of the step"`, `"2": "agents"`, `"machine": "omarchy-ann-agents"`} {
		if !strings.Contains(programs.String(), want) {
			t.Errorf("AC6: programs do not read %s:\n%s", want, programs.String())
		}
	}
}

func TestStatusNamesTheWordsThatEachMachineOffers(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true}, {ID: 2, Machine: "box"}}
	s.Joined.Offers = map[int64][]string{2: {"kiln", "scanner"}}
	_, list, _ := strings.Cut(printed(s), "\nmachines\n")
	if !regexp.MustCompile(`(?m)^  box .*  offers kiln, scanner  `).MatchString(list) || strings.Count(list, "offers") != 1 {
		t.Errorf("the machines do not say what each offers:\n%s", list)
	}
	s.Joined = nil
	if said := printed(s); strings.Contains(said, "offers") {
		t.Errorf("a machine alone that offers no word says:\n%s", said)
	}
	s.Offers = []string{"kiln"}
	if said := printed(s); !strings.Contains(said, "\nthis machine: offers kiln\n") {
		t.Errorf("a machine alone does not say what it offers:\n%s", said)
	}
}

func TestTheListOfMachinesNamesWhatEachCanRun(t *testing.T) {
	t.Parallel()
	s := busy()
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nut", Prime: true, This: true}, {ID: 2, Machine: "box"}, {ID: 3, Machine: "attic"}, {ID: 4, Machine: "barn", Gone: true}}
	s.Joined.CanRun = map[int64]host.CanRun{1: {Roles: []string{"lead", "worker"}, Takes: &engine.RoleWork{Workflows: []string{"ode"}, Gates: []string{"rhyme"}}, Renamed: true}, 2: {Roles: []string{"tester", "testr"}, Unknown: []string{"testr"}, Takes: &engine.RoleWork{}}, 3: {Takes: &engine.RoleWork{All: true}}}
	const renamed = "SATELLE_CAN_RUN said orchestrator at its start, which is now called lead"
	const testr = "gets no work: SATELLE_CAN_RUN names role testr, which the workflows do not list"
	_, list, _ := strings.Cut(printed(s), "\nmachines\n")
	for _, want := range []string{`(?m)^  nut +lead, leads now  .*  can run lead, worker  +takes workflow ode; gate rhyme  +` + renamed + `  `, `(?m)^  box .*  ` + testr + `  +takes no workflow  `,
		`(?m)^  attic .*  can run every role  +takes every workflow  `, `(?m)^  barn +worker, gone  `} {
		if !regexp.MustCompile(want).MatchString(list) {
			t.Errorf("the machines do not say %q:\n%s", want, list)
		}
	}
	if strings.Count(list, renamed) != 1 {
		t.Errorf("machines that did not say orchestrator are named for it:\n%s", list)
	}
	s.Joined.CanRun = nil
	if said := printed(s); strings.Contains(said, "can run") || !strings.Contains(said, "takes every workflow") {
		t.Errorf("without a list status says what each can run:\n%s", said)
	}
	s.Joined = nil
	for want, can := range map[string]host.CanRun{"can run tester": {Roles: []string{"tester"}}, "can run every role": {}, testr: {Roles: []string{"testr"}, Unknown: []string{"testr"}}, renamed: {Roles: []string{"lead"}, Renamed: true}} {
		s.CanRun = &can
		if said := printed(s); !strings.Contains(said, "\nthis machine: "+want+"\n") {
			t.Errorf("a machine alone does not say %q:\n%s", want, said)
		}
	}
}
