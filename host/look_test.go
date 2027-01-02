package host_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestALookReadsTheCodeOfThatMoment(t *testing.T) {
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.Looks + "review = \"do\"\nagents = [\"reader\"]\n", "skills/do.md": "Is it wanted?\n", factory.AgentsFile: hosttest.Reader})
	goOn := m.Paused("sto_look")
	m.ServeNext(hosttest.Takes)
	tip := m.Aged("looks stale sto_done")
	m.AtWork("sto_look")
	open := m.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_look" })
	if len(open) != 1 || open[0].Code != tip || open[0].Look == nil {
		t.Fatalf("%+v", open)
	}
	dir := m.SessionDir(open[0].Session)
	if got := hosttest.Read(t, filepath.Join(dir, "checkout"), "since"); got != "made since\n" {
		t.Errorf("the checkout holds %q", got)
	}
	if got := hosttest.Read(t, filepath.Join(dir, "repositories", "child"), "since"); got != "made since\n" {
		t.Errorf("the folder of the repository holds %q", got)
	}
	if factory.Exists(filepath.Join(dir, "change")) || factory.Exists(filepath.Join(m.WorkDir("sto_look"), "since")) {
		t.Error("the look is given the change of the story, or its worktree has moved")
	}
	prompt := hosttest.Read(t, dir, "prompt.md")
	for _, want := range []string{
		"- judged against: " + tip + "\n",
		"- finished since it was raised or last looked at: sto_done, the done one; at step last\n",
		"- waits beside it: sto_next, the next one; at step first\n",
		"- waits for this story, and is named in the reason of an answer that ends it: sto_next, the next one; at step first\n",
		"- answer keep: the story stays at first\n", "- answer stale: the story ends at dropped\n",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt has not %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "changed files") || strings.Contains(prompt, "the change:") {
		t.Errorf("the prompt describes the old revision:\n%s", prompt)
	}
	m.HandsOver()
	m.ServeNext(hosttest.Takes)
	goOn()
	m.Until("the look has ended", func() bool { it, _ := m.Item("sto_look"); return it.Look != nil })
	it, err := m.Item("sto_look")
	hosttest.Must(t, err)
	if it.Step != "first" || it.Look.Verdict != engine.Cannot || !strings.Contains(it.Look.Reason, `answered "stale"`) || !strings.Contains(it.Look.Reason, "name sto_next") || it.Look.Commit != tip {
		t.Errorf("%s %+v", it.Step, it.Look)
	}
}

func TestAScriptReadsTheCodeOfThatMoment(t *testing.T) {
	script := "#!/bin/sh\nset -eu\ntest ! -e since\ngit show \"$SATELLE_CODE:since\" > /dev/null\nprintf 'stale\\n%s\\n' \"$SATELLE_FINISHED\" > \"$SATELLE_ANSWER\"\necho \"done by $SATELLE_FINISHED, and $SATELLE_DEPENDENTS goes on beside $SATELLE_BESIDE\"\n"
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.Looks + "command = \"wanted\"\n", "scripts/wanted": script})
	m.ServeNext(hosttest.Takes)
	tip := m.Aged("")
	m.Until("the look ends the story", func() bool { return m.Ended("sto_look") })
	it, err := m.Item("sto_look")
	hosttest.Must(t, err)
	if it.Step != "dropped" || it.Last.Reason != "done by sto_done, and sto_next goes on beside sto_next" || it.Look.Because[0] != "sto_done" || it.Look.Commit != tip {
		t.Errorf("%+v\n%+v", it.Last, it.Look)
	}
}
