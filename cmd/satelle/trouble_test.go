package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func TestABlockerIsReadInStatusAndQueryAndInTheLogAfterItsEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("tools.toml"), toolOf("quill", "1.2", "https://tools.example/quill", "", ""))
	w.commit(w.factory, "The tools")
	w.ok("apply")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	const asks = `"actions":{"where":{"kind":["blocker","limit"]},"order":["id"]}`
	var row map[string]any
	w.until("a blocker names the story", func() bool {
		row = w.query(question(asks)).row("actions", "title", "tool quill 1.2: missing")
		return row != nil && row["kind"] == "blocker"
	})
	action := fmt.Sprint(row["id"])
	if fmt.Sprint(row["stops"]) != "["+id+"]" || row["for"] != "orchestrator" || row["by"] != "satelle" || row["since"] == nil || row["until"] != nil || row["item"] != "" || row["follows"] != "No machine can do the work that needs it" || !strings.Contains(row["reason"].(string), "quill is not on the PATH") {
		t.Errorf("the question gets %v", row)
	}
	text := w.ok("status")
	for _, want := range []string{action + ` +orchestrator +blocker: tool quill 1\.2: missing +\d+s\n`, `    No machine can do the work that needs it\n`, `quill is not on the PATH`, `    raised by satelle, since 20\d\d-`, `    stops ` + id + `\n`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("status does not say %q:\n%s", want, text)
		}
	}
	if brief := w.brief(w.factory); !strings.Contains(brief, "- action "+action+", blocker: tool quill 1.2: missing") {
		t.Errorf("a session is not told of it:\n%s", brief)
	}
	w.script(w.path("runtime/tools/bin/quill"), "echo quill 1.2\n")
	w.until("the action leaves the list", func() bool { return len(w.query(question(asks)).Parts["actions"].Rows) == 0 })
	if left := w.status().Troubles; len(left) != 0 {
		t.Errorf("status still has %+v", left)
	}
	w.at("done", id)
	log := w.ok("log", action)
	for _, want := range []string{`raised (blocker|limit) for orchestrator: tool quill 1\.2: missing`, `ended blocker for orchestrator: tool quill 1\.2: missing +its cause is gone`} {
		if !regexp.MustCompile(want).MatchString(log) {
			t.Errorf("the log of %s does not say %q:\n%s", action, want, log)
		}
	}
	if list := w.entries(action, ""); len(list) < 2 || slices.ContainsFunc(list, func(e entry) bool { return e.Item != action }) {
		t.Errorf("the log of %s has %+v", action, list)
	}
	w.refused("there is no open action "+action, "reply", action, "done", "it is there")
}

func TestTheScreenShowsABlockerWithItsNumberAndForWhomItIs(t *testing.T) {
	t.Parallel()
	s := trialLive()
	s.live.Views[0].Entries = []engine.Entry{
		engine.Trouble{ID: 412, Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Since: noon.Add(-time.Hour)}.Entry(),
		engine.Trouble{ID: 413, Kind: engine.KindLimit, For: engine.ForNobody, Title: "scribe: at its limit"}.Entry(),
	}
	rows, text := shownAt(t, s, 200, 24)
	for _, want := range []string{`412 +orchestrator +blocker: tool quill: missing +1h`, `413 +nobody +limit: scribe: at its limit`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
	if !slices.Contains(rows, "Actions 2") {
		t.Errorf("the heading does not count both:\n%s", text)
	}
	drawn := strings.Join(frame(s, noon, 200, 24), "\n")
	if strings.Contains(drawn, yellow+"orchestrator") || strings.Contains(drawn, yellow+"nobody") || strings.Contains(drawn, "Actions "+yellow) || strings.Contains(drawn, filepath.Join("stories", "412")) {
		t.Errorf("one is in the colour of the operator, or leads to a story:\n%q", drawn)
	}
}
