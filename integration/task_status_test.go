package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const nightlyTask = `name = "nightly"
kind = "task"
prefix = "tsk"
version = 1
start = "run"

[stations]
done = { terminal = true }

[stations.run]
role = "developer"
agent = "claude"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**"]
gates = ["scope"]
return = "run"
rounds = 3
next = "done"
`

type taskStatus struct {
	Tasks []struct {
		Task     string `json:"task"`
		Workflow string `json:"workflow"`
		Every    string `json:"every"`
		LastRun  string `json:"last_run"`
		LastDue  string `json:"last_due"`
		Result   string `json:"result"`
		NextDue  string `json:"next_due"`
	} `json:"tasks"`
}

func TestAC7StatusJSONListsADeclaredTaskWithItsLastRunResultAndNextDueTime(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name = \"app\"\nmode = \"observe\"\n\n[members.self]\norigin = \"git@example.com:app.git\"\n\n"+
		"[members.self.commands]\ntest = \"go test ./...\"\n\n[schedules.daily]\nworkflow = \"nightly\"\nevery = \"1d\"\noffset = \"2h\"\n")
	writeFile(t, filepath.Join(project, "agents.toml"), "[agents.claude]\nharness = \"claude\"\nfamily = \"anthropic\"\nlaunch = [\"claude\", \"-p\", \"{prompt}\"]\n")
	writeFile(t, filepath.Join(project, "gates.toml"), "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\n")
	writeFile(t, filepath.Join(project, "workflows", "nightly.toml"), nightlyTask)
	commit(t, repo, "a daily task")
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer")
	c.expect(0, repo, "policy", "apply", "main")

	status := func() taskStatus {
		t.Helper()
		var st taskStatus
		if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &st); err != nil {
			t.Fatal(err)
		}
		if len(st.Tasks) != 1 || st.Tasks[0].Task != "daily" || st.Tasks[0].Workflow != "nightly" || st.Tasks[0].Every != "1d" {
			t.Fatalf("AC7: status --json tasks %+v", st.Tasks)
		}
		return st
	}
	now := time.Now().UTC()
	st := status()
	next, err := time.Parse(time.RFC3339, st.Tasks[0].NextDue)
	if err != nil || !next.After(now) || next.After(now.Add(24*time.Hour)) || next.Hour() != 2 || next.Minute() != 0 {
		t.Fatalf("AC7: next due %q at %s: %v", st.Tasks[0].NextDue, now, err)
	}
	if st.Tasks[0].LastRun != "" || st.Tasks[0].Result != "" {
		t.Fatalf("AC7: a task that never ran lists %+v", st.Tasks[0])
	}

	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	due := next.Add(-24 * time.Hour)
	run, err := f.RunTask("satelle", factory.TaskDue{Task: "daily", Due: due.UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	st = status()
	if got := st.Tasks[0]; got.LastRun != run.ID || got.LastDue != due.Format(time.RFC3339) || got.Result != "waiting" || got.NextDue != next.Format(time.RFC3339) {
		t.Fatalf("AC7: after the run was created, status --json lists %+v", got)
	}
}
