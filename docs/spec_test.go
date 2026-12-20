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

var shownByForm = regexp.MustCompile(`^(test [A-Za-z0-9_./]+|gate [a-z0-9-]+|story sto_[0-9a-f]{8})$`)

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
			t.Errorf("SPEC-tests.md row for %q names %q, want test NAME, gate NAME or story sto_ID", r.statement, r.shownBy)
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
			if r.statement == statement && r.section == section && shownByForm.MatchString(r.shownBy) {
				found = true
			}
		}
		if !found {
			t.Errorf("SPEC-tests.md has no %s row naming a test, gate or story for: %s", section, statement)
		}
	}
}
