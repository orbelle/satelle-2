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
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

func ago(d time.Duration) *time.Time {
	at := time.Now().Add(-d)
	return &at
}

func busy(n int) host.Status {
	s := host.Status{Name: "trial", Version: version(), Applied: "0123456789abcdef", Newer: "fedcba9876543210", Serving: true, Items: 4,
		Joined: &host.Joined{Server: "https://satelle.example", Name: "trial", Page: "https://satelle.example/f/trial/", SignedIn: "ann",
			Hosts: []cloud.Host{{ID: 1, Machine: "nuc", Prime: true, This: true}}}}
	for i := range n {
		id := fmt.Sprintf("sto_%08d", i)
		s.Runs = append(s.Runs, host.Line{Item: id, Title: "run \x1b[2J\n日本語 " + strings.Repeat("a long title ", 9), Step: "validate", What: "gate review-of-everything", Since: ago(100*time.Hour + time.Duration(i)*time.Minute)})
		s.Waits = append(s.Waits, host.Line{Item: id, Title: "wait", Step: "code", What: strings.Repeat("this machine is full ", 9)})
		s.Queues = append(s.Queues, host.Line{Queue: fmt.Sprintf("queue%d", i), What: "waits for more"})
		s.Person = append(s.Person, host.Line{Item: id, Title: "ask", Step: "agree", What: "gate owner asks owner", Do: "answer " + id + " owner yes|no REASON", Since: ago(time.Minute)})
	}
	return s
}

func TestScreenNamesTheServerTheRoleAndThePageAC1(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*host.Status)
		want   []string
	}{
		"prime":       {func(*host.Status) {}, []string{"joined to https://satelle.example as trial: signed in as ann, 0 events", "this machine: prime", "page https://satelle.example/f/trial/", "a newer commit fedcba987654 waits"}},
		"stands by":   {func(s *host.Status) { s.Joined.Hosts[0].Prime = false }, []string{"this machine: stands by"}},
		"handed back": {func(s *host.Status) { s.Joined.Hosts[0].HandedBack = true }, []string{"this machine: prime, handed the role back"}},
		"not signed in": {func(s *host.Status) {
			s.Joined.SignedIn, s.Joined.Fault, s.Joined.Hosts = "", "run satelle login", nil
		}, []string{"as trial: run satelle login", "this machine: its role is not known yet"}},
		"no server": {func(s *host.Status) { s.Joined, s.Newer = nil, "" }, []string{"no server: this machine works alone", "no newer commit waits"}},
	} {
		s := busy(0)
		c.change(&s)
		got := strings.Join(frame(s, nil, 80, 24), "\n")
		for _, want := range append(c.want, "trial: serve runs", "applied 0123456789ab", version()) {
			if !strings.Contains(got, want) {
				t.Errorf("%s: the screen does not say %q:\n%s", name, want, got)
			}
		}
		if s.Joined == nil && strings.Contains(got, "page ") {
			t.Errorf("a factory with no server has a page:\n%s", got)
		}
	}
}

func TestScreenHasOneLineForEachActiveStoryThenWhatWaitsTheQueuesAndThePersonAC2(t *testing.T) {
	t.Parallel()
	s := busy(1)
	s.Runs = []host.Line{
		{Item: "sto_a", Title: "Part one", Step: "validate", What: "gate tests", Since: ago(5 * time.Minute)},
		{Item: "sto_a", Title: "Part one", Step: "validate", What: "gate review", Since: ago(time.Hour)},
		{Item: "sto_b", Title: "Part two", Step: "code", What: "the work of the step", Since: ago(time.Minute)},
	}
	s.Places = []host.Line{{Item: "sto_c", Title: "Part three", Step: "code", What: "all places are taken"}}
	got := strings.Join(frame(s, nil, 80, 24), "\n")
	want := `(?s)runs 2\n +sto_a +Part one +validate +gate tests, gate review +for 1h0m\d+s\n +sto_b +Part two +code +the work of the step +for 1m\d+s\n` +
		`.*waits for a place 1\n +sto_c +Part three +code +all places are taken\n.*waits 1\n +sto_00000000 +wait +code +this machine .*queues 1\n +queue0 +waits for more\n.*needs a person 1\n +sto_00000000 +ask +agree +gate owner asks owner +for 1m`
	if !regexp.MustCompile(want).MatchString(got) {
		t.Errorf("the screen is\n%s", got)
	}
}

func TestScreenFits80By24AndCountsWhatDoesNotFitAC3(t *testing.T) {
	t.Parallel()
	long := busy(40)
	long.Joined.SignedIn = strings.Repeat("a long name ", 30)
	for name, s := range map[string]host.Status{"many": busy(40), "a long head": long, "few": busy(1), "none": busy(0)} {
		rows := frame(s, nil, 80, 24)
		text := strings.Join(rows, "\n")
		if len(rows) != 24 || rows[23] != "q ends" {
			t.Errorf("%s: there are %d rows:\n%s", name, len(rows), text)
		}
		for _, row := range rows {
			if cells(row) > 80 || plain(row) != row {
				t.Errorf("%s: %q does not fit, or drives the terminal", name, row)
			}
		}
		shown := 0
		for _, part := range sections(s) {
			at := regexp.MustCompile(`(?m)^` + part.title + ` (\d+)(?:, (\d+) shown)?\n((?:  .*\n)*)`).FindStringSubmatch(text)
			if at == nil {
				t.Errorf("%s: %s is not shown:\n%s", name, part.title, text)
				continue
			}
			n := strings.Count(at[3], "\n")
			if shown += n; n == 0 || at[1] != fmt.Sprint(len(part.rows)) || n < len(part.rows) && at[2] != fmt.Sprint(n) {
				t.Errorf("%s: %d rows of %d stand under %q", name, n, len(part.rows), at[0])
			}
		}
		if name == "many" && (shown != 11 || !regexp.MustCompile(`(?m)^  sto_00000000  run .*…  validate  .*  for 100h0m\d+s$`).MatchString(text)) {
			t.Errorf("%d rows are shown, or a cell that must stay whole is cut:\n%s", shown, text)
		}
	}
	for width := 1; width < 30; width++ {
		if rows := frame(busy(9), nil, width, width); len(rows) != width {
			t.Errorf("a terminal of %d rows gets %d", width, len(rows))
		}
	}
	if rows := frame(unread("/x/factory"), errors.New("broken"), 80, 24); rows[0] != "factory" || rows[1] != version() || rows[2] != "broken" {
		t.Errorf("a fault is shown as %q", rows)
	}
}

func TestScreenSaysWhatStatusSaysAC6(t *testing.T) {
	t.Parallel()
	s := busy(1)
	s.Runs[0].Title = "Part one"
	s.Waits[0].What = "is due"
	var out bytes.Buffer
	call{out: &out}.print(s)
	said := out.String()
	for _, row := range frame(s, nil, 200, 60) {
		for _, cell := range regexp.MustCompile(` {2,}`).Split(strings.TrimSpace(row), -1) {
			if cell = regexp.MustCompile(` 1$`).ReplaceAllString(cell, ""); cell != "q ends" && !strings.Contains(said, cell) {
				t.Errorf("the screen says %q, and status does not:\n%s", cell, said)
			}
		}
	}
}

func TestStatusSaysWhichHostCannotWorkAndWhyAC4(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Offer: json.RawMessage(`{"items":0,"cannot":"the commit is away"}`)},
		cloud.Host{ID: 3, Machine: "pi", Offer: json.RawMessage(`{"items":0,"cannot":"the commit is lost"}`)})
	s.Runs = []host.Line{{Item: "sto_a", Step: "validate", What: "gate tests", Since: ago(time.Minute), Host: "mac (host 2)"}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	for _, want := range []string{`mac  +.*cannot work: the commit is away, does sto_a validate`, `pi  +.*cannot work: the commit is lost  +does not say`} {
		if !regexp.MustCompile(want).MatchString(out.String()) {
			t.Errorf("AC4: status does not say %q:\n%s", want, out.String())
		}
	}
}

func TestAC2OnlyAFailedAgentIsListedAsNotWorking(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Agents = []cloud.Agent{{Name: "coder", State: cloud.Working, Checked: *ago(time.Minute)}, {Name: "planner", State: cloud.Failing, Reason: "no sign-in", Checked: *ago(time.Minute)},
		{Name: "writer", State: cloud.AtLimit, Until: *ago(-time.Hour), Checked: *ago(time.Minute)}, {Name: "reviewer", State: cloud.Unchecked},
		{Name: "spare", State: cloud.Unchecked, Checked: *ago(24 * time.Hour)}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	const at = `\d{4}-\d\d-\d\d \d\d:\d\d:\d\d`
	for name, c := range map[string]struct{ text, two, does string }{
		"status":     {out.String(), "", " +satelle doctor"},
		"the screen": {strings.Join(frame(s, nil, 120, 40), "\n"), " 2", ""},
	} {
		c.text = c.text[max(0, strings.Index(c.text, "agents not working")):]
		want := `agents not working` + c.two + `\n +planner +failing +no sign-in +checked ` + at + c.does + `\n +writer +at its limit until ` + at + ` +checked ` + at + c.does +
			`\n+agents not checked lately` + c.two + `\n +reviewer +never checked\n +spare +checked ` + regexp.QuoteMeta(clock(s.Agents[4].Checked)) + `\n`
		if !regexp.MustCompile(want).MatchString(c.text) || strings.Contains(c.text, "coder") {
			t.Errorf("%s is\n%s", name, c.text)
		}
	}
}

func TestAC6StatusAndTheScreenShowTheLevelBesideTheModel(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Agents = []cloud.Agent{{Name: "coder", Program: "claude", Model: "opus", Effort: "xhigh", State: cloud.Working}, {Name: "planner", Program: "agy", Model: "gemini-helium", Effort: "medium", State: cloud.Failing}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	for name, text := range map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 80, 24), "\n")} {
		if !regexp.MustCompile(`agents.*\n +coder +claude +opus +effort xhigh *\n +planner +agy +gemini-helium +effort medium *\n`).MatchString(text) {
			t.Errorf("%s is\n%s", name, text)
		}
	}
}

func TestAC2StatusAndTheScreenNameAnAgentToChange(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Agents = []cloud.Agent{{Name: "coder", Program: "claude", Model: "opus", Effort: "medium", State: cloud.Working},
		{Name: "planner", Program: "agy", Model: "gemini-helium-high", Effort: "high", Change: `model = "gemini-helium" with effort = "high"`, State: cloud.Working}}
	texts := func() map[string]string {
		var out bytes.Buffer
		call{out: &out}.print(s)
		return map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 100, 24), "\n")}
	}
	for name, text := range texts() {
		if !regexp.MustCompile(`agents to change.*\n +planner +in agents.toml write model = "gemini-helium" with effort = "high" *\n`).MatchString(text) {
			t.Errorf("%s is\n%s", name, text)
		}
	}
	s.Agents[1].Change = ""
	for name, text := range texts() {
		if strings.Contains(text, "agents to change") {
			t.Errorf("%s still is\n%s", name, text)
		}
	}
}

func TestAC4StatusNamesWhatAMachineLacksAndWhy(t *testing.T) {
	t.Parallel()
	s := busy(0)
	offer := json.RawMessage(`{"lacks":{"tool pen":"the sum is another","agent scribe":"shown elsewhere"}}`)
	s.Lacks = []cloud.Lack{{What: "the hub", Why: "it does not answer"}}
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Offer: offer}, cloud.Host{ID: 3, Machine: "pi", Offer: offer, Gone: true}, cloud.Host{ID: 4, Machine: "own", This: true, Offer: offer})
	var out bytes.Buffer
	call{out: &out}.print(s)
	for name, text := range map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 120, 40), "\n")} {
		if !regexp.MustCompile(`machines lack.*\n +this machine +the hub +it does not answer *\n +mac +tool pen +the sum is another *\n`).MatchString(text) || strings.Contains(text, "scribe") || strings.Count(text, "tool pen") != 1 {
			t.Errorf("AC4: %s is\n%s", name, text)
		}
	}
}

func TestStatusAndTheScreenSayWhichHostDoesWhatAC7(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac"}, cloud.Host{ID: 3, Machine: "pi"})
	s.Runs = []host.Line{
		{Item: "sto_a", Step: "validate", What: "gate tests", Since: ago(time.Minute), Host: "nuc (host 1)", Gate: "tests", Who: "tests@nuc"},
		{Item: "sto_a", Step: "validate", What: "gate review", Since: ago(time.Minute), Host: "mac (host 2)", Gate: "review", Who: "reviewer@mac"},
	}
	var out bytes.Buffer
	call{out: &out}.print(s)
	said := out.String()
	for text, want := range map[string]string{said: "tests@nuc, reviewer@mac  gate tests, gate review", strings.Join(frame(s, nil, 200, 24), "\n"): "gate tests on nuc, gate review on mac"} {
		if !strings.Contains(text, want) {
			t.Errorf("it does not say %q:\n%s", want, text)
		}
	}
	for _, want := range []string{`\nmachines\n +nuc +prime .*does sto_a validate +this machine`, `mac .*does sto_a validate`, `pi .*does nothing now`} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	s.Joined.Hosts[2].Machine = "nuc"
	out.Reset()
	call{out: &out}.print(s)
	said = out.String()
	if text, want := strings.Join(frame(s, nil, 200, 24), "\n"), "gate tests on nuc (machine 1), gate review on mac"; !strings.Contains(text, want) {
		t.Errorf("AC1: the screen does not say %q:\n%s", want, text)
	}
	for _, want := range []string{`nuc \(machine 1\) +prime .*does sto_a validate`, `mac +stands by .*does sto_a validate`, `nuc \(machine 3\) +stands by .*does nothing now`} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("AC1: status does not say %q:\n%s", want, said)
		}
	}
}

func TestAC1TheLogNamesMachines(t *testing.T) {
	t.Parallel()
	checked := func(sequence uint64, name string) ledger.Event {
		return ledger.Event{Sequence: sequence, Operation: "host.checked", Evidence: fmt.Sprintf(`{"Host":%q,"Agent":"coder","State":"working"}`, name)}
	}
	said := func(known []cloud.Host, events ...ledger.Event) string {
		var out bytes.Buffer
		call{out: &out}.entries(entries(events), known)
		return out.String()
	}
	nuc := []cloud.Host{{ID: 1, Machine: "nuc"}}
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"one":                         {said(nuc, checked(1, "nuc (host 1)")), []string{"machine.checked coder on nuc working"}},
		"no server":                   {said(nil, checked(1, "nuc")), []string{"machine.checked coder on nuc working"}},
		"another of the name":         {said(append(nuc, cloud.Host{ID: 2, Machine: "nuc"}), checked(1, "nuc (host 1)")), []string{"on nuc (machine 1) working"}},
		"another that is gone":        {said(nuc, checked(1, "nuc (host 1)"), checked(2, "nuc (host 4)")), []string{"on nuc (machine 1) working", "on nuc (machine 4) working"}},
		"the machines cannot be read": {said(nil, checked(1, "nuc (host 1)"), checked(2, "mac (host 2)")), []string{"on nuc working", "on mac working"}},
	} {
		for _, want := range c.want {
			if !strings.Contains(c.text, want) {
				t.Errorf("%s: the log does not say %q:\n%s", name, want, c.text)
			}
		}
	}
}

func TestAC4ProgramsStillReadTheNamesTheyKnow(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac"})
	s.Runs = []host.Line{{Item: "sto_a", Step: "code", What: "work", Since: ago(time.Minute), Host: "mac (host 2)", Who: "coder@mac"}}
	s.Remotes = &host.Remotes{Runs: []engine.RemoteRun{{ID: "rem_1", Name: "far", Host: "host 2", Started: *ago(time.Hour), Joined: *ago(time.Hour)}}}
	var people, programs bytes.Buffer
	call{out: &people}.print(s)
	for _, want := range []string{"  code  coder@mac    for ", "  on mac, does nothing now"} {
		if !strings.Contains(people.String(), want) {
			t.Errorf("people do not read %q:\n%s", want, people.String())
		}
	}
	if err := (call{out: &programs}).encode(s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Host": "mac (host 2)"`, `"Host": "host 2"`, `"Hosts": [`, `"machine": "mac"`} {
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

func TestStatusAndTheScreenShowTheLoadAndWhy(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Joined.Hosts = append(s.Joined.Hosts, cloud.Host{ID: 2, Machine: "mac", Serves: true, Offer: json.RawMessage(`{"load":{"number":1,"most":4,"why":"free memory is 5%"}}`)})
	said := func(name string, want ...string) {
		t.Helper()
		var out bytes.Buffer
		call{out: &out}.print(s)
		for where, text := range map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 200, 24), "\n")} {
			for _, w := range want {
				if !strings.Contains(text, w) {
					t.Errorf("%s: %s does not say %q:\n%s", name, where, w, text)
				}
			}
		}
		if want := "takes 1 of 4 items at once: free memory is 5%"; !strings.Contains(out.String(), want) {
			t.Errorf("status does not say %q of the other host:\n%s", want, out.String())
		}
	}
	said("before the first measurement", "load: not measured yet")
	s.Machine = &cloud.Load{Number: 3, Most: 4, Why: "cpu use is 93% and the most is 80%", Measures: []cloud.Measure{{Name: "cpu use", Value: 93}, {Name: "io pressure", Fault: "gone"}}}
	said("measured", "load: takes 3 of 4 items at once: cpu use is 93% and the most is 80%", "cpu use 93%, io pressure cannot be read")
}

func TestAC4AHostThatStandsByWaitsOnlyForItsOwnWorkToChangeItsProgram(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Change = &host.Change{Next: "satelle 2.9.2", Since: time.Now()}
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nuc", Prime: true}, {ID: 2, Machine: "mac", This: true}}
	s.Runs = []host.Line{
		{Item: "sto_a", Step: "code", What: "work", Host: "nuc (host 1)"},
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

func TestAC1StatusMarksTheHostThatDiffersFromThePrime(t *testing.T) {
	t.Parallel()
	runs := func(version, commit, build, more string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"runs":{"version":%q,"commit":%q,"build":%q%s}}`, version, commit, build, more))
	}
	s := busy(0)
	s.Joined.Hosts = []cloud.Host{
		{ID: 1, Machine: "nuc", Prime: true, Offer: runs("2.9.2", "4567cdef", "release", "")},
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
		`nuc .*satelle 2\.9\.2 commit 4567cdef release\n`,
		`same .*satelle 2\.9\.2 commit 4567cdef release\n`,
		`mac .*satelle 2\.9\.1 commit 0123abcd release +differs from the prime +it does not follow the prime: the disk is full\n`,
		`commit .*satelle 2\.9\.2 commit 0123abcd release +differs from the prime\n`,
		`build .*satelle 2\.9\.2 commit 4567cdef dev +differs from the prime\n`,
		`before .*does not say which satelle it runs\n`,
	} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("status does not say %q:\n%s", want, said)
		}
	}
	for name, text := range map[string]string{"status": said, "the screen": strings.Join(frame(s, nil, 200, 24), "\n")} {
		for _, want := range []string{"serve on this machine runs satelle 2.9.1 commit 0123abcd release, and the prime runs satelle 2.9.2 commit 4567cdef release", "this machine: it does not follow the prime: the disk is full"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q:\n%s", name, want, text)
			}
		}
	}
}

func TestAC5StatusSaysThatThisProgramCannotReadTheAppliedCommit(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Unread, s.Items = "the applied commit 0123456789ab: satelle.toml: unknown key machine.new", 0
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "nuc", Prime: true, Offer: json.RawMessage(`{"runs":{"version":"2.9.2","commit":"4567cdef","build":"release"}}`)}, {ID: 2, Machine: "mac", This: true}}
	var out bytes.Buffer
	call{out: &out}.print(s)
	want := "this program is " + version() + ", which cannot read " + s.Unread + ", and the prime runs satelle 2.9.2 commit 4567cdef release"
	for name, text := range map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 250, 24), "\n")} {
		if !strings.Contains(text, want) || strings.Contains(text, "at most 0") {
			t.Errorf("%s does not say %q:\n%s", name, want, text)
		}
	}
}

func TestAC5StatusAndTheScreenSayWhyNothingNewStarts(t *testing.T) {
	t.Parallel()
	since := time.Now().Add(-10 * time.Minute)
	late, early := time.Now().Add(-time.Minute), time.Now().Add(time.Minute)
	other := cloud.Host{ID: 2, Machine: "attic"}
	for name, c := range map[string]struct {
		change func(*host.Joined)
		want   string
	}{
		"a prime within its time": {func(j *host.Joined) { j.Hosts, j.Until = append(j.Hosts, other), &early },
			"new work starts until " + early.Format(time.TimeOnly) + ", when its time as prime ends"},
		"a prime after its time": {func(j *host.Joined) { j.Hosts, j.Until = append(j.Hosts, other), &late },
			"nothing new starts, because its time as prime ended at " + late.Format(time.TimeOnly) + " and another may be named; what runs goes on"},
		"a worker": {func(j *host.Joined) { j.Hosts = []cloud.Host{{ID: 1, This: true}, {ID: 2, Prime: true}} },
			"nothing new starts, because the prime gives work through the server; what runs goes on"},
		"a started machine that is alone, after its time": {func(j *host.Joined) { j.Started, j.Until = true, &late },
			"nothing new starts, because its time as prime ended at " + late.Format(time.TimeOnly) + " and another may be named; what runs goes on"},
		"a machine that is alone": {func(*host.Joined) {}, "work goes on, because no other machine can be prime"},
		"a machine that cannot work": {func(j *host.Joined) {
			j.Hosts = []cloud.Host{{ID: 1, This: true, Prime: true, Offer: json.RawMessage(`{"items":0,"cannot":"the commit is away"}`)}}
		}, "nothing new starts, because this machine cannot work: the commit is away"},
	} {
		s := busy(9)
		s.Joined.Unsent = 7
		if said := strings.Join(head(s), "\n"); strings.Contains(said, "does not answer") || strings.Contains(said, "starts") {
			t.Errorf("AC5: %s: with a server that answers it says\n%s", name, said)
		}
		s.Joined.Away = &since
		c.change(s.Joined)
		var out bytes.Buffer
		call{out: &out}.print(s)
		small := strings.ReplaceAll(strings.Join(frame(s, nil, 80, 8), " "), "\n", " ")
		for _, want := range []string{"the server does not answer since " + clock(since) + ", and 7 events wait to be sent", c.want} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("AC5: %s: status does not say %q:\n%s", name, want, out.String())
			}
			if !strings.Contains(small, want) {
				t.Errorf("AC5: %s: a small screen does not say %q:\n%s", name, want, small)
			}
		}
	}
}

func TestAC9StatusAndTheScreenMarkStoriesOnAnotherCommit(t *testing.T) {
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
	w.edit("satelle.toml", "items = 4", "items = 5")
	w.commit(w.factory, "The next one")
	w.ok("apply")
	s := w.status()
	if s.Applied == first || s.Commit.Title != "The next one" || s.Commit.Date.IsZero() {
		t.Errorf("%s is applied: %+v", s.Applied, s.Commit)
	}
	for name, text := range map[string]string{"status": w.ok("status"), "the screen": strings.Join(frame(s, nil, 200, 40), "\n")} {
		for _, want := range []string{
			"applied " + s.Applied[:12] + " of " + clock(s.Commit.Date) + ": The next one\n",
			`on another commit( 2)?\n`, id + ` +One +\w+ +on commit ` + first[:12], tried + ` +Try it +\w+ +trial of commit ` + commit[:12],
		} {
			if !regexp.MustCompile(want).MatchString(text) {
				t.Errorf("%s does not say %q:\n%s", name, want, text)
			}
		}
	}
}

func TestAC3TheScreenNamesTheVersionThatServes(t *testing.T) {
	t.Parallel()
	s := busy(0)
	texts := func() map[string]string {
		var out bytes.Buffer
		call{out: &out}.print(s)
		return map[string]string{"status": out.String(), "the screen": strings.Join(frame(s, nil, 80, 24), "\n"),
			"a screen with a fault": strings.Join(frame(s, errors.New("broken"), 80, 24), "\n")}
	}
	s.Serves = line(newer)
	for name, text := range texts() {
		for _, want := range []string{"serve runs " + line(newer), "this program is " + version()} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q:\n%s", name, want, text)
			}
		}
	}
	s.Serves = s.Version
	for name, text := range texts() {
		if strings.Count(text, version()) != 1 || strings.Contains(text, "this program is") {
			t.Errorf("%s does not name the one version once:\n%s", name, text)
		}
	}
}

func TestAC3AScreenThatCannotReadTheFactoryStillNamesTheVersionThatServes(t *testing.T) {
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
	if s, err := look(t.Context(), root, t.TempDir()); err == nil || s.Serves != line(newer) {
		t.Errorf("while it is served, the status names %q, with the fault %v", s.Serves, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if s, err := look(t.Context(), root, t.TempDir()); err == nil || s.Serves != "" {
		t.Errorf("when nothing serves, the status names %q, with the fault %v", s.Serves, err)
	}
}

func TestAC2StatusHasAColumnForWhoAndWhere(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Runs = []host.Line{
		{Item: "sto_a", Title: "One", Step: "validate", What: "gate review", Gate: "review", Who: "reviewer@nuc", Since: ago(time.Minute), Host: "nuc (host 1)"},
		{Item: "sto_b", Title: "Two", Step: "code", What: "the work of the step", Who: "coder@nuc", Since: ago(time.Minute), Host: "nuc (host 1)"},
		{Item: "sto_a", Title: "One", Step: "validate", What: "gate unit", Gate: "unit", Who: "unit@mac", Since: ago(time.Hour), Host: "mac (host 2)"},
		{Item: "sto_c", Title: "Six", Step: "code", What: "gate unit", Gate: "unit", Who: "unit@mac", Since: ago(time.Minute), Host: "mac (host 2)"},
		{Item: "sto_c", Title: "Six", Step: "code", What: "the work of the step", Who: "coder@nuc", Since: ago(time.Minute), Host: "nuc (host 1)"},
	}
	var out bytes.Buffer
	call{out: &out}.print(s)
	want := `(?m)^runs\n  sto_a  One  validate  reviewer@nuc, unit@mac  gate review, gate unit  for 1h0m\d+s\n  sto_b  Two  code      coder@nuc {32,}for 1m\d+s\n  sto_c  Six  code      unit@mac, coder@nuc {5}gate unit {15}for 1m\d+s$`
	if said := out.String(); !regexp.MustCompile(want).MatchString(said) || strings.Contains(said, "the work of the step") {
		t.Errorf("AC2: status is\n%s", said)
	}
}

func TestAC6TheListOfMachinesHasBothNames(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Joined.Hosts = []cloud.Host{{ID: 1, Machine: "omarchy-ann-home", Prime: true, This: true}, {ID: 2, Machine: "omarchy-ann-agents"}, {ID: 3, Machine: "pi"}}
	s.Joined.Shorts = map[int64]string{1: "home", 2: "agents", 3: "pi"}
	s.Runs = []host.Line{{Item: "sto_a", Step: "code", What: "the work of the step", Who: "coder@agents", Since: ago(time.Minute), Host: "omarchy-ann-agents (host 2)"}}
	var people, programs bytes.Buffer
	call{out: &people}.print(s)
	if want := `\nmachines\n  omarchy-ann-home    home    prime .*\n  omarchy-ann-agents  agents  stands by .*\n  pi {26}stands by `; !regexp.MustCompile(want).MatchString(people.String()) {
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
