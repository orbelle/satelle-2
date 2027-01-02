package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	address = "https://satelle.example/f/trial/"
	commit  = "0123abcdef4567890123abcdef4567890123abcd"
	source  = "https://git.example.com/team/trial/commit/" + commit
	second  = "installed 2.9.2    process 0123abcd of 2026-12-22 02:59    server satelle.example"
)

var (
	noon   = time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)
	linked = regexp.MustCompile(`\x1b\]8;;([^\x1b]*)\x1b\\([^\x1b]*)\x1b\]8;;\x1b\\`)
)

func before(d time.Duration) time.Time { return noon.Add(-d) }

func by(who string, e work.Event) work.Event {
	e.Who = who
	return e
}

func happens(d time.Duration, subject, op, step, evidence string, item bool) work.Event {
	return work.Event{Event: ledger.Event{At: before(d).UTC().Format(time.RFC3339Nano), Operation: op, Subject: subject, Station: step, Evidence: evidence}, Item: item}
}

func running(n int) (all []engine.Entry) {
	for i := range n {
		at := before(time.Duration(n-i) * time.Minute)
		all = append(all, engine.Entry{ID: fmt.Sprintf("sto_run%d", i), Title: fmt.Sprintf("Run %d", i), Step: "code", Since: at, Runs: []engine.Working{{Who: "coder@home", Since: at}}})
	}
	return all
}

func trialLive() seen {
	return seen{program: "satelle 2.9.2", live: work.Live{Name: "trial", Page: address, Server: "https://satelle.example", Serving: true, Serves: "satelle 2.9.2",
		Process:  work.Process{Commit: commit, Date: time.Date(2026, 12, 22, 2, 59, 7, 0, time.Local), Link: source},
		Machines: []work.Taken{{Machine: "home", Items: 2, Places: 12, Of: "ann", Does: "lead"}, {Machine: "nut", Items: 1, Places: 3, Of: "bo", Does: "own"}},
		Views: []engine.View{
			{Kind: engine.InActions, Label: "Actions", Entries: []engine.Entry{
				{ID: "sto_asks", Title: "Is the starter factory public or private?", Step: "agree", Stands: engine.Operator, Asks: engine.Operator, Since: before(35 * time.Minute)},
				{Queue: "release", What: "queue release holds 2 and waits to be started by person", Stands: engine.Operator, Asks: engine.Operator},
				{ID: "sto_stops", Title: "A story stays apart until the release merges it", Step: "blocked", Stands: engine.Orchestrator, Asks: engine.Orchestrator, Since: before(time.Hour), Fault: true}}},
			{Kind: engine.InRunning, Label: "Running", Entries: []engine.Entry{
				{ID: "tsk_1", Step: "integration", Since: before(9 * time.Minute), Runs: []engine.Working{{Who: "integration@nut"}}},
				{ID: "sto_gates", Title: "A full backlog makes the factory finish what it has begun before it takes in more", Step: "validate", Since: before(32 * time.Second),
					Runs: []engine.Working{{Who: "unit@home"}, {Who: "reviewer@home"}, {Who: "unit@home"}}},
				{ID: "sto_wide", Title: "日本語の題名", Step: "code", Since: before(26 * time.Hour), Runs: []engine.Working{{Who: "coder@home"}}}}},
			{Kind: engine.InBefore, Name: "inbox", Label: "inbox", Entries: make([]engine.Entry, 11)},
			{Kind: engine.InBefore, Name: "empty", Label: "empty"},
			{Kind: engine.InHold, Label: "On hold", Entries: make([]engine.Entry, 2)},
			{Kind: engine.InStart, Name: "backlog", Label: "backlog", Room: &engine.Intake{Waiting: 24, Limit: 15}, Entries: make([]engine.Entry, 25)},
			{Kind: engine.InQueue, Name: "a/b", Label: "a/b", Entries: make([]engine.Entry, 1)},
			{Kind: engine.InWaiting, Label: "Waiting"},
		},
		Next: engine.View{Kind: engine.InNext, Label: "Next", Entries: []engine.Entry{
			{ID: "sto_next", Title: "The words of a page are read aloud to who asks for it", Step: "code", What: "waits for a machine: step code", Since: before(4 * time.Minute)},
			{ID: "sto_queue", Title: "Print it", Step: "approved", What: "waits in queue release", Since: before(3 * time.Hour)}}},
		Agents: []work.AgentAt{{Agent: "reviewer", Machine: "nut", State: "failing"}},
		Latest: []work.Event{
			by("integration@nut", happens(time.Minute, "tsk_1", engine.OpStarted, "integration", `{}`, true)),
			happens(2*time.Minute, "sto_plan", engine.OpMoved, "plan", `{"To":"code"}`, true),
			by("planner@home", happens(3*time.Minute, "sto_plan", engine.OpFinished, "plan", `{"Verdict":"passed"}`, true)),
			by("reviewer@nut", happens(4*time.Minute, "sto_plan", engine.OpFinished, "plan", `{"Gate":"plan-review","Verdict":"failed"}`, true)),
			by("ann", happens(5*time.Minute, "sha256:x", engine.OpApplied, "", `{"Set":{"Source":"0123abcd"}}`, false)),
			happens(6*time.Minute, "", factory.OpChecked, "", `{"Host":"nut (host 2)","Agent":"reviewer","State":"failing"}`, false),
		}}}
}

func unlinked(rows []string) []string {
	var plain []string
	for _, row := range rows {
		plain = append(plain, strings.NewReplacer(red, "", yellow, "", magenta, "", usual, "").Replace(linked.ReplaceAllString(row, "$2")))
	}
	return plain
}

func shownAt(t *testing.T, s seen, width, height int) (rows []string, text string) {
	t.Helper()
	rows = unlinked(frame(s, noon, width, height))
	text = strings.Join(rows, "\n")
	if len(rows) != height {
		t.Errorf("%d rows, and not %d:\n%s", len(rows), height, text)
	}
	for _, row := range rows {
		if cells(row) > width || plain(row) != row {
			t.Errorf("%q does not fit in %d columns, or drives the terminal", row, width)
		}
	}
	return rows, text
}

func TestTheWholeScreenIsAsKept(t *testing.T) {
	t.Parallel()
	for _, width := range []int{80, 200} {
		s := trialLive()
		shownAt(t, s, width, 24)
		file := fmt.Sprintf("testdata/screen/%d.txt", width)
		kept, err := os.ReadFile(file)
		got := strings.ReplaceAll(strings.Join(frame(s, noon, width, 24), "\n")+"\n", "\x1b", "␛")
		if err != nil || got != string(kept) {
			t.Errorf("%v: %s keeps\n%s\nand the screen is\n%s", err, file, kept, got)
		}
	}
}

func TestAListWithoutRowsHasItsHeadingWithZero(t *testing.T) {
	t.Parallel()
	for i, title := range []string{"Actions", "Running", "Next"} {
		s := trialLive()
		of := []*engine.View{&s.live.Views[0], &s.live.Views[1], &s.live.Next}[i]
		of.Entries = nil
		rows, text := shownAt(t, s, 80, 24)
		at := slices.Index(rows, title+" 0")
		if at < 0 || strings.HasPrefix(rows[at+1], " ") {
			t.Errorf("without entries in %s the screen is\n%s", title, text)
		}
	}
}

func TestTheLastLineKeepsEveryCountWhenItIsNarrow(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views = nil
	for i := range 9 {
		name := fmt.Sprintf("a-step-with-a-long-name-%d", i)
		s.live.Views = append(s.live.Views, engine.View{Kind: engine.InBefore, Name: name, Label: name, Entries: make([]engine.Entry, 100+i)})
	}
	for _, width := range []int{80, 120, 400} {
		rows, _ := shownAt(t, s, width, 24)
		for i := range 9 {
			if !strings.Contains(rows[23]+" ", fmt.Sprintf(" %d ", 100+i)) {
				t.Errorf("at %d columns the count %d is not in %q", width, 100+i, rows[23])
			}
		}
		if whole := strings.Contains(rows[23], "a-step-with-a-long-name-8 108"); whole != (width == 400) {
			t.Errorf("at %d columns the last line is %q", width, rows[23])
		}
	}
}

func TestTheAgeStandsAtTheEdgeWhateverTheTitle(t *testing.T) {
	t.Parallel()
	for name, title := range map[string]string{"none": "", "short": "One", "long": strings.Repeat("a long title ", 30), "wide": strings.Repeat("日本語", 60), "control": "run \x1b[2J\n\x1b]8;;x\x1b\\ " + strings.Repeat("on ", 90)} {
		for _, width := range []int{60, 80, 81, 200} {
			s := trialLive()
			s.live.Views[1].Entries = []engine.Entry{{ID: "sto_one", Title: title, Step: strings.Repeat("step", 9), Since: before(5 * time.Minute), Runs: []engine.Working{{Who: strings.Repeat("coder", 9) + "@home"}}}}
			rows, text := shownAt(t, s, width, 24)
			i := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "  sto_one") })
			if i < 0 || cells(rows[i]) != width || !strings.HasSuffix(rows[i], "  5m") {
				t.Errorf("%s at %d columns:\n%s", name, width, text)
			}
		}
	}
}

func TestEachIDCountAndTheFactoryLinkToTheirPages(t *testing.T) {
	t.Parallel()
	got := map[string]string{}
	text := strings.NewReplacer(yellow, "", usual, "").Replace(strings.Join(frame(trialLive(), noon, 200, 40), "\n"))
	links := linked.FindAllStringSubmatchIndex(text, -1)
	for i := 0; i < len(links); i++ {
		to, says, end := text[links[i][2]:links[i][3]], text[links[i][4]:links[i][5]], links[i][1]
		for i+1 < len(links) && links[i+1][0] == end && text[links[i+1][2]:links[i+1][3]] == to {
			i++
			says, end = says+text[links[i][4]:links[i][5]], links[i][1]
		}
		if was, twice := got[says]; twice && was != to {
			t.Errorf("%s leads to %s and to %s", says, was, to)
		}
		got[says] = to
	}
	want := map[string]string{"trial": address, "0123abcd": source, "Actions 3": address + "needs", "Running 3": address + "running", "Next 2": address, "sto_next": address + "stories/sto_next", "sto_queue": address + "stories/sto_queue", "sto_asks": address + "stories/sto_asks", "release": address + "queues/release",
		"sto_stops": address + "stories/sto_stops", "sto_gates": address + "stories/sto_gates", "tsk_1": address + "stories/tsk_1", "sto_wide": address + "stories/sto_wide", "sto_plan": address + "stories/sto_plan",
		"inbox 11": address + "before/inbox", "On hold 2": address + "hold", "backlog 24 of 15": address + "start/backlog", "a/b 1": address + "queues/a%2Fb"}
	for text, to := range want {
		if got[text] != to {
			t.Errorf("%s leads to %q, and not to %s", text, got[text], to)
		}
	}
	if len(got) != len(want) {
		t.Errorf("the links are %v", got)
	}
}

func TestTheNewRequestsComeFirstInTheLastLineAndLeadToTheirView(t *testing.T) {
	t.Parallel()
	last := func(s seen) string { return frame(s, noon, 200, 24)[23] }
	without := linked.FindAllStringSubmatch(last(trialLive()), -1)
	for _, n := range []int{3, 0} {
		s := trialLive()
		s.live.Inbox = &engine.View{Kind: engine.InInbox, Label: "Wishes", Entries: make([]engine.Entry, n)}
		row, text := last(s), fmt.Sprintf("Wishes %d", n)
		links := linked.FindAllStringSubmatch(row, -1)
		if !strings.HasPrefix(row, links[0][0]) || links[0][1] != address+"inbox" || links[0][2] != text {
			t.Errorf("the last line does not begin with a link of %q to the view: %q", text, row)
		}
		if !slices.EqualFunc(links[1:], without, slices.Equal[[]string]) {
			t.Errorf("the other counts are %q, and were %q", links[1:], without)
		}
		s.live.Page = ""
		if got := last(s); got != unlinked([]string{row})[0] {
			t.Errorf("without a page the last line is %q", got)
		}
	}
}

func TestWithoutAServerTheScreenIsTheSameWithoutLinks(t *testing.T) {
	t.Parallel()
	with, without := trialLive(), trialLive()
	without.live.Page, without.live.Process.Link = "", ""
	for _, width := range []int{80, 200} {
		got := frame(without, noon, width, 24)
		if strings.Contains(strings.Join(got, ""), "\x1b]") {
			t.Errorf("without a server there is a link: %q", got)
		}
		if want := linked.ReplaceAllString(strings.Join(frame(with, noon, width, 24), "\n"), "$2"); strings.Join(got, "\n") != want {
			t.Errorf("without a server the screen is\n%s\nand with one\n%s", strings.Join(got, "\n"), want)
		}
	}
}

func TestUnderTheHeadStandsOneLineForEachFaultAndNothingElse(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*seen)
		want   string
	}{
		"nothing":    {func(*seen) {}, ""},
		"not served": {func(s *seen) { s.live.Serving = false }, "the factory is not served: run satelle serve"},
		"no answer":  {func(s *seen) { s.live.Away = before(3 * time.Minute) }, "the server has not answered for 3m"},
		"unsent":     {func(s *seen) { s.live.Unsent, s.live.Waits = 7, before(2*time.Minute) }, "7 events wait to be sent, the first for 2m"},
		"agents": {func(s *seen) {
			s.live.Agents = []work.AgentAt{{Agent: "coder", Machine: "home", State: "failing"}, {Agent: "reviewer", Machine: "nut", State: "at its limit"}}
		}, "an agent does not work: coder@home is failing, reviewer@nut is at its limit"},
		"lacks": {func(s *seen) {
			s.live.Lacks = []work.LackAt{{Machine: "home", What: "the hub"}, {Machine: "nut", What: "tool pen"}}
		}, "a machine lacks something: home lacks the hub, nut lacks tool pen"},
		"versions": {func(s *seen) {
			s.live.Serves, s.live.Differs = "satelle 2.9.1", []work.RunsAt{{Machine: "nut", Version: "satelle 2.9.0"}, {Machine: "pi", Version: "satelle 2.8.0"}}
		}, "another version: serve runs 2.9.1, this program is 2.9.2; nut runs 2.9.0; pi runs 2.8.0"},
		"another commit": {func(s *seen) { s.live.Serves = "satelle 2.9.2 commit 0123" }, "another version: serve runs satelle 2.9.2 commit 0123, this program is satelle 2.9.2"},
		"installed":      {func(s *seen) { s.installed = errors.New("broken") }, "a newer version is installed: q, then satelle, goes on with it: broken"},
	} {
		s := trialLive()
		s.live.Agents = nil
		c.change(&s)
		rows, text := shownAt(t, s, 120, 24)
		end := slices.Index(rows, "")
		if got := strings.Join(rows[2:end], "\n"); got != c.want {
			t.Errorf("%s: under the head stands %q, and not %q:\n%s", name, got, c.want, text)
		}
	}
	s := trialLive()
	s.live.Serving, s.live.Away, s.live.Unsent, s.live.Waits, s.installed = false, before(time.Hour), 7, before(time.Hour), errors.New("broken")
	s.live.Lacks = []work.LackAt{{Machine: "home", What: "the hub"}}
	if rows, text := shownAt(t, s, 120, 30); slices.Index(rows, "") != 8 {
		t.Errorf("six faults have not a line each:\n%s", text)
	}
}

func TestTheSecondLineSaysVersionProcessAndServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*seen)
		want   string
	}{
		"all is known": {func(*seen) {}, second},
		"no server":    {func(s *seen) { s.live.Server = "" }, "installed 2.9.2    process 0123abcd of 2026-12-22 02:59"},
		"no date":      {func(s *seen) { s.live.Process.Date = time.Time{} }, "installed 2.9.2    process 0123abcd    server satelle.example"},
		"another program is installed and cannot be gone to": {func(s *seen) { s.installed = errors.New("broken") },
			"this program 2.9.2    process 0123abcd of 2026-12-22 02:59    server satelle.example"},
	} {
		s := trialLive()
		c.change(&s)
		if rows, _ := shownAt(t, s, 200, 24); rows[1] != c.want {
			t.Errorf("%s: the second line is %q, and not %q", name, rows[1], c.want)
		}
	}
}

func TestTheScreenAndStatusSayTheSameOfANewerCommit(t *testing.T) {
	t.Parallel()
	for _, applies := range []string{"", "substrate"} {
		for _, newer := range []string{"", strings.Repeat("89abcdef", 5)} {
			var out strings.Builder
			call{ctx: t.Context(), out: &out}.print(work.Status{Name: "trial", Version: "satelle 2.9.2", Newer: newer, Applies: applies})
			said := regexp.MustCompile(`(?m)^.*newer commit.*$`).FindString(out.String())
			s := trialLive()
			s.live.Process.Newer, s.live.Process.Applies = newer, applies
			rows, _ := shownAt(t, s, 200, 24)
			if said == "" || strings.Contains(rows[1], "newer commit") != (newer != "") || newer != "" && !strings.Contains(rows[1], "    "+said+"    ") {
				t.Errorf("status says %q, and the screen %q", said, rows[1])
			}
		}
	}
}

func TestTheSecondLineIsLeftOutBeforeAnyStory(t *testing.T) {
	t.Parallel()
	stories := []string{"sto_asks", "release", "sto_stops", "sto_gates", "tsk_1", "sto_wide"}
	for height := 5; height <= 40; height++ {
		rows, text := shownAt(t, trialLive(), 200, height)
		seen := 0
		for _, id := range stories {
			if strings.Contains(text, "\n  "+id+" ") {
				seen++
			}
		}
		there := rows[1] == second
		if there != (height >= 14) || (seen == len(stories)) != (height >= 13) || strings.Contains(text, "installed") != there {
			t.Errorf("at %d rows %d stories are shown, and the second line is there: %v\n%s", height, seen, there, text)
		}
	}
}

func TestAnAgeHasOneUnit(t *testing.T) {
	t.Parallel()
	const day = 24 * time.Hour
	for d, want := range map[time.Duration]string{-time.Second: "0s", 0: "0s", 32*time.Second + 900*time.Millisecond: "32s", 59 * time.Second: "59s", time.Minute: "1m", 5*time.Minute + 59*time.Second: "5m",
		59 * time.Minute: "59m", time.Hour: "1h", 2*time.Hour + 59*time.Minute: "2h", day - time.Second: "23h", day: "1d", 3*day + time.Hour: "3d", 100 * day: "100d"} {
		if got := age(d); got != want {
			t.Errorf("%s is shown as %s, and not as %s", d, got, want)
		}
	}
}

func eventsIn(text string) int {
	_, text, _ = strings.Cut(text, "\nLatest\n")
	return len(regexp.MustCompile(`(?m)^  \d\d:\d\d  `).FindAllString(text, -1))
}

func TestLatestTakesTheHeightThatTheListsLeave(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Latest = nil
	for i := range 40 {
		s.live.Latest = append(s.live.Latest, happens(time.Duration(i)*time.Minute, fmt.Sprintf("sto_e%d", i), engine.OpStarted, "code", `{}`, true))
	}
	for height, want := range map[int]int{12: 0, 13: 0, 14: 0, 15: 0, 16: 1, 17: 2, 18: 3, 21: 3, 22: 4, 24: 6, 40: 22, 60: 40} {
		_, text := shownAt(t, s, 80, height)
		if got := eventsIn(text); got != want {
			t.Errorf("at %d rows %d events are shown, and not %d:\n%s", height, got, want, text)
		}
		if at := strings.Index(text, "Latest\n"); want != 0 && !strings.HasPrefix(text[at:], "Latest\n  12:00  sto_e0 ") || want == 0 && at >= 0 {
			t.Errorf("at %d rows the newest is not first, or there is a title alone:\n%s", height, text)
		}
	}
}

func TestLatestNamesWhoDidItBeforeTheWords(t *testing.T) {
	t.Parallel()
	s := trialLive()
	_, text := shownAt(t, s, 80, 40)
	want := "\nLatest\n" +
		"  11:59  tsk_1     integration@nut  integration started\n" +
		"  11:58  sto_plan                   now at code\n" +
		"  11:57  sto_plan  planner@home     plan passed\n" +
		"  11:56  sto_plan  reviewer@nut     plan-review failed\n" +
		"  11:55            ann              applied commit 0123abcd, brought by no story\n" +
		"  11:54                             machine.checked reviewer on nut failing\n"
	if !strings.Contains(text, want) {
		t.Errorf("the screen does not say\n%s\nbut\n%s", want, text)
	}
	for i := range s.live.Latest {
		s.live.Latest[i].Who = ""
	}
	if _, text = shownAt(t, s, 80, 40); !strings.Contains(text, "  11:59  tsk_1     integration started\n  11:58  sto_plan  now at code\n") {
		t.Errorf("nobody is named, and there is a place for it:\n%s", text)
	}
}

func TestTheWordsOfAnEventAreCutBeforeWhoDidIt(t *testing.T) {
	t.Parallel()
	_, text := shownAt(t, trialLive(), 40, 40)
	for _, want := range []string{"\n  11:59  tsk_1     integration@nut  int…\n", "\n  11:56  sto_plan  reviewer@nut     pla…\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
}

func TestLatestNamesAnActionByItsIDAndNotByWhatItAsks(t *testing.T) {
	t.Parallel()
	s := trialLive()
	asked := happens(time.Minute, "sto_a", engine.OpAsked, "code", `{"Call":{"Kind":"do","Title":"Buy ink","Reason":"it costs money","By":"coder"}}`, true)
	asked.Sequence = 412
	s.live.Latest = []work.Event{happens(0, "sto_a", engine.OpReleased, "code", `{"ID":412,"Reason":"it needs a key"}`, true), asked}
	_, text := shownAt(t, s, 80, 40)
	if !strings.Contains(text, "  sto_a  released 412\n") || !strings.Contains(text, "  sto_a  asked for action 412\n") || strings.Contains(text, "Buy ink") {
		t.Errorf("the screen is\n%s", text)
	}
}

func TestAnActionOnTheScreenBeginsWithItsKindAndSaysWhenItIsOnlyForYou(t *testing.T) {
	t.Parallel()
	calls := map[string]*engine.OpenCall{"sto_plain": nil}
	for _, kind := range []string{"do", "decide"} {
		open := engine.OpenCall{Call: engine.Call{Kind: kind, Only: "the card"}, For: engine.ForPerson, First: true}
		marked := open
		marked.Mark = "the account at the bank"
		calls["sto_"+kind], calls["un_"+kind] = &marked, &open
	}
	calls["sto_allow"] = &engine.OpenCall{Call: engine.Call{Kind: "allow"}, For: engine.ForPerson, Mark: "the permission"}
	asked := engine.OpenCall{Call: engine.Call{Kind: "decide", Title: "May it go? " + strings.Repeat("again ", 40), Gate: "must-hold"}, For: engine.ForPerson, First: true}
	passed := asked
	passed.Mark = "the verdict of gate must-hold"
	calls["sto_gate"], calls["un_gate"] = &passed, &asked
	for _, width := range []int{80, 200} {
		s := trialLive()
		s.live.Views[0].Entries = nil
		for id, call := range calls {
			s.live.Views[0].Entries = append(s.live.Views[0].Entries, engine.Entry{ID: id, Title: "Say only you to the reader " + strings.Repeat("again ", 40),
				Step: strings.Repeat("step", 9), Asks: strings.Repeat("coder", 9), Since: before(5 * time.Minute), Call: call})
		}
		rows := frame(s, noon, width, 24)
		_, text := shownAt(t, s, width, 24)
		if width == 200 && !strings.Contains(text, "decide, waits for the orchestrator: May it go?") {
			t.Errorf("a question is not the line of its item:\n%s", text)
		}
		for id, want := range map[string]string{"sto_do ": "  do, " + magenta + "only you" + usual + ": S", "sto_decide ": "  decide, " + magenta + "only you" + usual + ": S", "sto_allow ": "  allow, " + magenta + "only you" + usual + ": S",
			"un_do ": "  do, waits for the orchestrator: S", "un_decide ": "  decide, waits for the orchestrator: ", "sto_plain ": "  Say only you",
			"sto_gate ": "  decide, " + magenta + "only you" + usual + ": M", "un_gate ": "  decide, waits for the orchestrator: "} {
			i := slices.IndexFunc(unlinked(rows), func(row string) bool { return strings.Contains(row, id) })
			marks := strings.Count(want, magenta)
			if i < 0 || !strings.Contains(rows[i], want) || strings.Count(rows[i], magenta) != marks || strings.Count(rows[i], usual) != marks || !strings.HasSuffix(rows[i], "  5m") || cells(unlinked(rows)[i]) != width {
				t.Errorf("%s at %d columns does not say %q:\n%s", id, width, want, text)
			}
		}
	}
}

func TestTheOldestRunningRowsAreLeftOutAndCounted(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views[1].Entries = running(40)
	_, text := shownAt(t, s, 80, 24)
	if !regexp.MustCompile(`(?s)\nActions 3\n  sto_asks .*\n  release .*\n  sto_stops .*\nRunning 40\n  sto_run39 .*\n  sto_run27 [^\n]*\n  27 older ones run too\nNext 2\n  2 more\ninbox `).MatchString(text) || strings.Contains(text, "sto_run26") {
		t.Errorf("the screen is\n%s", text)
	}
	s.live.Views[0].Entries = running(40)
	if _, text = shownAt(t, s, 80, 24); !regexp.MustCompile(`(?s)\nActions 40\n  sto_run0 .*\n  sto_run14 [^\n]*\n  25 more\nRunning 40\n  40 older ones run too\nNext 2\n  2 more\ninbox `).MatchString(text) {
		t.Errorf("with too many actions the screen is\n%s", text)
	}
	for size := 1; size < 30; size++ {
		shownAt(t, s, size, size)
	}
}

func doingLive() seen {
	s := trialLive()
	runs := s.live.Views[1].Entries
	runs[0].Runs[0].Event, runs[2].Runs[0].Event = 1, 5
	for i := range runs[1].Runs {
		runs[1].Runs[i].Event = uint64(2 + i)
	}
	s.live.Quiet = 5 * time.Minute
	s.live.Does = map[uint64]work.Did{
		1: {What: "ok ./host", At: before(9 * time.Minute), Heard: before(5 * time.Minute)},
		2: {What: "runs " + strings.Repeat("a long command ", 20), At: before(4 * time.Second), Heard: before(time.Second)},
		3: {What: "reads \x1b[2Ja.go", At: before(20 * time.Minute), Heard: before(5*time.Minute - time.Second)},
		5: {Heard: before(7 * time.Minute)},
	}
	return s
}

func TestUnderARunningRowStandsWhatItDoesOrHowLongItIsQuiet(t *testing.T) {
	t.Parallel()
	for _, width := range []int{80, 200} {
		s := doingLive()
		rows, text := shownAt(t, s, width, 30)
		under := func(id string) (found []string) {
			at := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "  "+id) })
			for _, row := range rows[at+1:] {
				if !strings.HasPrefix(row, "             ") {
					break
				}
				found = append(found, strings.TrimPrefix(row, "             "))
			}
			return found
		}
		if got := under("tsk_1"); !slices.Equal(got, []string{"quiet for 5m, last: ok ./host"}) {
			t.Errorf("under the quiet one stands %q:\n%s", got, text)
		}
		if got := under("sto_wide"); !slices.Equal(got, []string{"quiet for 7m"}) {
			t.Errorf("under the one that never said anything stands %q:\n%s", got, text)
		}
		got := under("sto_gates")
		if len(got) != 2 || !strings.HasPrefix(got[0], "unit@home: runs a long command a long") || !strings.HasSuffix(got[0], "…, 4s ago") || got[1] != "reviewer@home: reads  [2Ja.go, 20m ago" {
			t.Errorf("under the two gates stands %q:\n%s", got, text)
		}
		for _, row := range frame(s, noon, width, 30) {
			if strings.Contains(row, "Actions ") {
				continue
			}
			quiet := strings.Contains(row, "quiet for")
			if strings.HasPrefix(row, yellow) != quiet || strings.HasSuffix(row, usual) != quiet || strings.Contains(row, "\x1b[2J") {
				t.Errorf("only what is quiet is yellow, and text does not drive the terminal: %q", row)
			}
		}
		s.live.Does = nil
		if _, text := shownAt(t, s, width, 30); strings.Contains(text, "ago") || strings.Contains(text, "quiet") {
			t.Errorf("without a report there is a line:\n%s", text)
		}
	}
	for size := 1; size < 40; size++ {
		shownAt(t, doingLive(), size, 40)
	}
}

func TestWhatIsDoneIsLeftOutBeforeAnyStory(t *testing.T) {
	t.Parallel()
	stories := []string{"sto_asks", "release", "sto_stops", "sto_gates", "tsk_1", "sto_wide"}
	does := regexp.MustCompile(`(?m) ago$|quiet for`)
	most := 0
	for height := 5; height < 40; height++ {
		s := doingLive()
		_, with := shownAt(t, s, 80, height)
		s.live.Does = nil
		_, without := shownAt(t, s, 80, height)
		lines, hidden := len(does.FindAllString(with, -1)), false
		for _, id := range stories {
			here := strings.Contains(without, "\n  "+id+" ")
			hidden = hidden || !here
			if here != strings.Contains(with, "\n  "+id+" ") {
				t.Errorf("at %d rows %s goes for what is done:\n%s", height, id, with)
			}
		}
		if hidden && lines != 0 || lines < most {
			t.Errorf("at %d rows %d lines say what is done, and a story is hidden: %v\n%s", height, lines, hidden, with)
		}
		most = lines
	}
	if most != 4 {
		t.Errorf("with room for all %d lines say what is done", most)
	}
}

func TestAQuestionWithoutWordsStandsWholeUnderItsEntryOrNotAtAll(t *testing.T) {
	t.Parallel()
	question := func(title, yes, no string) engine.Call {
		return engine.Call{Title: title, Options: []engine.Option{{Title: "yes", Follows: yes}, {Title: "no", Follows: no}}}
	}
	long := "The story goes to step print once these pass: gate " + strings.Repeat("of-many, gate ", 20) + "last."
	asks := map[string][]engine.Call{
		"sto_asks":  {question("Does it pass gate one?", long, "It goes to draft."), question("Does it pass gate two?", "It goes to press.", "It begins again.")},
		"sto_gates": {question("Does it pass gate three?", "It goes to code.", "It goes to plan.")},
	}
	entries := regexp.MustCompile(`(?m)^  (sto_asks|release|sto_stops|sto_gates|tsk_1|sto_wide) `)
	for _, width := range []int{80, 200} {
		for height := 5; height <= 40; height++ {
			s := doingLive()
			_, without := shownAt(t, s, width, height)
			s.live.Questions = asks
			rows, with := shownAt(t, s, width, height)
			if got, want := entries.FindAllString(with, -1), entries.FindAllString(without, -1); !slices.Equal(got, want) {
				t.Errorf("at %d rows the entries are %q, and without questions %q:\n%s", height, got, want, with)
			}
			for id, questions := range asks {
				var under []string
				at := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "  "+id+" ") })
				for _, row := range rows[at+1:] {
					if !strings.HasPrefix(row, "    ") {
						break
					}
					under = append(under, strings.TrimSpace(row))
				}
				text := strings.Join(under, " ")
				for _, q := range questions {
					yes, no := "yes: "+q.Options[0].Follows, "no: "+q.Options[1].Follows
					whole := at >= 0 && strings.Contains(text, q.Title+" "+yes+" "+no)
					if !whole && (height == 40 || strings.Contains(with, q.Title) || strings.Contains(with, yes[:20]) || strings.Contains(with, no)) {
						t.Errorf("at %d columns and %d rows %q is not whole under %s:\n%s", width, height, q.Title, id, with)
					}
				}
			}
		}
	}
	for width := 1; width <= 40; width++ {
		s := doingLive()
		s.live.Questions = asks
		shownAt(t, s, width, 40)
	}
}

func TestTheScreenHasNoOtherList(t *testing.T) {
	t.Parallel()
	s := trialLive()
	for i := range s.live.Views {
		if len(s.live.Views[i].Entries) == 0 {
			s.live.Views[i].Entries = make([]engine.Entry, 1)
		}
	}
	rows, text := shownAt(t, s, 120, 60)
	var titles []string
	for i, row := range rows {
		if i+1 < len(rows) && row != "" && !strings.HasPrefix(row, " ") && strings.HasPrefix(rows[i+1], "  ") {
			titles = append(titles, row)
		}
	}
	if want := []string{"Actions 3", "Running 3", "Next 2", "Latest"}; !slices.Equal(titles, want) || strings.Contains(text, "Stopped") {
		t.Errorf("the lists are %q, and not %q:\n%s", titles, want, text)
	}
}

func TestTheScreenListsUnansweredMessagesOldestFirst(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views = nil
	s.live.Wishes = &engine.View{Kind: engine.InWishes, Label: "Messages"}
	for i := range 12 {
		s.live.Wishes.Entries = append(s.live.Wishes.Entries, engine.Entry{ID: fmt.Sprintf("sto_w%d", i), Step: "code", Asks: "ann as user", Title: fmt.Sprintf("%d: wish\nof ann", 40+i), Since: before(time.Duration(60-i) * time.Minute)})
	}
	for height, kept := range map[int]int{40: 12, 12: 5} {
		rows, text := shownAt(t, s, 100, height)
		at := slices.Index(rows, "Messages 12")
		if at < 0 || len(rows) < at+kept+2 {
			t.Fatalf("at %d rows there is no list of messages:\n%s", height, text)
		}
		for i := range kept {
			if want := fmt.Sprintf("  sto_w%d ", i); !strings.HasPrefix(rows[at+1+i], want) || !strings.Contains(rows[at+1+i], fmt.Sprintf("ann as user  %d: wish of ann", 40+i)) {
				t.Errorf("at %d rows line %d is %q", height, i, rows[at+1+i])
			}
		}
		if more := strings.Contains(text, fmt.Sprintf("  %d more", 12-kept)); more != (kept < 12) {
			t.Errorf("at %d rows what is left out is not counted:\n%s", height, text)
		}
	}
	for _, link := range linked.FindAllStringSubmatch(strings.Join(frame(s, noon, 100, 40), "\n"), -1) {
		if strings.HasPrefix(link[2], "Messages") {
			t.Errorf("the heading leads to %s, where there is no page", link[1])
		}
	}
}

func TestAScreenThatCannotReadTheFactorySaysWhy(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.err = errors.New("broken")
	if rows, text := shownAt(t, s, 80, 24); rows[0] != "trial  serves  2.9.2      home of ann, lead 2/12  nut of bo, own 1/3" || rows[1] != "broken" || strings.Trim(text, "\n") != rows[0]+"\nbroken" {
		t.Errorf("a fault is shown as\n%s", text)
	}
}

func TestALineOfNextSaysTheStoryAndWhatItWaitsForAndForHowLong(t *testing.T) {
	t.Parallel()
	title, wait := "Aloud "+strings.Repeat("a long title ", 30), "sto_first is not done "+strings.Repeat("and more ", 30)
	for name, c := range map[string]struct{ title, wait, begins, waits string }{
		"both long":     {title, wait, "Aloud a", "sto_first is"},
		"both wide":     {strings.Repeat("日本語", 60), strings.Repeat("題名", 60), "日本語", "題名題名"},
		"a short title": {"Aloud", "waits for a machine: step code", "Aloud ", "waits for a machine: step code"},
		"a short wait":  {title, "is held", "Aloud a", "is held"},
		"no title":      {"", wait, "", "sto_first is"},
	} {
		for _, width := range []int{80, 200} {
			s := trialLive()
			s.live.Next.Entries = []engine.Entry{{ID: "sto_one", Title: c.title, Step: "code", What: c.wait, Since: before(5 * time.Minute)}}
			rows, text := shownAt(t, s, width, 24)
			i := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "  sto_one ") })
			line := regexp.MustCompile(`^  sto_one +code +` + c.begins + `.*  ` + c.waits + `.*  5m$`)
			if i < 0 || !line.MatchString(rows[i]) || cells(rows[i]) != width {
				t.Errorf("%s at %d columns:\n%s", name, width, text)
			}
		}
	}
}

func TestNextGivesUpItsLinesFirstAndActionsAndRunningLast(t *testing.T) {
	t.Parallel()
	for height := 40; height >= 5; height-- {
		s := doingLive()
		s.live.Wishes = &engine.View{Kind: engine.InWishes, Label: "Messages", Entries: []engine.Entry{{ID: "sto_w0", Title: "1: soon"}, {ID: "sto_w1", Title: "2: later"}}}
		s.live.Schedules = []engine.Scheduled{{Name: "tidy", When: "every 1h0m0s", On: engine.OnFactory, Next: noon}}
		s.live.Next.Entries = nil
		for i := range 14 {
			s.live.Next.Entries = append(s.live.Next.Entries, engine.Entry{ID: fmt.Sprintf("sto_n%d", i), Title: "Later", Step: "code", What: "waits"})
		}
		rows, text := shownAt(t, s, 80, height)
		lines := func(want string) int { return len(regexp.MustCompile(`(?m)^`+want).FindAllString(text, -1)) }
		next, stories := lines(`  sto_n\d+ `), lines(`  (sto_asks|release|sto_stops|sto_gates|tsk_1|sto_wide) `)
		there := []int{next, eventsIn(text), lines(`.*( ago|quiet for .*)$`), lines(`installed `), lines(`Schedules 1$`) + lines(`  tidy `), lines(`  sto_w\d `), stories}
		for i, all := range []int{14, 3, 4, 1, 2, 2, 6} {
			if there[i] < all && slices.Max(append([]int{0}, there[:i]...)) != 0 {
				t.Errorf("at %d rows lines are left out before others that go first, %v are there:\n%s", height, there, text)
			}
		}
		at := slices.Index(rows, "Next 14")
		switch {
		case stories == 6 && at < 0:
			t.Errorf("at %d rows Next has no heading:\n%s", height, text)
		case stories == 6 && next != 14 && rows[at+1+next] != fmt.Sprintf("  %d more", 14-next):
			t.Errorf("at %d rows Next does not say how many more there are:\n%s", height, text)
		}
	}
}

func TestOnlyWhatWaitsForTheOperatorIsYellow(t *testing.T) {
	t.Parallel()
	for name, asks := range map[string][]string{"the operator": {engine.Operator}, "the orchestrator": {engine.ForOrchestrator}, "nobody": nil} {
		s := trialLive()
		s.live.Page, s.live.Process.Link = "", ""
		s.live.Views[0].Entries = nil
		for _, who := range asks {
			s.live.Views[0].Entries = append(s.live.Views[0].Entries, engine.Entry{ID: "sto_asks", Title: "Which ink?", Asks: who})
		}
		want := "Actions 0"
		if len(asks) != 0 {
			want = "Actions 1"
		}
		only := slices.Contains(asks, engine.Operator)
		if only {
			want = "Actions " + yellow + "1" + usual
		}
		rows := frame(s, noon, 80, 24)
		if strings.Contains(strings.Join(rows, "\n"), "  "+yellow+engine.Operator+usual+"  ") != only {
			t.Errorf("while %s is asked the word operator is yellow: %t\n%q", name, !only, rows)
		}
		for _, heading := range []string{want, "Running 3", "Next 2"} {
			if !slices.Contains(rows, heading) {
				t.Errorf("while %s is asked no heading is %q:\n%q", name, heading, rows)
			}
		}
	}
}

func TestTheScreenSaysOperatorOrOrchestratorForEachAction(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views[0].Entries = []engine.Entry{
		{ID: "sto_one", Title: "Which ink?", Step: "agree", Stands: engine.Operator, Asks: "owner"},
		{ID: "sto_two", Title: "Which paper?", Step: "agree", Stands: engine.ForOrchestrator, Asks: "owner"},
	}
	_, text := shownAt(t, s, 200, 24)
	for id, who := range map[string]string{"sto_one": "operator", "sto_two": "orchestrator"} {
		if !regexp.MustCompile(id+` +agree +`+who+` +Which`).MatchString(text) || strings.Contains(text, "owner") {
			t.Errorf("%s does not say %s:\n%s", id, who, text)
		}
	}
}

func TestAStepOnTheScreenIsRedOnlyWhereAFaultStoppedIt(t *testing.T) {
	t.Parallel()
	for _, width := range []int{80, 200} {
		s := trialLive()
		s.live.Wishes = &engine.View{Kind: engine.InWishes, Label: "Messages", Entries: []engine.Entry{{ID: "sto_told", Title: "7: Hold it", Step: "aside", Asks: "ann", Fault: true}}}
		s.live.Views[0].Entries[2].Step = "aside"
		s.live.Next.Entries[1].Step, s.live.Next.Entries[1].Fault = "aside", true
		for _, row := range frame(s, noon, width, 40) {
			fault := slices.ContainsFunc([]string{"sto_told", "sto_stops", "sto_queue"}, func(id string) bool { return strings.Contains(row, id) })
			if strings.Contains(row, red+"! aside"+usual) != fault || strings.Contains(row, red) != fault {
				t.Errorf("at %d columns the step is red with its mark: %t: %q", width, !fault, row)
			}
		}
	}
}

type paper struct{ shown map[string]time.Time }

func (p paper) Write(text []byte) (int, error) {
	for _, id := range regexp.MustCompile(`sto_run\d+`).FindAllString(string(text), -1) {
		if _, had := p.shown[id]; !had {
			p.shown[id] = time.Now()
		}
	}
	return len(text), nil
}

func TestAChangeIsShownWithinThreeSecondsWhileTheServerIsSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		out, done := paper{map[string]time.Time{}}, make(chan error)
		var stories atomic.Int64
		go func() {
			_, err := call{ctx: ctx, out: out}.follow(work.Live{}, readers{
				live: func(context.Context, int) (work.Live, error) {
					return work.Live{Views: []engine.View{{Kind: engine.InRunning, Label: "Running", Entries: running(int(stories.Load()))}}}, nil
				},
				ask: func(ctx context.Context) {
					select {
					case <-ctx.Done():
					case <-time.After(10 * time.Second):
					}
				},
				next: func(context.Context) found { return found{} },
			}, func() (int, int) { return 80, 24 }, nil)
			done <- err
		}()
		var came []time.Time
		for range 5 {
			time.Sleep(time.Second)
			synctest.Wait()
			came = append(came, time.Now())
			stories.Add(1)
			time.Sleep(3 * time.Second)
			synctest.Wait()
		}
		stop()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		for i, at := range came {
			if shown, ever := out.shown[fmt.Sprintf("sto_run%d", i)]; !ever || shown.After(at.Add(3*time.Second)) {
				t.Errorf("change %d came at %s and was shown at %s, ever: %v", i, at, shown, ever)
			}
		}
	})
}

func TestTheScreenShowsTheSchedules(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Schedules = []engine.Scheduled{
		{Name: "tidy", When: "every 1h0m0s", On: engine.OnMachine, Machine: "host 1", Next: noon.Add(time.Hour),
			Last: &engine.Run{Item: "tsk_tidy", Schedule: "tidy", Ended: before(time.Minute), Cause: engine.CauseNothing, Reason: "all is clean"}},
		{Name: "audit", When: "at 02:30 Europe/Berlin", On: engine.OnFactory, Held: &engine.Pause{By: "ann", Reason: "the disk is replaced"}},
		{Name: "watch", When: "every 5m0s", On: engine.OnFactory, Next: noon},
		{Name: "steer", When: "every 24h0m0s", On: engine.OnFactory, Next: noon.Add(time.Hour), Running: &engine.Run{Item: "tsk_2", Because: []string{"sto_7"}},
			Last: &engine.Run{Item: "tsk_1", Ended: before(time.Minute), Cause: engine.CausePass, Because: []string{"sto_1", "123", "release"}}},
	}
	_, text := shownAt(t, s, 200, 30)
	for _, want := range []string{"\nSchedules 4\n", `\n  tidy +every 1h0m0s +next 2026-12-23 13:00:00 +last 2026-12-23 11:59:00 tsk_tidy found nothing to do: all is clean\n`,
		`\n  audit +at 02:30 Europe/Berlin +on hold by ann: the disk is replaced +never ran\n`, `\n  watch +every 5m0s +due now +never ran\n`,
		`\n  steer .*tsk_2 goes on, because sto_7 waited .*tsk_1 passed, because sto_1 and 2 more waited\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
	shownAt(t, s, 60, 12)
}
