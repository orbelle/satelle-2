package policy

import (
	"strings"
	"testing"
	"testing/fstest"
)

const nightlyFlow = `name = "nightly"
kind = "task"
prefix = "tsk"
version = 1
start = "run"

[stations]
run = { role = "developer", worktree = true, next = "done" }
done = { terminal = true }
`

func scheduled(schedule string) fstest.MapFS {
	return fstest.MapFS{
		"satelle.toml":           {Data: []byte("name=\"box\"\n[members.self]\n" + schedule)},
		"workflows/nightly.toml": {Data: []byte(nightlyFlow)},
	}
}

func scheduleErrors(t *testing.T, schedule string) string {
	t.Helper()
	p, err := LoadFS(scheduled(schedule))
	if err != nil {
		return err.Error()
	}
	var out []string
	for _, d := range p.Diagnose(nil) {
		if strings.HasPrefix(d.Location, "schedules.") {
			out = append(out, d.Location+": "+d.Message)
		}
	}
	return strings.Join(out, "\n")
}

func TestAC1AScheduleNamingAMissingWorkflowOrUnreadableIsAValidationError(t *testing.T) {
	if got := scheduleErrors(t, "[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\noffset = \"2h\"\n"); got != "" {
		t.Fatalf("AC1: a valid schedule: %s", got)
	}
	p, err := LoadFS(scheduled("[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\n"))
	if err != nil || p.Schedules["daily"].Workflow != "nightly" || p.Schedules["daily"].Every != "1d" {
		t.Fatalf("AC1: the schedule read as %+v %v", p, err)
	}
	for schedule, want := range map[string]string{
		"[schedules.daily]\nworkflow = \"weekly\"\nevery = \"1d\"\n":                      `schedules.daily.workflow: undeclared workflow "weekly"`,
		"[schedules.daily]\nevery = \"1d\"\n":                                             "schedules.daily.workflow: the schedule names no workflow",
		"[schedules.daily]\nworkflow = \"nightly\"\nevery = \"daily\"\n":                  `schedules.daily: unreadable schedule: invalid window "daily"`,
		"[schedules.daily]\nworkflow = \"nightly\"\n":                                     "schedules.daily: unreadable schedule: every is missing",
		"[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\noffset = \"25h\"\n":   "schedules.daily: unreadable schedule: offset 25h is not shorter than every 1d",
		"[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\nmember = \"other\"\n": `schedules.daily.member: undeclared member "other"`,
		"[schedules.daily]\nworkflow = \"nightly\"\nevery = 1\n":                          "satelle.toml",
		"[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\nat = \"02:00\"\n":     "satelle.toml",
	} {
		if got := scheduleErrors(t, schedule); !strings.Contains(got, want) {
			t.Errorf("AC1: %q validated as %q, want %q", schedule, got, want)
		}
	}
	files := scheduled("[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\n")
	files["workflows/nightly.toml"] = &fstest.MapFile{Data: []byte(strings.Replace(nightlyFlow, `kind = "task"`, `kind = "story"`, 1))}
	p, err = LoadFS(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Diagnose(nil).Errors(); err == nil || !strings.Contains(err.Error(), `workflow "nightly" carries kind "story", not task`) {
		t.Fatalf("AC1: a schedule on a story workflow validated as %v", err)
	}
}
