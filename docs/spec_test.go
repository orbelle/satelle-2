package docs_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

type specTestRow struct {
	section   string
	statement string
	shownBy   string
}

var shownByForm = regexp.MustCompile(`^(test [A-Za-z0-9_./]+|gate [a-z0-9-]+|story sto_[0-9a-f]{8}|none yet)$`)

const noRequirementTestYet = "none yet"

var testClassStatements = []string{
	"Given a test, then it is either a requirement test, naming the one statement or story criterion it shows, or an implementation test.",
	"Given a requirement test, then it changes or is removed only through the story that owns or supersedes its criterion; a story that touches another's is held.",
	"Given an implementation test, then the agent changing that code may change or remove it, and it holds no other story.",
	"Given a requirement test whose statement or criterion no longer exists, then it is reported as stale.",
}

var durableWorkStatements = []string{
	"Given work that any worker may take, then one worker takes it, it is recorded done once, and no other worker runs it; a worker that stops before finishing is replaced as for a story.",
	"Given a task the operator has scheduled, when it falls due, then it becomes work that a worker pulls; no person or outside push starts it.",
}

func readSpecSections(t *testing.T) map[string][]string {
	t.Helper()
	body, err := os.ReadFile("SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	sections := map[string][]string{}
	current := ""
	for _, line := range strings.Split(string(body), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			current = strings.TrimPrefix(line, "## ")
		case current != "" && strings.HasPrefix(line, "- "):
			sections[current] = append(sections[current], strings.TrimPrefix(line, "- "))
		}
	}
	return sections
}

func readSpecTestRows(t *testing.T) []specTestRow {
	t.Helper()
	body, err := os.ReadFile("SPEC-tests.md")
	if err != nil {
		t.Fatal(err)
	}
	var rows []specTestRow
	for _, line := range strings.Split(string(body), "\n") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		if len(cells) != 3 {
			t.Fatalf("SPEC-tests.md row has %d cells, want 3: %s", len(cells), line)
		}
		if cells[0] == "Section" || strings.HasPrefix(cells[0], "---") {
			continue
		}
		rows = append(rows, specTestRow{section: cells[0], statement: cells[1], shownBy: cells[2]})
	}
	return rows
}

func holds(statements []string, want string) bool {
	for _, s := range statements {
		if s == want {
			return true
		}
	}
	return false
}

func TestSPECStatementsBeginGiven(t *testing.T) {
	for section, statements := range readSpecSections(t) {
		for _, s := range statements {
			if !strings.HasPrefix(s, "Given ") {
				t.Errorf("SPEC %s statement does not begin Given: %s", section, s)
			}
		}
	}
}

func TestSPECTestRowsQuoteTheSPECAndNameWhatShowsThem(t *testing.T) {
	sections := readSpecSections(t)
	rows := readSpecTestRows(t)
	if len(rows) == 0 {
		t.Fatal("SPEC-tests.md has no rows")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !holds(sections[r.section], r.statement) {
			t.Errorf("SPEC-tests.md row is not a statement of SPEC section %s: %s", r.section, r.statement)
		}
		if !shownByForm.MatchString(r.shownBy) {
			t.Errorf("SPEC-tests.md row for %q names %q, want test NAME, gate NAME, story sto_ID or none yet", r.statement, r.shownBy)
		}
		if seen[r.statement] {
			t.Errorf("SPEC-tests.md has two rows for %s", r.statement)
		}
		seen[r.statement] = true
	}
}

func TestAC1SPECStatesTestClassesInBDDAndPullOnceAndScheduledTasksInDurableWorkers(t *testing.T) {
	sections := readSpecSections(t)
	for _, want := range testClassStatements {
		if !holds(sections["BDD"], want) {
			t.Errorf("SPEC BDD lacks: %s", want)
		}
	}
	for _, want := range durableWorkStatements {
		if !holds(sections["Durable workers"], want) {
			t.Errorf("SPEC Durable workers lacks: %s", want)
		}
	}
	for _, s := range append(append([]string{}, testClassStatements...), durableWorkStatements...) {
		if !strings.HasPrefix(s, "Given ") {
			t.Errorf("statement does not begin Given: %s", s)
		}
	}
}

func TestAC2SPECTestsNamesWhatShowsEachOfTheSixStatements(t *testing.T) {
	rows := readSpecTestRows(t)
	want := map[string]string{}
	for _, s := range testClassStatements {
		want[s] = "BDD"
	}
	for _, s := range durableWorkStatements {
		want[s] = "Durable workers"
	}
	for statement, section := range want {
		found := false
		for _, r := range rows {
			if r.statement == statement && r.section == section && shownByForm.MatchString(r.shownBy) && r.shownBy != noRequirementTestYet {
				found = true
			}
		}
		if !found {
			t.Errorf("SPEC-tests.md has no %s row naming a test, gate or story for: %s", section, statement)
		}
	}
}

var kernelPrinciplesParagraph = "BDD, Jidoka, Kaizen and Kaikaku are the flavour. They are the kernel's own principles, the sections below state them, and they hold in every factory. The operator's content is added to them and does not switch them off."

var leastScaffoldStatements = []string{
	"Given the text a factory hands to an agent at the start of a session, then its size is reported, and it stays within the limit the operator set.",
	"Given a principle, skill, gate, station or command that no story used over the review period, then the review reports it for removal.",
	"Given a change that adds a principle, skill, gate, station or command, then it names the SPEC statement it serves and what it replaces or why nothing existing serves.",
	"Given text that Satelle or a factory hands to an agent, then each part states a fact of this factory that the agent cannot know, or a correction where this factory differs from common practice; a part that restates common practice is reported for removal.",
	"Given a need that a long-established, widely used tool already meets, then Satelle uses that tool and adds no mechanism of its own.",
}

var agentApprovalStatement = "Given a change that passed its gates and its review by another model family, then an agent approves it and it lands with no person's approval, unless the operator's risk rule for that change asks for a person."

var kernelPrincipleNames = regexp.MustCompile(`\b(BDD|Jidoka|Kaizen|Kaikaku)\b`)

var operatorContentWords = regexp.MustCompile(`(?i)\b(substrate|operator's content|operator content)\b`)

func readSpecPreamble(t *testing.T) []string {
	t.Helper()
	body, err := os.ReadFile("SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	var paragraphs []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if line != "" && !strings.HasPrefix(line, "# ") {
			paragraphs = append(paragraphs, line)
		}
	}
	return paragraphs
}

func TestAC1SPECPreambleStatesTheKernelPrinciples(t *testing.T) {
	preamble := readSpecPreamble(t)
	if !holds(preamble, kernelPrinciplesParagraph) {
		t.Errorf("SPEC preamble lacks: %s", kernelPrinciplesParagraph)
	}
}

func TestAC2SPECHowSatelleIsWrittenHoldsTheFiveLeastScaffoldStatements(t *testing.T) {
	sections := readSpecSections(t)
	for _, want := range leastScaffoldStatements {
		if !strings.HasPrefix(want, "Given ") {
			t.Errorf("statement does not begin Given: %s", want)
		}
		if !holds(sections["How Satelle is written"], want) {
			t.Errorf("SPEC How Satelle is written lacks: %s", want)
		}
	}
}

func TestAC3SPECDeliveryStatesAgentApprovalUnlessTheRiskRuleAsksForAPerson(t *testing.T) {
	sections := readSpecSections(t)
	if !holds(sections["Delivery"], agentApprovalStatement) {
		t.Errorf("SPEC Delivery lacks: %s", agentApprovalStatement)
	}
}

func TestAC4SPECCallsNoKernelPrincipleSubstrateOrOperatorContent(t *testing.T) {
	var statements []string
	for _, s := range readSpecSections(t) {
		statements = append(statements, s...)
	}
	statements = append(statements, readSpecPreamble(t)...)
	for _, s := range statements {
		for _, sentence := range strings.Split(s, ". ") {
			names := kernelPrincipleNames.FindAllString(sentence, -1)
			if len(names) == 0 || !operatorContentWords.MatchString(sentence) {
				continue
			}
			t.Errorf("SPEC calls %v substrate or operator content: %s", names, sentence)
		}
	}
}

var localFirstStatements = []string{
	"Given a worker holding a story, when the server is slow or unreachable, then the worker runs that story's stations, gates and agents at the speed of its own CPU and IO, and what it recorded reaches the server once the server answers.",
	"Given two workers that each recorded acts for the same story, then the server keeps the first to arrive and refuses the second's whole; nothing is merged or re-ordered, and the refused acts are kept and reported.",
	"Given work no worker holds yet, then taking it needs the server's answer, and nothing else does.",
}

var sameRecordStatement = "Given a factory, then every worker sees the same record once the server has it, and nothing recorded is ever changed or lost."

var unamendedSameRecordStatement = "Given a factory, then every worker sees the same record, and nothing recorded is ever changed or lost."

var givenWhenThen = regexp.MustCompile(`^Given [^,]+.*?(, when [^,]+.*?)?, then .+[.]$`)

func readSpecSectionText(t *testing.T, section string) []string {
	t.Helper()
	body, err := os.ReadFile("SPEC.md")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	current := ""
	for _, line := range strings.Split(string(body), "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok {
			current = name
			continue
		}
		if current == section {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestAC1SPECDurableWorkersHoldsTheLocalFirstStatementsAndTheAmendedSameRecord(t *testing.T) {
	statements := readSpecSections(t)["Durable workers"]
	for _, want := range append(append([]string{}, localFirstStatements...), sameRecordStatement) {
		if !holds(statements, want) {
			t.Errorf("SPEC Durable workers lacks: %s", want)
		}
		if !givenWhenThen.MatchString(want) {
			t.Errorf("statement is not Given/When/Then: %s", want)
		}
	}
	if holds(statements, unamendedSameRecordStatement) {
		t.Errorf("SPEC Durable workers still holds the unamended statement: %s", unamendedSameRecordStatement)
	}
}

func TestAC2SPECTestsRegistersEachLocalFirstStatementWithNoRequirementTestYet(t *testing.T) {
	rows := readSpecTestRows(t)
	for _, statement := range localFirstStatements {
		found := false
		for _, r := range rows {
			if r.section == "Durable workers" && r.statement == statement && r.shownBy == noRequirementTestYet {
				found = true
			}
		}
		if !found {
			t.Errorf("SPEC-tests.md has no Durable workers row reporting none yet for: %s", statement)
		}
	}
}

func TestSPECTestsReportsEveryStatementWithNoRequirementTestYet(t *testing.T) {
	for _, r := range readSpecTestRows(t) {
		if r.shownBy == noRequirementTestYet {
			t.Logf("no requirement test yet: SPEC %s: %s", r.section, r.statement)
		}
	}
}

func TestAC3TheV1ParityListNamesTheLocalFirstTransportAndItsSyncPassAsKept(t *testing.T) {
	kept := map[string]bool{}
	for _, line := range readSpecSectionText(t, "Improving on v1") {
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		if len(cells) == 2 && cells[1] == "Kept" {
			kept[cells[0]] = true
		}
	}
	for _, want := range []string{"Local-first transport", "30 s sync pass"} {
		found := false
		for behaviour := range kept {
			if strings.Contains(behaviour, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("the v1 parity list under Improving on v1 does not name %q as Kept", want)
		}
	}
}

const hubLoadStatement = "Given a factory's declared hosts, each running its max_parallel sessions, then the hub carries that load within its machine's CPU baseline, answers every command within its bound and fails no request."

func TestAC3SPECHostingStatesTheHubLoadRequirementThatPerfLoadEnforces(t *testing.T) {
	sections := readSpecSections(t)
	if !holds(sections["Hosting"], hubLoadStatement) {
		t.Fatalf("AC3: the Hosting section of SPEC.md does not state the hub's load requirement %q", hubLoadStatement)
	}
	for _, r := range readSpecTestRows(t) {
		if r.section == "Hosting" && r.statement == hubLoadStatement && strings.HasPrefix(r.shownBy, "test cmd/perf.") {
			return
		}
	}
	t.Fatal("AC3: SPEC-tests.md names no cmd/perf load test as what shows the hub's load requirement")
}
