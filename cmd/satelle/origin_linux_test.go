package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (w *world) reasons(id, did string) (all []string) {
	w.t.Helper()
	for _, e := range w.entries(id, did) {
		if strings.Contains(string(e.Evidence), "the shared repository") {
			all = append(all, string(e.Evidence))
		}
	}
	return all
}

func TestWithoutLandlockAChangedAddressStopsTheStoriesAndThenTheyGoOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"moves\"\nworkflow = \"moves\"\n\n[depends]")
	w.write(w.path("workflows/moves.toml"), "name = \"moves\"\nstart = \"run\"\n[steps.run]\nagent = \"coder\"\nskill = \"coder\"\nwrites = [\"**\"]\npass = \"done\"\n[steps.done]\nend = true\n")
	w.commit(w.factory, "Moves")
	w.ok("apply")
	remotes := t.TempDir()
	right, other, desk := filepath.Join(remotes, "right.git"), filepath.Join(remotes, "other.git"), filepath.Join(remotes, "desk")
	w.git(w.child, "clone", "-q", "--bare", w.child, right)
	w.git(w.child, "clone", "-q", "--bare", w.child, other)
	w.git(w.child, "clone", "-q", other, desk)
	w.write(filepath.Join(desk, "foreign"), "x\n")
	w.commit(desk, "Foreign")
	w.git(desk, "push", "-q", "origin", "main")
	wrong := w.git(desk, "rev-parse", "HEAD")
	w.git(w.child, "remote", "add", "origin", right)
	w.git(w.child, "fetch", "-q", "origin")
	w.write(filepath.Join(w.stage, "does-run"), `key=url.`+other+`.insteadOf
common=$(git rev-parse --path-format=absolute --git-common-dir)
patiently() { n=0; while "$@" && test $n -lt 600; do n=$((n + 1)); sleep 0.1; done; }
role=$(cat "$STAGE/role-$item")
case $role in
changes)
	git config "$key" `+right+`
	git fetch -q origin
	: > "$STAGE/role-$item"
	patiently git config "$key" > /dev/null
	git config --unset-all "$key" || true ;;
beside)
	changed() { test "$(git rev-parse origin/main)" = `+wrong+`; }
	patiently test -s "$STAGE/role-$(cat "$STAGE/first")"
	patiently changed
	: > "$STAGE/role-$item" ;;
locks)
	: > "$common/config.lock"
	printf '[url "%s"]\n\tinsteadOf = %s\n' `+other+` `+right+` >> "$common/config" ;;
esac
echo "$item" > "made-$item"
`)
	if err := testutil.WithoutLandlock(w.serve); errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EPERM) {
		t.Skipf("this machine lets a test refuse no call: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	goOn := w.pause("run")
	raise := func(role string) string {
		id := w.story("It "+role, "a text", `category = "moves"`, `repository = "child"`)
		w.write(filepath.Join(w.stage, "role-"+id), role)
		return id
	}
	first, second := raise("changes"), raise("beside")
	w.write(filepath.Join(w.stage, "first"), first)
	w.until("both are at work", func() bool {
		notes := w.read("notes")
		return strings.Contains(notes, "begin "+first) && strings.Contains(notes, "begin "+second)
	})
	goOn()
	w.at("done", first, second)
	for _, id := range []string{first, second} {
		lapsed := w.reasons(id, "lapsed")
		if len(lapsed) != 1 || !strings.Contains(lapsed[0], "url."+other+".insteadOf") || !strings.Contains(lapsed[0], "not known which run did it") {
			t.Errorf("%s lapsed with %q", id, lapsed)
		}
	}
	if got := w.git(w.child, "rev-parse", "origin/main"); got == wrong {
		t.Error("the ref is as the run left it")
	}

	third := raise("locks")
	w.until("the step that changed the address has failed", func() bool { return len(w.reasons(third, "finished")) != 0 })
	if said := w.reasons(third, "finished")[0]; !strings.Contains(said, "only "+third+" ran") || !strings.Contains(said, "url."+other+".insteadOf") {
		t.Errorf("it failed with %s", said)
	}
	fourth := raise("nothing")
	w.until("status names the repository and what ends the wait", func() bool {
		return slices.ContainsFunc(w.status().Lacks, func(l cloud.Lack) bool {
			return l.What == "repository child" && strings.Contains(l.Why, "url."+other+".insteadOf") && strings.Contains(l.Why, "goes on by itself")
		})
	})
	if strings.Contains(w.read("notes"), "begin "+fourth) {
		t.Error("a story began while the address was wrong")
	}
	w.must(os.Remove(filepath.Join(w.child, ".git", "config.lock")))
	w.at("done", fourth)
	w.stop()
}
