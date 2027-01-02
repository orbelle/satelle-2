package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/work"
)

func TestStatusNamesACommitPastTheWorkflowUntilAPersonSaysWhatItWas(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.story("Add the part one", part("one", "2", "2"))
	w.serve()
	w.at("done", first)
	w.stop()
	if now := w.ok("status"); strings.Contains(now, "without a story") {
		t.Errorf("status names a commit that a story brought:\n%s", now)
	}
	commits := map[string]string{}
	for _, name := range []string{"older", "newer"} {
		w.write(filepath.Join(w.child, name), name+"\n")
		w.git(w.child, "add", "--all")
		w.git(w.child, "-c", "user.name=Mal", "commit", "--quiet", "-m", "The "+name+" one")
		commits[name] = w.git(w.child, "rev-parse", "HEAD")
	}
	w.serve()
	var past work.Strayed
	named := func(name string, older int) {
		t.Helper()
		w.until("status names the "+name+" commit", func() bool {
			s := w.status()
			if s.Past != nil {
				past = *s.Past
			}
			return s.Past != nil && s.Past.Commit == commits[name]
		})
		if past.Older != older || past.Author != "Mal" || past.Repository != "child" || past.Branch != "main" {
			t.Errorf("status names %+v", past)
		}
		now, n := w.ok("status"), past.Event
		for _, want := range []string{fmt.Sprintf("commit %.12s by Mal of ", commits[name]), "reached branch main of child without a story: The " + name + " one",
			fmt.Sprintf("satelle seen %d, or satelle explain %d --story ID REASON, or satelle explain %d --meant REASON", n, n, n)} {
			if !strings.Contains(now, want) {
				t.Errorf("status does not hold %q:\n%s", want, now)
			}
		}
	}
	named("newer", 1)
	second := w.story("Add the part two", part("two", "3", "3"))
	w.at("done", second)
	w.stop()
	named("newer", 1)

	newer := fmt.Sprint(past.Event)
	person := w.env
	w.env = append(slices.Clone(person), "CLAUDECODE=1")
	w.refused("only a person says that they saw it", "seen", newer)
	w.env = person
	named("newer", 1)
	w.ok("seen", newer)
	named("older", 0)
	older := fmt.Sprint(past.Event)
	w.refused("there is no story sto_none", "explain", older, "--story", "sto_none", "it is mine")
	for _, args := range [][]string{{older, "it is mine"}, {older, "--meant"}, {older, "--story", first}, {older, "--story", first, "--meant", "both"}, {"it", "--meant", "no number"}} {
		w.refused("explain N --meant REASON", append([]string{"explain"}, args...)...)
	}
	w.ok("explain", older, "--story", first, "pushed", "by", "hand")
	if now := w.ok("status"); strings.Contains(now, "without a story") {
		t.Errorf("status still names a commit:\n%s", now)
	}
	w.ok("explain", older, "--meant", "the site was down")
	log := w.ok("log")
	for _, want := range []string{commits["older"][:12] + " of child reached branch main without a story: by Mal at ", commits["newer"][:12] + " of child reached branch main without a story",
		commits["older"][:12] + " of child belongs to " + first + ": pushed by hand", commits["older"][:12] + " of child was meant: the site was down"} {
		if strings.Count(log, want) != 1 {
			t.Errorf("the log does not hold %q once:\n%s", want, log)
		}
	}
}
