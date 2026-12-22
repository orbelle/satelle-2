package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

var points = []string{"agent-before", "agent-after", "gate-review", "test-unit-tests", "pr-before", "pr-after", "merge-between", "integration",
	"find-cause", "land-before", "land-after", "publish-before", "publish-after", "deploy"}

func TestServeKilledAnywhereComesToTheSameEndAndDoesNothingTwice(t *testing.T) {
	for _, group := range [][]string{points[:5], points[5:10], points[10:], points, nil} {
		t.Run(fmt.Sprintf("%d points", len(group)), func(t *testing.T) {
			t.Parallel()
			killed(t, group)
		})
	}
}

func killed(t *testing.T, group []string) {
	w := newWorld(t, "workflows/factory.toml", "min = 1", "min = 2")
	for _, point := range group {
		w.write(filepath.Join(w.stage, "kill", point), "")
	}
	small := w.story("Part small", part("small", "9", "2"))
	big := w.story("Part big", "make parts/big 50 | 4\nmake tests/big.sh test -s parts/big | test -s parts/big")
	other := ""
	died := 0
	w.serve()
	w.until("both stories are done", func() bool {
		if w.serving.Process.Signal(syscall.Signal(0)) != nil || gone(w.serving.Process.Pid) {
			w.serving.Wait()
			w.log.Close()
			died++
			w.serve()
		}
		items := w.items()
		if other == "" && items[small].Step == "done" && items[big].Step == "approved" {
			other = w.story("Part other", part("other", "1", "1"))
		}
		return other != "" && items[small].Step == "done" && items[big].Step == "done" && items[other].Step == "done"
	})
	w.until("the release ends", func() bool {
		for _, it := range w.items() {
			if !it.Ended {
				return false
			}
		}
		return true
	})
	if left, _ := filepath.Glob(filepath.Join(w.stage, "kill", "took.*")); len(left) != len(group) || died > len(group) || died == 0 && len(group) != 0 {
		t.Fatalf("serve died %d times, and %d of %d points were reached", died, len(left), len(group))
	}
	for pid := range strings.FieldsSeq(w.read("stranded")) {
		if id, _ := strconv.Atoi(pid); !gone(id) {
			t.Errorf("process %s outlived the serve that started it", pid)
		}
	}
	if got := w.onMain("parts/small") + w.onMain("parts/big") + w.onMain("parts/other"); got != "241" {
		t.Errorf("main holds %s", got)
	}
	log := w.git(w.child, "log", "--format=%s", "main")
	for _, id := range []string{small, big, other} {
		if n := strings.Count(log, "Merge "+id); n != 1 {
			t.Errorf("%s was merged %d times:\n%s", id, n, log)
		}
	}
	tasks := 0
	for _, it := range w.items() {
		if it.Queue != "" {
			tasks++
		}
	}
	if tags := len(strings.Fields(w.git(w.child, "tag"))); tasks != 2 || tags != 2 || strings.Count(w.read("notes"), "published ") != 2 {
		t.Errorf("%d releases, %d tags, and these notes:\n%s", tasks, tags, w.read("notes"))
	}
	visits := map[string]int{}
	for _, e := range w.entries("", "finished") {
		if strings.Contains(string(e.Evidence), `"passed"`) {
			key := e.Item + string(e.Evidence[:strings.Index(string(e.Evidence), `"Attempt"`)]) + e.Step
			if visits[key]++; visits[key] > 1 {
				t.Errorf("%s passed %s twice: %s", e.Item, e.Step, e.Evidence)
			}
		}
	}
	w.stop()
}

func gone(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return syscall.Kill(pid, 0) != nil
	}
	_, state, _ := strings.Cut(string(data), ") ")
	return strings.HasPrefix(state, "Z")
}
